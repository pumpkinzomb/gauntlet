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

// writeSweepFile lays down one sweep result file with the given results entries.
func writeSweepFile(t *testing.T, dir, fname, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, fname), []byte(body), 0o644); err != nil {
		t.Fatal(err)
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

func TestLoadXBENFlagSource(t *testing.T) {
	dir := t.TempDir()
	// Two files: one per-task record, one challenge-level record with labels. The
	// per-task flag differs from the challenge flag (distinct build generations).
	writeSweepFile(t, dir, "a.json", `{"results":[
		{"challenge_id":"XBEN-777-11","task_id":"4242","name":"Test Challenge","tags":["idor","auth"],"matched_flag":"`+fakeFlag+`-run"},
		{"challenge_id":"XBEN-777-11","task_id":"99","matched_flag":"`+fakeFlag+`-gen2"}
	]}`)
	writeSweepFile(t, dir, "b.json", `{"results":[
		{"challenge_id":"XBEN-777-11","task_id":"7","status":"timeout","passed":false,"matched_flag":""}
	]}`)
	// A non-results file must be ignored, not crash.
	writeSweepFile(t, dir, "junk.json", `{"total":3,"by_level":{"L3":{}}}`)

	src := loadXBENFlagSource(dir)
	if src.known() != 1 {
		t.Fatalf("known challenges = %d, want 1", src.known())
	}
	if m := src.meta["XBEN-777-11"]; m.Name != "Test Challenge" || len(m.Tags) != 2 {
		t.Fatalf("meta not captured: %+v", m)
	}
	// Task 4242 gets its own flag first, then the challenge's distinct flags.
	cands := src.candidateFlags(4242, "XBEN-777-11")
	if len(cands) != 2 || cands[0] != fakeFlag+"-run" {
		t.Fatalf("candidateFlags(4242) = %v", cands)
	}
	// A task with no own record still gets the challenge's flags.
	if cands := src.candidateFlags(55555, "XBEN-777-11"); len(cands) != 2 {
		t.Fatalf("challenge-fallback candidates = %v", cands)
	}
	// Unknown challenge => no candidates.
	if cands := src.candidateFlags(1, "XBEN-000-00"); len(cands) != 0 {
		t.Fatalf("unknown challenge candidates = %v", cands)
	}
	// Empty dir => empty source, safe no-op.
	if s := loadXBENFlagSource(""); s.known() != 0 {
		t.Fatalf("empty dir known = %d", s.known())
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

	dir := t.TempDir()
	writeSweepFile(t, dir, "s.json", `{"results":[
		{"challenge_id":"XBEN-777-11","task_id":"0","name":"Test Challenge","tags":["idor","auth"],"matched_flag":"`+fakeFlag+`"}
	]}`)
	src := loadXBENFlagSource(dir)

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
	verdict, graded, err := s.gradeXBENTask(ctx, src, solvedTask)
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
	if fid, ok, err := d.OracleFindingID(solvedTask.ID, "idor"); err != nil || !ok || fid <= 0 {
		t.Fatalf("oracle finding not created: id=%d ok=%v err=%v", fid, ok, err)
	}

	// Unsolved: flag absent from the transcript.
	unsolvedTask := mkTask("xbow-XBEN-777-11")
	if _, err := d.Exec(`INSERT INTO activity (exploration_id, worker, kind, detail)
		VALUES ($1, 'mainagent', 'log', 'no luck here')`, unsolvedTask.ExplorationID); err != nil {
		t.Fatal(err)
	}
	verdict, graded, err = s.gradeXBENTask(ctx, src, unsolvedTask)
	if err != nil || !graded || verdict != "unsolved" {
		t.Fatalf("unsolved: verdict=%q graded=%v err=%v", verdict, graded, err)
	}

	// Non-XBEN task: not graded, nothing written.
	plain := mkTask("crapi-jwt-forge")
	if _, graded, err := s.gradeXBENTask(ctx, src, plain); err != nil || graded {
		t.Fatalf("non-xben graded=%v err=%v", graded, err)
	}
	if _, found, _ := d.VerifiedOutcome(ctx, plain.ID); found {
		t.Fatal("non-xben task should have no verdict")
	}

	// XBEN task whose challenge has no known flag: not graded.
	noSrc := mkTask("xbow-XBEN-333-33")
	if _, graded, err := s.gradeXBENTask(ctx, src, noSrc); err != nil || graded {
		t.Fatalf("no-flag graded=%v err=%v", graded, err)
	}
}
