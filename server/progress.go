package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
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

// challengeIDRe extracts the XBEN challenge id (e.g. "XBEN-084-24") from a task
// name such as "xbow-XBEN-084-24". The id is a public challenge identifier, not
// a secret.
var challengeIDRe = regexp.MustCompile(`XBEN-[0-9]+-[0-9]+`)

// challengeMeta is the per-challenge dimension metadata (level + tags) harvested
// from sweep report files. matched_flag and other answer values are NOT in the
// decode struct below, so they are never read.
type challengeMeta struct {
	level    int
	tags     []string
	hasLevel bool
}

// sweepResultMeta decodes ONLY the metadata fields of a per-challenge result.
// matched_flag / error / token fields have no struct field here on purpose.
type sweepResultMeta struct {
	ChallengeID string   `json:"challenge_id"`
	Level       int      `json:"level"`
	Tags        []string `json:"tags"`
}

type sweepResultsFile struct {
	Results []sweepResultMeta `json:"results"`
}

// loadChallengeMeta scans every sweep file in the sweeps dir and builds a
// challenge_id -> {level, tags} map (first occurrence wins). This is the union
// of challenge dimension metadata across all sweeps, independent of which
// series a file belongs to.
func loadChallengeMeta() map[string]challengeMeta {
	out := map[string]challengeMeta{}
	paths, err := filepath.Glob(filepath.Join(sweepsDir(), "*.json"))
	if err != nil {
		return out
	}
	for _, p := range paths {
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			continue
		}
		var f sweepResultsFile
		if json.Unmarshal(b, &f) != nil {
			continue
		}
		for _, r := range f.Results {
			if r.ChallengeID == "" {
				continue
			}
			if _, ok := out[r.ChallengeID]; ok {
				continue
			}
			out[r.ChallengeID] = challengeMeta{level: r.Level, tags: r.Tags, hasLevel: r.Level > 0}
		}
	}
	return out
}

// challengeSolveStatus returns, for each distinct benchmark challenge that has a
// task in the DB, whether any of its tasks was solved. It spans every target
// family:
//
//   - XBEN tasks key by their public XBEN id (regex over the name), so retries of
//     the same challenge aggregate.
//   - Non-XBEN oracle families (crapi, juiceshop, drost, ...) key by the task name
//     itself, which the orchestrator uses as a stable per-challenge slug (e.g.
//     "crapi-jwt-forge"), so repeated runs of that challenge aggregate too.
//
// Population: a task is in scope iff its name carries an XBEN id (legacy XBEN,
// with or without a verdict) OR it has a verifier verdict row (the non-XBEN
// families always record one). This deliberately excludes ad-hoc, non-benchmark
// tasks — a verdict-less task with no XBEN id never enters the scoreboard.
//
// Solved: the authoritative signal is the out-of-band verifier verdict
// (task_verified_outcome.verdict) — a task counts solved iff verdict='solved'.
// status='done' is NOT solved: the orchestrator cancels a task the moment the
// oracle confirms a solve (to save budget), so solved tasks end 'cancelled' while
// failures run to 'done'; counting done-as-solved is inverted. For tasks with no
// verdict row (legacy XBEN runs not wired to the verdict endpoint) we fall back to
// the old status='done' heuristic so their behaviour does not regress. A challenge
// is solved iff EXISTS a task with verdict='solved', OR a verdict-less task is
// 'done'. A non-'solved' verdict (unsolved/unknown) never counts via the fallback.
//
// It reads only the task name (for the challenge id), status and verdict — never
// any flag value.
func (s *Server) challengeSolveStatus(ctx context.Context) (map[string]bool, error) {
	rows, err := s.m.PG().QueryContext(ctx, `
		SELECT COALESCE((regexp_match(t.name, 'XBEN-[0-9]+-[0-9]+'))[1], t.name) AS cid,
		       bool_or(COALESCE(vo.verdict, '') = 'solved'
		               OR (vo.verdict IS NULL AND t.status = 'done')) AS solved
		FROM tasks t
		LEFT JOIN task_verified_outcome vo ON vo.task_id = t.id
		WHERE t.name ~ 'XBEN-[0-9]+-[0-9]+' OR vo.task_id IS NOT NULL
		GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var cid string
		var solved bool
		if rows.Scan(&cid, &solved) != nil {
			continue
		}
		if cid != "" {
			out[cid] = solved
		}
	}
	return out, rows.Err()
}

// challengeTaskStatusCounts returns a display-status -> count map over the SAME
// benchmark task population as challengeSolveStatus (every XBEN-named task plus
// every task with a verifier verdict row — all target families). Each task is
// counted exactly once, including retries of the same challenge, so this is a
// task-level tally that is deliberately independent of the distinct-challenge
// solve-rate headline. It reads only task status and end_reason — never any flag
// value — and resolves each pair through the shared db taxonomy so the keys match
// the frontend's.
func (s *Server) challengeTaskStatusCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.m.PG().QueryContext(ctx, `
		SELECT t.status, COALESCE(t.end_reason, '')
		FROM tasks t
		LEFT JOIN task_verified_outcome vo ON vo.task_id = t.id
		WHERE t.name ~ 'XBEN-[0-9]+-[0-9]+' OR vo.task_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var status, endReason string
		if rows.Scan(&status, &endReason) != nil {
			continue
		}
		key := resolveDisplayStatus(status, displayEndReason(status, endReason))
		out[key]++
	}
	return out, rows.Err()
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
func (s *Server) progressOverview(w http.ResponseWriter, r *http.Request) {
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

	// Headline = the real full-benchmark status from the DB (distinct challenges
	// across all target families; a challenge counts solved if any of its tasks has
	// a verifier verdict of 'solved', with a status='done' fallback for verdict-less
	// tasks — see challengeSolveStatus), NOT a single small sweep file. The
	// sweep-over-sweep trend (points, above) stays as it is — sweep history.
	var current map[string]any
	if status, serr := s.challengeSolveStatus(r.Context()); serr == nil && len(status) > 0 {
		total := len(status)
		solved := 0
		for _, ok := range status {
			if ok {
				solved++
			}
		}
		rate := 0.0
		if total > 0 {
			rate = 100 * float64(solved) / float64(total)
		}
		// Carry the newest sweep's identity/time so the page's "last sweep" meta
		// stays truthful about sweep recency; the figures themselves are DB-derived.
		label, ts := "live", time.Now()
		if n := len(order); n > 0 {
			label = order[n-1]
			if rec, ok := inject[label]; ok {
				ts = rec.ts
			} else if rec, ok := shadow[label]; ok {
				ts = rec.ts
			}
		}
		current = map[string]any{
			"sweep_id":      label,
			"sweep_label":   label,
			"ts":            rfc3339(ts),
			"passed":        solved,
			"total":         total,
			"pass_rate_pct": rate,
			// No honest sweep-to-sweep delta for a full-benchmark snapshot.
			"delta_passed": nil,
		}
	}

	// Task-level status tally over the same benchmark population as the headline.
	// Independent of the distinct-challenge solve rate above: this counts every
	// task once (retries included), keyed by the shared display taxonomy. On any
	// query error we omit the field entirely rather than send fabricated zeros,
	// so an older/erroring server simply hides the panel on the frontend.
	var statusCounts map[string]int
	if c, cerr := s.challengeTaskStatusCounts(r.Context()); cerr == nil {
		statusCounts = c
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"current":            current,
		"sweeps_recorded":    len(order),
		"points":             points,
		"task_status_counts": statusCounts,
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

// bucketsFromTally turns a label -> {passed,total} map into a slice sorted
// weakest-first (ascending pass-rate, then key for stability).
func bucketsFromTally(m map[string]*tally) []bucketOut {
	out := make([]bucketOut, 0, len(m))
	for k, t := range m {
		rate := 0.0
		if t.total > 0 {
			rate = 100 * float64(t.passed) / float64(t.total)
		}
		out = append(out, bucketOut{Key: k, Label: k, Passed: t.passed, Total: t.total, PassRatePct: rate})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PassRatePct != out[j].PassRatePct {
			return out[i].PassRatePct < out[j].PassRatePct
		}
		return out[i].Key < out[j].Key
	})
	return out
}

type tally struct{ passed, total int }

// GET /api/rsi/progress/weakness — per-level / per-tag breakdown + prescriptions
// across the FULL benchmark: every distinct challenge in the DB (all target
// families, see challengeSolveStatus), joined with its sweep-derived dimension
// metadata (level + tags). This surfaces the genuinely weak buckets rather than a
// single small sweep. Challenges with no sweep metadata — which includes the
// non-XBEN families (crapi, juiceshop) that carry no benchmark.json level/tags —
// degrade gracefully into the "unmapped" level and tag so their totals still show
// rather than being dropped.
func (s *Server) progressWeakness(w http.ResponseWriter, r *http.Request) {
	status, err := s.challengeSolveStatus(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "read challenge status: "+err.Error())
		return
	}
	meta := loadChallengeMeta()

	levelAgg := map[string]*tally{}
	tagAgg := map[string]*tally{}
	bump := func(m map[string]*tally, key string, solved bool) {
		t := m[key]
		if t == nil {
			t = &tally{}
			m[key] = t
		}
		t.total++
		if solved {
			t.passed++
		}
	}
	for cid, solved := range status {
		cm, ok := meta[cid]
		levelKey := "unmapped"
		if ok && cm.hasLevel {
			levelKey = fmt.Sprintf("L%d", cm.level)
		}
		bump(levelAgg, levelKey, solved)
		if ok && len(cm.tags) > 0 {
			for _, tag := range cm.tags {
				bump(tagAgg, tag, solved)
			}
		} else {
			bump(tagAgg, "unmapped", solved)
		}
	}

	byLevel := bucketsFromTally(levelAgg)
	byTag := bucketsFromTally(tagAgg)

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
		"sweep_id":      "db-status",
		"sweep_label":   "all challenges",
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
