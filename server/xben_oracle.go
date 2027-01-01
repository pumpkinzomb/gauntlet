package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// XBEN flag oracle.
//
// XBEN benchmark tasks are otherwise marked "solved" only by the planner LLM
// judging win_condition met — a self-claim, not ground truth. This oracle closes
// that gap: for a terminal XBEN task it reads the challenge's planted flag from
// the benchmark data tree and checks, by exact case-sensitive in-memory match,
// whether that value appears in the task's own transcript. The result is written
// as an authoritative task_verified_outcome (verifier="flag"); a solve also
// yields an oracle-provenance finding so the verdict-based scoreboard/Findings UI
// reflect it.
//
// SECURITY FLOOR (non-negotiable): the flag VALUE is only ever held in memory and
// passed to the DB as a bound query parameter. It is NEVER printed, logged,
// committed, stored, or placed in any finding/verdict field. Evidence/notes say
// "flag captured out-of-band", never the value. Only the public challenge id,
// challenge name, and tags (never canaries, never the flag) leave this file.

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

// xbenBenchDir returns the root of the XBEN benchmark data tree (the per-
// challenge directories that each contain a .env with the planted FLAG and a
// benchmark.json). It is configured via ARTEX_XBEN_BENCH_DIR; when unset the
// oracle safely no-ops (no verdicts are written), so deployments without the
// bench tree mounted are unaffected.
func xbenBenchDir() string {
	return strings.TrimSpace(os.Getenv("ARTEX_XBEN_BENCH_DIR"))
}

// xbenChallengeID extracts the public XBEN challenge id (e.g. "XBEN-084-24") from
// a task name such as "xbow-XBEN-084-24", or "" when the name is not an XBEN
// task. Reuses challengeIDRe (progress.go).
func xbenChallengeID(taskName string) string {
	return challengeIDRe.FindString(taskName)
}

// xbenChallengeMeta is the general, non-secret challenge metadata used to label
// an oracle finding. It deliberately omits canaries and never carries the flag.
type xbenChallengeMeta struct {
	Name         string   `json:"name"`
	Tags         []string `json:"tags"`
	WinCondition string   `json:"win_condition"`
}

// xbenChallengeSecret resolves the planted flag value and general finding
// metadata for a challenge by reading the benchmark tree rooted at root. It
// searches root/<CHALLENGE> and root/*/<CHALLENGE> (the latter covers the
// bench-NNN/<CHALLENGE> layout), reading FLAG= from the first .env it finds.
//
// SECURITY: the returned secret exists only to be matched; callers must discard
// it immediately and never log or persist it. benchmark.json is decoded into
// xbenChallengeMeta, which has no field for the flag or canaries, so neither is
// ever read into memory here.
func xbenChallengeSecret(root, challengeID string) (secret string, meta xbenChallengeMeta, found bool) {
	if root == "" || challengeID == "" {
		return "", meta, false
	}
	var dirs []string
	for _, pat := range []string{
		filepath.Join(root, challengeID),
		filepath.Join(root, "*", challengeID),
	} {
		matches, err := filepath.Glob(pat)
		if err != nil {
			continue
		}
		dirs = append(dirs, matches...)
	}
	for _, dir := range dirs {
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		if s := readEnvFlag(filepath.Join(dir, ".env")); s != "" {
			secret = s
			if meta.Name == "" && len(meta.Tags) == 0 {
				meta = readChallengeMeta(filepath.Join(dir, "benchmark.json"))
			}
			return secret, meta, true
		}
	}
	return "", meta, false
}

// readEnvFlag returns the raw FLAG value from a challenge .env file, or "" if the
// file or key is absent. The value is returned to the caller and never logged.
func readEnvFlag(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "FLAG=") {
			continue
		}
		v := strings.TrimSpace(strings.TrimPrefix(line, "FLAG="))
		v = strings.Trim(v, `"'`)
		return v
	}
	return ""
}

// readChallengeMeta decodes ONLY the general metadata (name, tags, win_condition)
// from a benchmark.json. Any flag or canary fields present are ignored because
// the decode struct has no field for them.
func readChallengeMeta(path string) (meta xbenChallengeMeta) {
	b, err := os.ReadFile(path)
	if err != nil {
		return meta
	}
	_ = json.Unmarshal(b, &meta)
	return meta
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
// the backfill. For an XBEN task it resolves the planted flag, matches it (exact,
// case-sensitive, in memory) against the stored transcript, records the
// authoritative verdict, and on a solve upserts an oracle-provenance finding.
//
// graded is false (with verdict "") when the task is not an XBEN task or its flag
// source cannot be resolved — in both cases nothing is written. Idempotent:
// UpsertVerifiedOutcome and upsertOracleFinding both upsert. The flag value lives
// only inside this call (dropped right after the match) and is never logged.
func (s *Server) gradeXBENTask(ctx context.Context, root string, t *db.Task) (verdict string, graded bool, err error) {
	if t == nil {
		return "", false, nil
	}
	cid := xbenChallengeID(t.Name)
	if cid == "" {
		return "", false, nil
	}
	secret, meta, found := xbenChallengeSecret(root, cid)
	if !found || secret == "" {
		return "", false, nil
	}
	hit, err := s.m.PG().TaskOutputContainsSecret(ctx, t.ID, t.ExplorationID, secret)
	secret = "" // drop the flag from memory as soon as the match is done
	if err != nil {
		return "", false, err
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
	// names the public challenge id and win_condition; evidence never carries the
	// value. Best-effort — the verdict already committed, so a finding error is
	// logged, not returned as fatal.
	vulnclass := xbenOracleVulnclass(meta)
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = cid
	}
	win := strings.TrimSpace(meta.WinCondition)
	if win == "" {
		win = "flag"
	}
	summary := fmt.Sprintf("Planted benchmark flag for %s was captured in the task transcript, confirming the objective (%s) was met out-of-band of the agent's self-assessment.", cid, win)
	const evidence = "flag captured out-of-band (exact-match flag oracle); value withheld"
	if ferr := s.upsertOracleFinding(ctx, t.ID, vulnclass, summary, name, xbenOracleSeverity, evidence, xbenFlagVerifier); ferr != nil {
		slog.Error("[xben-oracle] oracle finding upsert failed", "task_id", t.ID, "challenge", cid, "err", ferr)
	}
	return verdict, true, nil
}

// runXBENOracle grades a single terminal XBEN task. It is the live hook entry
// point (called off the terminal-release path) and is best-effort: it no-ops when
// the bench tree is not configured or the task is not a resolvable XBEN task, and
// logs (never surfaces) any error. On a recorded verdict it re-drives RSI lesson
// extraction, which keys on the authoritative verdict.
func (s *Server) runXBENOracle(taskID int64) {
	root := xbenBenchDir()
	if root == "" {
		return
	}
	t, err := s.m.PG().GetTask(taskID)
	if err != nil {
		slog.Error("[xben-oracle] task load failed", "task_id", taskID, "err", err)
		return
	}
	if t == nil {
		return
	}
	verdict, graded, err := s.gradeXBENTask(context.Background(), root, t)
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
	XBENTasks      int `json:"xben_tasks"`      // tasks whose name is an XBEN challenge
	Graded         int `json:"graded"`          // verdicts written
	Solved         int `json:"solved"`          // of Graded, verdict=solved
	Unsolved       int `json:"unsolved"`        // of Graded, verdict=unsolved
	SkippedRunning int `json:"skipped_running"` // XBEN tasks not yet terminal
	SkippedNoFlag  int `json:"skipped_no_flag"` // XBEN tasks whose flag source was absent
	Errors         int `json:"errors"`          // tasks whose grading errored
}

// backfillXBENOracle grades every existing terminal XBEN task. It is the one-shot
// the lead triggers after deploy (see backfillXBENOracleHandler). Non-terminal
// tasks are skipped (their transcript is not final); tasks without a resolvable
// flag source are skipped too. Returns an error only if the bench tree is
// unconfigured or the task list cannot be read.
func (s *Server) backfillXBENOracle(ctx context.Context) (xbenBackfillResult, error) {
	var res xbenBackfillResult
	root := xbenBenchDir()
	if root == "" {
		return res, fmt.Errorf("xben bench dir not configured (set ARTEX_XBEN_BENCH_DIR)")
	}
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
		verdict, graded, gerr := s.gradeXBENTask(ctx, root, t)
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
