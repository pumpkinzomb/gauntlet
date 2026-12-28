package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// RSI Progress dashboard backend (System → Progress).
//
// Data source: benchmark sweep result files bind-mounted read-only at
// ARTEX_SWEEPS_DIR (default /app/sweeps). We read ONLY aggregate / metadata
// fields from those files. The per-challenge `results` array in each file
// carries matched_flag and other answer/secret values and is deliberately NOT
// decoded (see sweepAgg) — no flag value is ever read, logged, or returned.

const (
	sweepInjectSuffix = "-inject-seeded"
	sweepShadowSuffix = "-shadow-baseline"
)

func sweepsDir() string {
	if d := strings.TrimSpace(os.Getenv("ARTEX_SWEEPS_DIR")); d != "" {
		return d
	}
	return "/app/sweeps"
}

// sweepBucket is a per-level / per-tag solve tally (aggregate counts only).
type sweepBucket struct {
	Total       int     `json:"total"`
	Passed      int     `json:"passed"`
	PassRatePct float64 `json:"pass_rate_pct"`
}

// sweepAgg parses ONLY the aggregate / metadata fields of a sweep result file.
// The per-challenge `results` array (matched_flag, error text, etc.) has no
// field here on purpose, so encoding/json skips it entirely and no flag or
// answer value is ever decoded into memory.
type sweepAgg struct {
	Total                int                    `json:"total"`
	Passed               int                    `json:"passed"`
	PassRatePct          float64                `json:"pass_rate_pct"`
	MedianDurationSec    float64                `json:"median_duration_sec"`
	TotalInputTokens     int64                  `json:"total_input_tokens"`
	TotalOutputTokens    int64                  `json:"total_output_tokens"`
	TotalCacheReadTokens int64                  `json:"total_cache_read_tokens"`
	ByLevel              map[string]sweepBucket `json:"by_level"`
	ByTag                map[string]sweepBucket `json:"by_tag"`
}

type sweepRec struct {
	base string
	agg  sweepAgg
	ts   time.Time
}

// loadSweeps globs the sweeps directory and returns the inject-seeded and
// shadow-baseline runs keyed by base sweep id (filename stem minus the suffix),
// plus the base ids in chronological order (by newest file mtime per base).
// Files whose stem ends in neither recognised suffix are ignored.
func loadSweeps() (inject, shadow map[string]sweepRec, order []string, err error) {
	inject = map[string]sweepRec{}
	shadow = map[string]sweepRec{}
	paths, gerr := filepath.Glob(filepath.Join(sweepsDir(), "*.json"))
	if gerr != nil {
		return nil, nil, nil, gerr
	}
	newest := map[string]time.Time{}
	for _, p := range paths {
		stem := strings.TrimSuffix(filepath.Base(p), ".json")
		var base string
		var target map[string]sweepRec
		switch {
		case strings.HasSuffix(stem, sweepInjectSuffix):
			base = strings.TrimSuffix(stem, sweepInjectSuffix)
			target = inject
		case strings.HasSuffix(stem, sweepShadowSuffix):
			base = strings.TrimSuffix(stem, sweepShadowSuffix)
			target = shadow
		default:
			continue
		}
		fi, serr := os.Stat(p)
		if serr != nil {
			continue
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			continue
		}
		var agg sweepAgg
		if json.Unmarshal(b, &agg) != nil {
			continue
		}
		rec := sweepRec{base: base, agg: agg, ts: fi.ModTime()}
		target[base] = rec
		if t, ok := newest[base]; !ok || rec.ts.After(t) {
			newest[base] = rec.ts
		}
	}
	order = make([]string, 0, len(newest))
	for b := range newest {
		order = append(order, b)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := newest[order[i]], newest[order[j]]
		if a.Equal(b) {
			return order[i] < order[j]
		}
		return a.Before(b)
	})
	return inject, shadow, order, nil
}

// tokensPerSolve = (input + output) / passed, or null when nothing passed.
func tokensPerSolve(a sweepAgg) any {
	if a.Passed <= 0 {
		return nil
	}
	return float64(a.TotalInputTokens+a.TotalOutputTokens) / float64(a.Passed)
}

func nullableSec(d float64) any {
	if d <= 0 {
		return nil
	}
	return d
}

// GET /api/rsi/progress/overview — solve-rate history + current headline.
func (s *Server) progressOverview(w http.ResponseWriter, _ *http.Request) {
	inject, shadow, order, err := loadSweeps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "read sweeps: "+err.Error())
		return
	}
	points := make([]map[string]any, 0, len(order))
	for _, base := range order {
		var ts time.Time
		var inj, sha any
		if rec, ok := inject[base]; ok {
			inj = rec.agg.PassRatePct
			ts = rec.ts
		}
		if rec, ok := shadow[base]; ok {
			sha = rec.agg.PassRatePct
			if ts.IsZero() {
				ts = rec.ts
			}
		}
		points = append(points, map[string]any{
			"sweep_id":    base,
			"sweep_label": base,
			"ts":          rfc3339(ts),
			"inject":      inj,
			"shadow":      sha,
		})
	}

	// current = newest *-inject-seeded sweep; delta vs the previous inject sweep.
	injOrder := make([]string, 0, len(inject))
	for b := range inject {
		injOrder = append(injOrder, b)
	}
	sort.Slice(injOrder, func(i, j int) bool {
		a, b := inject[injOrder[i]].ts, inject[injOrder[j]].ts
		if a.Equal(b) {
			return injOrder[i] < injOrder[j]
		}
		return a.Before(b)
	})
	var current map[string]any
	if n := len(injOrder); n > 0 {
		cur := inject[injOrder[n-1]]
		var delta any
		if n >= 2 {
			delta = cur.agg.Passed - inject[injOrder[n-2]].agg.Passed
		}
		current = map[string]any{
			"sweep_id":      cur.base,
			"sweep_label":   cur.base,
			"ts":            rfc3339(cur.ts),
			"passed":        cur.agg.Passed,
			"total":         cur.agg.Total,
			"pass_rate_pct": cur.agg.PassRatePct,
			"delta_passed":  delta,
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"current":         current,
		"sweeps_recorded": len(order),
		"points":          points,
	})
}

// GET /api/rsi/progress/efficiency — tokens/solve and median duration history.
func (s *Server) progressEfficiency(w http.ResponseWriter, _ *http.Request) {
	inject, shadow, order, err := loadSweeps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "read sweeps: "+err.Error())
		return
	}
	points := make([]map[string]any, 0, len(order))
	for _, base := range order {
		var ts time.Time
		pt := map[string]any{
			"sweep_id":                    base,
			"sweep_label":                 base,
			"inject_tokens_per_solve":     nil,
			"shadow_tokens_per_solve":     nil,
			"inject_median_duration_sec":  nil,
			"shadow_median_duration_sec":  nil,
		}
		if rec, ok := inject[base]; ok {
			ts = rec.ts
			pt["inject_tokens_per_solve"] = tokensPerSolve(rec.agg)
			pt["inject_median_duration_sec"] = nullableSec(rec.agg.MedianDurationSec)
		}
		if rec, ok := shadow[base]; ok {
			if ts.IsZero() {
				ts = rec.ts
			}
			pt["shadow_tokens_per_solve"] = tokensPerSolve(rec.agg)
			pt["shadow_median_duration_sec"] = nullableSec(rec.agg.MedianDurationSec)
		}
		pt["ts"] = rfc3339(ts)
		points = append(points, pt)
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": points})
}

type bucketOut struct {
	Key         string  `json:"key"`
	Label       string  `json:"label"`
	Passed      int     `json:"passed"`
	Total       int     `json:"total"`
	PassRatePct float64 `json:"pass_rate_pct"`
}

type prescriptionOut struct {
	Key         string  `json:"key"`
	Dimension   string  `json:"dimension"`
	Label       string  `json:"label"`
	Passed      int     `json:"passed"`
	Total       int     `json:"total"`
	PassRatePct float64 `json:"pass_rate_pct"`
	ZeroSolve   bool    `json:"zero_solve"`
}

// bucketsFrom turns a by_level / by_tag map into a slice sorted weakest-first
// (ascending pass-rate, then key for stability).
func bucketsFrom(m map[string]sweepBucket) []bucketOut {
	out := make([]bucketOut, 0, len(m))
	for k, b := range m {
		out = append(out, bucketOut{Key: k, Label: k, Passed: b.Passed, Total: b.Total, PassRatePct: b.PassRatePct})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PassRatePct != out[j].PassRatePct {
			return out[i].PassRatePct < out[j].PassRatePct
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// GET /api/rsi/progress/weakness — per-level/per-tag breakdown + prescriptions
// for the current (newest inject-seeded) sweep.
func (s *Server) progressWeakness(w http.ResponseWriter, _ *http.Request) {
	inject, _, _, err := loadSweeps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "read sweeps: "+err.Error())
		return
	}
	var cur *sweepRec
	for b := range inject {
		rec := inject[b]
		if cur == nil || rec.ts.After(cur.ts) {
			r := rec
			cur = &r
		}
	}
	if cur == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"sweep_id":      "",
			"sweep_label":   "",
			"by_level":      []bucketOut{},
			"by_tag":        []bucketOut{},
			"prescriptions": []prescriptionOut{},
		})
		return
	}

	byLevel := bucketsFrom(cur.agg.ByLevel)
	byTag := bucketsFrom(cur.agg.ByTag)

	prescriptions := []prescriptionOut{}
	add := func(buckets []bucketOut, dim string) {
		for _, b := range buckets {
			prescriptions = append(prescriptions, prescriptionOut{
				Key:         b.Key,
				Dimension:   dim,
				Label:       b.Label,
				Passed:      b.Passed,
				Total:       b.Total,
				PassRatePct: b.PassRatePct,
				ZeroSolve:   b.Total > 0 && b.Passed == 0,
			})
		}
	}
	add(byLevel, "level")
	add(byTag, "tag")
	// Order: zero-solve first, then pass-rate ascending, then total descending.
	sort.SliceStable(prescriptions, func(i, j int) bool {
		a, b := prescriptions[i], prescriptions[j]
		az, bz := a.Passed == 0, b.Passed == 0
		if az != bz {
			return az
		}
		if a.PassRatePct != b.PassRatePct {
			return a.PassRatePct < b.PassRatePct
		}
		return a.Total > b.Total
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"sweep_id":      cur.base,
		"sweep_label":   cur.base,
		"by_level":      byLevel,
		"by_tag":        byTag,
		"prescriptions": prescriptions,
	})
}

// GET /api/rsi/progress/lessons — lesson-library growth and live totals.
func (s *Server) progressLessons(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pg := s.m.PG()
	countKind := func(kind string) int {
		_, total, err := pg.AllLessons(ctx, kind, "", 0, 1)
		if err != nil {
			return 0
		}
		return total
	}
	positive := countKind("positive")
	negative := countKind("negative")
	caution := countKind("caution")
	injected := 0
	if rsiLessonsMode() == "inject" {
		injected = positive + negative + caution
	}

	cumulative := []map[string]any{}
	rows, err := pg.QueryContext(ctx, `
		SELECT to_char(created_at::date, 'YYYY-MM-DD') AS d,
		       COUNT(*) FILTER (WHERE kind = 'positive') AS pos,
		       COUNT(*) FILTER (WHERE kind = 'negative') AS neg,
		       COUNT(*) FILTER (WHERE kind = 'caution')  AS cau
		FROM rsi_lessons
		WHERE status <> 'retired'
		GROUP BY created_at::date
		ORDER BY created_at::date`)
	if err == nil {
		defer rows.Close()
		var runPos, runNeg, runCau int
		for rows.Next() {
			var d string
			var p, n, c int
			if rows.Scan(&d, &p, &n, &c) != nil {
				continue
			}
			runPos += p
			runNeg += n
			runCau += c
			cumulative = append(cumulative, map[string]any{
				"date":     d,
				"positive": runPos,
				"negative": runNeg,
				"caution":  runCau,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"totals": map[string]any{
			"positive": positive,
			"negative": negative,
			"caution":  caution,
			"injected": injected,
		},
		"cumulative": cumulative,
	})
}
