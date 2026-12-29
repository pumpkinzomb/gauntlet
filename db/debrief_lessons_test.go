package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func debriefLessonCount(t *testing.T, d *DB, pattern string) int {
	t.Helper()
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM rsi_lessons WHERE action LIKE $1`, pattern).Scan(&n); err != nil {
		t.Fatalf("count lessons: %v", err)
	}
	return n
}

func debriefEvidenceCount(t *testing.T, d *DB, pattern string) int {
	t.Helper()
	var n int
	if err := d.QueryRow(`
		SELECT count(*) FROM rsi_lesson_evidence e
		JOIN rsi_lessons l ON e.lesson_id = l.id
		WHERE l.action LIKE $1 AND e.source_kind = 'debrief' AND e.withdrawn_at IS NULL`, pattern).Scan(&n); err != nil {
		t.Fatalf("count debrief evidence: %v", err)
	}
	return n
}

// TestUpsertDebriefLessonsWritesAndIsIdempotent checks that distilled debrief
// lessons land as rsi_lessons with debrief-sourced evidence, and that extracting
// the same debrief again neither duplicates the lesson nor inflates its support
// (the uq_rsi_lesson_evidence_live guard).
func TestUpsertDebriefLessonsWritesAndIsIdempotent(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })

	stamp := time.Now().UnixNano()
	task, err := d.CreateTaskWithOptions("debrief lesson", "goal", TaskCreateOptions{
		Name: fmt.Sprintf("debrief-lesson-%d", stamp),
	})
	if err != nil {
		t.Fatal(err)
	}
	pat := fmt.Sprintf("%%debrief-test-%d%%", stamp)
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM rsi_lessons WHERE action LIKE $1`, pat) })
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })

	lessons := []DebriefLesson{
		{Kind: "negative", Cue: "falsified hypothesis",
			Action: fmt.Sprintf("debrief-test-%d neg: SSRF via param x was falsified", stamp), SourceID: 9001, Detail: "evidence: 400 on all"},
		{Kind: "positive", Cue: "delta: status",
			Action: fmt.Sprintf("debrief-test-%d pos: status flips to 302", stamp), SourceID: 9001, Detail: "evidence: 302"},
	}
	ctx := context.Background()
	n, err := d.UpsertDebriefLessonsForTask(ctx, task.ID, lessons)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("first upsert touched %d lessons, want 2", n)
	}
	if got := debriefLessonCount(t, d, pat); got != 2 {
		t.Fatalf("lessons written = %d, want 2", got)
	}
	if got := debriefEvidenceCount(t, d, pat); got != 2 {
		t.Fatalf("debrief evidence rows = %d, want 2", got)
	}

	// Re-run the same extraction: idempotent, no inflation.
	if _, err := d.UpsertDebriefLessonsForTask(ctx, task.ID, lessons); err != nil {
		t.Fatal(err)
	}
	if got := debriefLessonCount(t, d, pat); got != 2 {
		t.Fatalf("after re-run lessons = %d, want 2 (idempotent)", got)
	}
	if got := debriefEvidenceCount(t, d, pat); got != 2 {
		t.Fatalf("after re-run evidence rows = %d, want 2 (idempotent)", got)
	}
}

func debriefLessonStatus(t *testing.T, d *DB, pattern string) string {
	t.Helper()
	var s string
	if err := d.QueryRow(`SELECT status FROM rsi_lessons WHERE action LIKE $1`, pattern).Scan(&s); err != nil {
		t.Fatalf("read status: %v", err)
	}
	return s
}

// TestUpsertDebriefLessonsNonInjectable checks that a lesson flagged
// NonInjectable (the abstractor ran but could not generalize it) is persisted
// with status 'retired' so it never gets injected into student prompts, while a
// sibling without the flag lands as an injectable 'candidate'. Both rows are
// still written — the design is lossless, just non-injecting.
func TestUpsertDebriefLessonsNonInjectable(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })

	stamp := time.Now().UnixNano()
	task, err := d.CreateTaskWithOptions("debrief noninject", "goal", TaskCreateOptions{
		Name: fmt.Sprintf("debrief-noinject-%d", stamp),
	})
	if err != nil {
		t.Fatal(err)
	}
	pat := fmt.Sprintf("%%debrief-noinject-%d%%", stamp)
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM rsi_lessons WHERE action LIKE $1`, pat) })
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })

	injectablePat := fmt.Sprintf("%%debrief-noinject-%d inj%%", stamp)
	retiredPat := fmt.Sprintf("%%debrief-noinject-%d raw%%", stamp)

	lessons := []DebriefLesson{
		{Kind: "positive", Cue: "generalized cue",
			Action: fmt.Sprintf("debrief-noinject-%d inj: transferable method", stamp), SourceID: 7001, Detail: "evidence: ok"},
		{Kind: "negative", Cue: "target-specific cue",
			Action: fmt.Sprintf("debrief-noinject-%d raw: overfit to one host", stamp), SourceID: 7001, Detail: "evidence: ok",
			NonInjectable: true},
	}
	if _, err := d.UpsertDebriefLessonsForTask(context.Background(), task.ID, lessons); err != nil {
		t.Fatal(err)
	}
	if got := debriefLessonStatus(t, d, injectablePat); got != "candidate" {
		t.Fatalf("generalized lesson status = %q, want candidate", got)
	}
	if got := debriefLessonStatus(t, d, retiredPat); got != "retired" {
		t.Fatalf("non-injectable lesson status = %q, want retired", got)
	}
}

// TestUpsertDebriefLessonsEvidenceGate checks the gate drops any lesson missing a
// cue, an action, or a source, and any lesson with a kind the schema forbids.
func TestUpsertDebriefLessonsEvidenceGate(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })

	stamp := time.Now().UnixNano()
	task, err := d.CreateTaskWithOptions("debrief gate", "goal", TaskCreateOptions{
		Name: fmt.Sprintf("debrief-gate-%d", stamp),
	})
	if err != nil {
		t.Fatal(err)
	}
	pat := fmt.Sprintf("%%debrief-gate-%d%%", stamp)
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM rsi_lessons WHERE action LIKE $1`, pat) })
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })

	bad := []DebriefLesson{
		{Kind: "negative", Cue: "c", Action: "", SourceID: 1},                                       // empty action
		{Kind: "negative", Cue: "", Action: fmt.Sprintf("debrief-gate-%d x", stamp), SourceID: 1},   // empty cue
		{Kind: "negative", Cue: "c", Action: fmt.Sprintf("debrief-gate-%d y", stamp), SourceID: 0},  // no source
		{Kind: "bogus", Cue: "c", Action: fmt.Sprintf("debrief-gate-%d z", stamp), SourceID: 1},     // kind not allowed
	}
	n, err := d.UpsertDebriefLessonsForTask(context.Background(), task.ID, bad)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("gate let %d lessons through, want 0", n)
	}
	if got := debriefLessonCount(t, d, pat); got != 0 {
		t.Fatalf("gate wrote %d lessons, want 0", got)
	}
}

// TestUpsertDebriefLessonsMultiCompanyGate checks a task spanning several
// companies writes no debrief lesson, mirroring finding extraction's retract-only
// rule (a new row cannot name one company).
func TestUpsertDebriefLessonsMultiCompanyGate(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })

	stamp := time.Now().UnixNano()
	cs := d.Companies()
	cA, _, err := cs.UpsertCompany(fmt.Sprintf("DbgCoA %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupCompany(d, cA) })
	cB, _, err := cs.UpsertCompany(fmt.Sprintf("DbgCoB %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupCompany(d, cB) })

	task, err := d.CreateTaskWithOptions("multi co", "goal", TaskCreateOptions{
		Name: fmt.Sprintf("debrief-multico-%d", stamp), CompanyIDs: []int64{cA, cB},
	})
	if err != nil {
		t.Fatal(err)
	}
	pat := fmt.Sprintf("%%debrief-multico-%d%%", stamp)
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM rsi_lessons WHERE action LIKE $1`, pat) })
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })

	lessons := []DebriefLesson{
		{Kind: "negative", Cue: "c", Action: fmt.Sprintf("debrief-multico-%d neg", stamp), SourceID: 1},
	}
	n, err := d.UpsertDebriefLessonsForTask(context.Background(), task.ID, lessons)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("multi-company task touched %d lessons, want 0 (retract-only)", n)
	}
	if got := debriefLessonCount(t, d, pat); got != 0 {
		t.Fatalf("multi-company task wrote %d lessons, want 0", got)
	}
}
