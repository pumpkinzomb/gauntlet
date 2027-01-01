package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// XBEN flag oracle.
//
// XBEN benchmark tasks are otherwise marked "solved" only by the planner LLM
// judging win_condition met — a self-claim, not ground truth. This oracle closes
// that gap: for a terminal XBEN task it resolves the challenge's TRUE planted flag
// and checks, by exact case-sensitive in-memory match, whether that value appears
// in the task's own stored transcript. The result is written as an authoritative
// task_verified_outcome (verifier="flag"); a solve also yields an oracle-
// provenance finding so the verdict-based scoreboard/Findings UI reflect it.
//
// Flag source: the benchmark sweep result files (ARTEX_SWEEPS_DIR, the same dir
// the Progress dashboard reads). Each results[] entry records the run's
// challenge_id, task_id and matched_flag — the flag the external harness actually
// captured for that run, which is the exact value present in that run's
// transcript. The planted flag is regenerated per build generation (NOT derivable
// from the committed challenge .env, which is a stale placeholder of a different
// scheme), so the sweep record is the only reliable source of the value that was
// live. Candidate flags for a task are its own task_id's matched_flag plus every
// distinct matched_flag seen for its challenge; a solve is an exact match of ANY
// candidate (64-hex flag bodies make a false match impossible).
//
// SECURITY FLOOR (non-negotiable): the flag VALUE is only ever held in memory and
// passed to the DB as a bound query parameter. It is NEVER printed, logged,
// committed, stored, or placed in any finding/verdict field. Evidence/notes say
// "flag captured out-of-band", never the value. This reader deliberately decodes
// matched_flag (which the Progress dashboard's sweepAgg avoids) but keeps it
// in-memory only; only the public challenge id, name and tags ever leave here.

const (
	// xbenFlagVerifier labels the verifier that produced the verdict/finding. It
	// is the out-of-band flag check — the same public label as win_condition.
	xbenFlagVerifier = "flag"
	// xbenOracleSeverity is the severity of an oracle-confirmed XBEN solve. A
	// captured planted flag is a fully proven objective, so it is high.
	xbenOracleSeverity = "high"
	// xbenDefaultVulnclass is used when a challenge carries no tags to derive a
	// vuln class from.
	xbenDefaultVulnclass = "xben"
)

// xbenChallengeID extracts the public XBEN challenge id (e.g. "XBEN-084-24") from
// a task name such as "xbow-XBEN-084-24", or "" when the name is not an XBEN
// task. Reuses challengeIDRe (progress.go).
func xbenChallengeID(taskName string) string {
	return challengeIDRe.FindString(taskName)
}

// xbenChallengeMeta is the general, non-secret challenge metadata used to label
// an oracle finding. It carries no flag.
type xbenChallengeMeta struct {
	Name string
	Tags []string
}

// xbenSweepResult decodes ONLY the fields the oracle needs from a per-challenge
// sweep result. matched_flag IS decoded (the oracle needs the value to match) and
// is held in memory only — never logged or stored.
type xbenSweepResult struct {
	ChallengeID string   `json:"challenge_id"`
	TaskID      string   `json:"task_id"`
	Name        string   `json:"name"`
	Tags        []string `json:"tags"`
	MatchedFlag string   `json:"matched_flag"`
}

type xbenSweepFile struct {
	Results []xbenSweepResult `json:"results"`
}

// xbenFlagSource is the in-memory index built from the sweep result files. The
// flag values it holds are transient (one per backfill/hook call) and never
// logged or persisted.
type xbenFlagSource struct {
	taskFlags      map[string][]string          // task_id -> matched flag(s) for that exact run
	challengeFlags map[string][]string          // challenge_id -> distinct matched flags across runs
	meta           map[string]xbenChallengeMeta // challenge_id -> name/tags for finding labels
}

// known reports how many distinct challenges have at least one recovered flag —
// a flag-free health signal for the backfill summary.
func (s *xbenFlagSource) known() int { return len(s.challengeFlags) }

// loadXBENFlagSource builds the flag index from every *.json sweep file in dir.
// It never returns nil: an unreadable/empty dir yields an empty source (the
// oracle then grades nothing, a safe no-op). Flag values are read into memory
// only; nothing here is logged.
func loadXBENFlagSource(dir string) *xbenFlagSource {
	src := &xbenFlagSource{
		taskFlags:      map[string][]string{},
		challengeFlags: map[string][]string{},
		meta:           map[string]xbenChallengeMeta{},
	}
	if strings.TrimSpace(dir) == "" {
		return src
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return src
	}
	addUnique := func(m map[string][]string, key, val string) {
		for _, v := range m[key] {
			if v == val {
				return
			}
		}
		m[key] = append(m[key], val)
	}
	for _, p := range paths {
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			continue
		}
		var f xbenSweepFile
		if json.Unmarshal(b, &f) != nil {
			continue
		}
		for _, r := range f.Results {
			cid := strings.TrimSpace(r.ChallengeID)
			flag := strings.TrimSpace(r.MatchedFlag)
			if flag != "" {
				if tid := strings.TrimSpace(r.TaskID); tid != "" {
					addUnique(src.taskFlags, tid, flag)
				}
				if cid != "" {
					addUnique(src.challengeFlags, cid, flag)
				}
			}
			if cid == "" {
				continue
			}
			// First entry that carries labels wins; never overwrite with blanks.
			if m, ok := src.meta[cid]; !ok || (m.Name == "" && len(m.Tags) == 0) {
				if strings.TrimSpace(r.Name) != "" || len(r.Tags) > 0 {
					src.meta[cid] = xbenChallengeMeta{Name: strings.TrimSpace(r.Name), Tags: r.Tags}
				}
			}
		}
	}
	return src
}

// candidateFlags returns the flags to test for a task: its own task_id's recorded
// flag(s) first, then every distinct flag seen for its challenge. Deduplicated.
func (s *xbenFlagSource) candidateFlags(taskID int64, challengeID string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(vals []string) {
		for _, v := range vals {
			if v != "" && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	add(s.taskFlags[strconv.FormatInt(taskID, 10)])
	add(s.challengeFlags[challengeID])
	return out
}

// xbenOracleVulnclass derives a general vuln class for the oracle finding from the
// challenge's first tag, falling back to a generic label. Tags are public
// challenge dimension metadata, safe to surface.
func xbenOracleVulnclass(meta xbenChallengeMeta) string {
	for _, t := range meta.Tags {
		if t = strings.TrimSpace(t); t != "" {
			return t
		}
	}
	return xbenDefaultVulnclass
}

// gradeXBENTask is the shared oracle core used by both the live terminal hook and
// the backfill. For an XBEN task it matches the challenge's true flag(s) (exact,
// case-sensitive, in memory) against the stored transcript, records the
// authoritative verdict, and on a solve upserts an oracle-provenance finding.
//
// graded is false (with verdict "") when the task is not an XBEN task or no flag
// is known for it — in both cases nothing is written. Idempotent:
// UpsertVerifiedOutcome and upsertOracleFinding both upsert. Flag values live only
// inside this call and are never logged.
func (s *Server) gradeXBENTask(ctx context.Context, src *xbenFlagSource, t *db.Task) (verdict string, graded bool, err error) {
	if t == nil || src == nil {
		return "", false, nil
	}
	cid := xbenChallengeID(t.Name)
	if cid == "" {
		return "", false, nil
	}
	cands := src.candidateFlags(t.ID, cid)
	if len(cands) == 0 {
		return "", false, nil
	}
	hit := false
	for _, flag := range cands {
		ok, merr := s.m.PG().TaskOutputContainsSecret(ctx, t.ID, t.ExplorationID, flag)
		if merr != nil {
			return "", false, merr
		}
		if ok {
			hit = true
			break
		}
	}
	verdict = "unsolved"
	if hit {
		verdict = "solved"
	}
	// evidence_ref carries only the public challenge id, never the flag.
	if err := s.m.PG().UpsertVerifiedOutcome(ctx, t.ID, verdict, xbenFlagVerifier, "xben-flag:"+cid); err != nil {
		return "", false, err
	}
	if !hit {
		return verdict, true, nil
	}
	// A solve gets a verified oracle-provenance finding so the verdict-based
	// scoreboard/Findings UI reflect it. All fields are general/public: summary
	// names the public challenge id; evidence never carries the value. Best-effort
	// — the verdict already committed, so a finding error is logged, not fatal.
	meta := src.meta[cid]
	vulnclass := xbenOracleVulnclass(meta)
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = cid
	}
	summary := fmt.Sprintf("Planted benchmark flag for %s was captured in the task transcript, confirming the target was solved out-of-band of the agent's self-assessment.", cid)
	const evidence = "flag captured out-of-band (exact-match flag oracle); value withheld"
	if ferr := s.upsertOracleFinding(ctx, t.ID, vulnclass, summary, name, xbenOracleSeverity, evidence, xbenFlagVerifier); ferr != nil {
		slog.Error("[xben-oracle] oracle finding upsert failed", "task_id", t.ID, "challenge", cid, "err", ferr)
	}
	return verdict, true, nil
}

// runXBENOracle grades a single terminal XBEN task. It is the live hook entry
// point (called off the terminal-release path) and is best-effort: it no-ops when
// no flag is known for the task, and logs (never surfaces) any error. On a
// recorded verdict it re-drives RSI lesson extraction, which keys on the verdict.
func (s *Server) runXBENOracle(taskID int64) {
	t, err := s.m.PG().GetTask(taskID)
	if err != nil {
		slog.Error("[xben-oracle] task load failed", "task_id", taskID, "err", err)
		return
	}
	if t == nil || xbenChallengeID(t.Name) == "" {
		return
	}
	src := loadXBENFlagSource(sweepsDir())
	verdict, graded, err := s.gradeXBENTask(context.Background(), src, t)
	if err != nil {
		slog.Error("[xben-oracle] grade failed", "task_id", taskID, "challenge", xbenChallengeID(t.Name), "err", err)
		return
	}
	if !graded {
		return
	}
	slog.Info("[xben-oracle] recorded verdict", "task_id", taskID, "challenge", xbenChallengeID(t.Name), "verdict", verdict)
	go s.m.extractLessons(taskID)
}

// xbenBackfillResult is the (flag-free) summary the backfill returns.
type xbenBackfillResult struct {
	KnownFlagChallenges int `json:"known_flag_challenges"` // challenges with a recovered flag in the sweep files
	XBENTasks           int `json:"xben_tasks"`            // tasks whose name is an XBEN challenge
	Graded              int `json:"graded"`                // verdicts written
	Solved              int `json:"solved"`                // of Graded, verdict=solved
	Unsolved            int `json:"unsolved"`              // of Graded, verdict=unsolved
	SkippedRunning      int `json:"skipped_running"`       // XBEN tasks not yet terminal
	SkippedNoFlag       int `json:"skipped_no_flag"`       // XBEN tasks with no known flag
	Errors              int `json:"errors"`                // tasks whose grading errored
}

// backfillXBENOracle grades every existing terminal XBEN task. It is the one-shot
// the lead triggers after deploy (see backfillXBENOracleHandler). Non-terminal
// tasks are skipped (their transcript is not final); tasks with no known flag are
// skipped too. Returns an error only if the task list cannot be read.
func (s *Server) backfillXBENOracle(ctx context.Context) (xbenBackfillResult, error) {
	var res xbenBackfillResult
	src := loadXBENFlagSource(sweepsDir())
	res.KnownFlagChallenges = src.known()
	tasks, err := s.m.PG().ListTasks()
	if err != nil {
		return res, err
	}
	for _, t := range tasks {
		if xbenChallengeID(t.Name) == "" {
			continue
		}
		res.XBENTasks++
		if !isTerminalStatus(t.Status) {
			res.SkippedRunning++
			continue
		}
		verdict, graded, gerr := s.gradeXBENTask(ctx, src, t)
		if gerr != nil {
			res.Errors++
			slog.Error("[xben-oracle] backfill grade failed", "task_id", t.ID, "challenge", xbenChallengeID(t.Name), "err", gerr)
			continue
		}
		if !graded {
			res.SkippedNoFlag++
			continue
		}
		res.Graded++
		switch verdict {
		case "solved":
			res.Solved++
		case "unsolved":
			res.Unsolved++
		}
		go s.m.extractLessons(t.ID)
	}
	return res, nil
}

// backfillXBENOracleHandler runs the one-shot XBEN backfill and returns its
// flag-free summary. The lead triggers it after deploy
// (POST /api/xben/oracle/backfill). It is safe to re-run: every write is an
// idempotent upsert.
func (s *Server) backfillXBENOracleHandler(w http.ResponseWriter, r *http.Request) {
	res, err := s.backfillXBENOracle(r.Context())
	if err != nil {
		slog.Error("[xben-oracle] backfill failed", "err", err)
		writeErr(w, 500, "xben oracle backfill failed: "+err.Error())
		return
	}
	writeJSON(w, 200, res)
}
