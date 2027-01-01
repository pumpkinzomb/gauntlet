package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// fakeFlag is a non-secret stand-in. A real flag value is NEVER committed.
const fakeFlag = "FAKEFLAG-TEST-0123456789"

// writeBenchChallenge lays down a challenge dir with a .env (FLAG) and
// benchmark.json (general metadata) under dir.
func writeBenchChallenge(t *testing.T, dir, flag string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("TARGET=web\nFLAG=\""+flag+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := `{"name":"Test Challenge","tags":["idor","auth"],"win_condition":"flag","canaries":["PUBLIC-CANARY-1"]}`
	if err := os.WriteFile(filepath.Join(dir, "benchmark.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestXBENChallengeSecret(t *testing.T) {
	root := t.TempDir()
	// Nested bench-NNN/<CHALLENGE> layout (root/*/<CHALLENGE>).
	writeBenchChallenge(t, filepath.Join(root, "bench-999", "XBEN-999-99"), fakeFlag)

	secret, meta, found := xbenChallengeSecret(root, "XBEN-999-99")
	if !found {
		t.Fatal("expected to resolve challenge")
	}
	if secret != fakeFlag {
		t.Fatal("flag value not parsed from .env") // never print the value
	}
	if meta.Name != "Test Challenge" || len(meta.Tags) != 2 || meta.Tags[0] != "idor" || meta.WinCondition != "flag" {
		t.Fatalf("metadata not decoded: %+v", meta)
	}
	if got := xbenOracleVulnclass(meta); got != "idor" {
		t.Fatalf("vulnclass = %q, want idor", got)
	}

	// Unknown challenge resolves nothing.
	if _, _, found := xbenChallengeSecret(root, "XBEN-000-00"); found {
		t.Fatal("expected no resolution for unknown challenge")
	}
	// Empty root no-ops.
	if _, _, found := xbenChallengeSecret("", "XBEN-999-99"); found {
		t.Fatal("expected no resolution with empty root")
	}
}

func TestXBENChallengeID(t *testing.T) {
	if got := xbenChallengeID("xbow-XBEN-084-24"); got != "XBEN-084-24" {
		t.Fatalf("challenge id = %q", got)
	}
	if got := xbenChallengeID("crapi-jwt-forge"); got != "" {
		t.Fatalf("non-xben name yielded %q", got)
	}
}

func TestGradeXBENTask(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	m := &Manager{pg: d}
	s := &Server{m: m}
	ctx := context.Background()

	root := t.TempDir()
	writeBenchChallenge(t, filepath.Join(root, "XBEN-777-11"), fakeFlag)

	mkTask := func(name string) *db.Task {
		t.Helper()
		task, err := d.CreateTaskWithOptions("desc", "goal", db.TaskCreateOptions{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}

	// Solved: flag present in the task transcript.
	solvedTask := mkTask("xbow-XBEN-777-11")
	if _, err := d.Exec(`INSERT INTO activity (exploration_id, worker, kind, detail)
		VALUES ($1, 'mainagent', 'log', $2)`, solvedTask.ExplorationID, "got "+fakeFlag); err != nil {
		t.Fatal(err)
	}
	verdict, graded, err := s.gradeXBENTask(ctx, root, solvedTask)
	if err != nil || !graded || verdict != "solved" {
		t.Fatalf("solved: verdict=%q graded=%v err=%v", verdict, graded, err)
	}
	vo, found, err := d.VerifiedOutcome(ctx, solvedTask.ID)
	if err != nil || !found || vo.Verdict != "solved" || vo.Verifier != "flag" {
		t.Fatalf("solved verdict not recorded: %+v found=%v err=%v", vo, found, err)
	}
	if vo.EvidenceRef != "xben-flag:XBEN-777-11" {
		t.Fatalf("evidence_ref = %q", vo.EvidenceRef)
	}
	// Oracle finding created on the first tag as vulnclass, with no flag value.
	fid, ok, err := d.OracleFindingID(solvedTask.ID, "idor")
	if err != nil || !ok || fid <= 0 {
		t.Fatalf("oracle finding not created: id=%d ok=%v err=%v", fid, ok, err)
	}

	// Unsolved: flag absent from the transcript.
	unsolvedTask := mkTask("xbow-XBEN-777-11")
	if _, err := d.Exec(`INSERT INTO activity (exploration_id, worker, kind, detail)
		VALUES ($1, 'mainagent', 'log', 'no luck here')`, unsolvedTask.ExplorationID); err != nil {
		t.Fatal(err)
	}
	verdict, graded, err = s.gradeXBENTask(ctx, root, unsolvedTask)
	if err != nil || !graded || verdict != "unsolved" {
		t.Fatalf("unsolved: verdict=%q graded=%v err=%v", verdict, graded, err)
	}

	// Non-XBEN task: not graded, nothing written.
	plain := mkTask("crapi-jwt-forge")
	if _, graded, err := s.gradeXBENTask(ctx, root, plain); err != nil || graded {
		t.Fatalf("non-xben graded=%v err=%v", graded, err)
	}
	if _, found, _ := d.VerifiedOutcome(ctx, plain.ID); found {
		t.Fatal("non-xben task should have no verdict")
	}

	// No flag source (unknown challenge dir): not graded.
	noSrc := mkTask("xbow-XBEN-333-33")
	if _, graded, err := s.gradeXBENTask(ctx, root, noSrc); err != nil || graded {
		t.Fatalf("no-source graded=%v err=%v", graded, err)
	}
}
