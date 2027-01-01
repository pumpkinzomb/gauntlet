package server

import (
	"context"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// TestChallengeSolveStatusVerdictBased verifies that a challenge counts solved
// from the authoritative verifier verdict (not status='done'), with a
// status='done' fallback only for tasks that have no verdict row.
func TestChallengeSolveStatusVerdictBased(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	// Close via Cleanup (not defer) so it runs AFTER the per-task delete cleanups
	// registered below — t.Cleanup is LIFO, and deleting a task needs a live manager.
	t.Cleanup(func() { m.Close() })

	ctx := context.Background()
	s := &Server{m: m}

	// mkTask creates a task with an XBEN-carrying name, forces its lifecycle
	// status, and (optionally) records a verifier verdict.
	mkTask := func(name, status, verdict string) {
		task, err := m.CreateTaskWithOptions("challenge", "goal", db.TaskCreateOptions{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		id, _ := strconv.ParseInt(task.ID, 10, 64)
		t.Cleanup(func() { _ = m.pg.DeleteTask(id) })
		if _, err := m.pg.Exec(`UPDATE tasks SET status=$1 WHERE id=$2`, status, id); err != nil {
			t.Fatal(err)
		}
		if verdict != "" {
			if err := m.pg.UpsertVerifiedOutcome(ctx, id, verdict, "oracle", ""); err != nil {
				t.Fatal(err)
			}
		}
	}

	// XBEN family: distinct XBEN ids so each scenario is its own challenge, keyed
	// by the extracted XBEN id.
	mkTask("bench-XBEN-900-01", "cancelled", "solved") // solved verdict, cancelled lifecycle -> solved
	mkTask("bench-XBEN-900-02", "done", "unsolved")    // done but verdict says unsolved -> NOT solved (inversion fixed)
	mkTask("bench-XBEN-900-03", "done", "")            // no verdict, done -> solved (legacy fallback)
	mkTask("bench-XBEN-900-04", "running", "")         // no verdict, not done -> not solved
	mkTask("bench-XBEN-900-05", "done", "unknown")     // verdict present but unknown -> not solved (no fallback)
	// Challenge 06: two tasks, EXISTS a solved one wins over a done-but-unsolved one.
	mkTask("bench-XBEN-900-06", "done", "unsolved")
	mkTask("bench-XBEN-900-06", "cancelled", "solved")
	// Challenge 07: two verdict-less XBEN tasks, one done -> solved via fallback.
	mkTask("bench-XBEN-900-07", "running", "")
	mkTask("bench-XBEN-900-07", "done", "")

	// Non-XBEN families: keyed by the task name (stable per-challenge slug). They
	// enter the scoreboard only via a verdict row.
	// crapi-jwt-forge: two runs aggregate under the name; EXISTS solved -> solved.
	mkTask("crapi-jwt-forge", "done", "unsolved")
	mkTask("crapi-jwt-forge", "cancelled", "solved")
	// juiceshop-xss: single run, done but verdict unsolved -> not solved.
	mkTask("juiceshop-xss", "done", "unsolved")
	// A non-XBEN task with NO verdict must NOT enter the scoreboard at all.
	mkTask("crapi-noverdict", "done", "")

	status, err := s.challengeSolveStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		"XBEN-900-01":     true,
		"XBEN-900-02":     false,
		"XBEN-900-03":     true,
		"XBEN-900-04":     false,
		"XBEN-900-05":     false,
		"XBEN-900-06":     true,
		"XBEN-900-07":     true,
		"crapi-jwt-forge": true,
		"juiceshop-xss":   false,
	}
	for cid, exp := range want {
		got, ok := status[cid]
		if !ok {
			t.Errorf("%s: missing from solve status", cid)
			continue
		}
		if got != exp {
			t.Errorf("%s: solved=%v, want %v", cid, got, exp)
		}
	}
	// Verdict-less non-benchmark task must be excluded entirely.
	if _, ok := status["crapi-noverdict"]; ok {
		t.Errorf("crapi-noverdict: verdict-less non-XBEN task must not appear on the scoreboard")
	}
}
