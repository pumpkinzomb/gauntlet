package server

import (
	"context"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// verifiedSolvePositiveCount counts live (non-withdrawn) positive lessons backed
// by a synthesized verified-solve evidence row for the given task.
func verifiedSolvePositiveCount(t *testing.T, m *Manager, taskID int64) int {
	t.Helper()
	var n int
	if err := m.pg.QueryRow(`
		SELECT count(*) FROM rsi_lesson_evidence e
		JOIN rsi_lessons l ON l.id = e.lesson_id AND l.kind = 'positive'
		WHERE e.source_kind = 'verified_solve' AND e.source_id = $1 AND e.withdrawn_at IS NULL`,
		taskID).Scan(&n); err != nil {
		t.Fatalf("count verified_solve positive: %v", err)
	}
	return n
}

// findingPositiveCount counts live positive lessons backed by a given finding.
func findingPositiveCount(t *testing.T, m *Manager, findingID int64) int {
	t.Helper()
	var n int
	if err := m.pg.QueryRow(`
		SELECT count(*) FROM rsi_lesson_evidence e
		JOIN rsi_lessons l ON l.id = e.lesson_id AND l.kind = 'positive'
		WHERE e.source_kind = 'finding' AND e.source_id = $1 AND e.withdrawn_at IS NULL`,
		findingID).Scan(&n); err != nil {
		t.Fatalf("count finding positive: %v", err)
	}
	return n
}

// TestVerifiedSolveSynthesizesPositiveLesson covers spec case (a): an oracle
// "solved" verdict on a task with zero findings and no debrief delta still mints
// exactly one positive methodology lesson, keyed by verified_solve evidence. No
// abstractor is wired in a bare Manager, so the synthesized lesson is held to the
// stricter bar and persists NonInjectable ('retired') — audited, never injected.
func TestVerifiedSolveSynthesizesPositiveLesson(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	if _, err := m.pg.Exec(`DELETE FROM rsi_lessons`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.pg.Exec(`DELETE FROM rsi_lessons`) }()

	task, err := m.CreateTask("verified solve", "probe the authentication boundary for a bypass", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() {
		_, _ = m.pg.DeleteFindingsByTask(taskID)
		_ = m.pg.DeleteTask(taskID)
	}()

	// No findings recorded, but the oracle confirms the solve.
	if err := m.pg.UpsertVerifiedOutcome(context.Background(), taskID, "solved", "oracle", ""); err != nil {
		t.Fatal(err)
	}
	m.extractLessons(taskID)

	if got := verifiedSolvePositiveCount(t, m, taskID); got != 1 {
		t.Fatalf("verified-solve positive lessons = %d, want 1", got)
	}
	// With no abstractor, the synth lesson must be retired (non-injectable).
	var status string
	if err := m.pg.QueryRow(`
		SELECT l.status FROM rsi_lesson_evidence e
		JOIN rsi_lessons l ON l.id = e.lesson_id
		WHERE e.source_kind = 'verified_solve' AND e.source_id = $1 AND e.withdrawn_at IS NULL`,
		taskID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "retired" {
		t.Fatalf("synth lesson status = %q, want retired (no abstractor → non-injectable)", status)
	}
}

// TestVerifiedSolveSynthesisIsIdempotent covers spec case (c): re-running
// extraction on a solved task does not inflate the verified-solve evidence or
// mint a second positive lesson — the fixed (verified_solve, taskID) key dedups.
func TestVerifiedSolveSynthesisIsIdempotent(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	if _, err := m.pg.Exec(`DELETE FROM rsi_lessons`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.pg.Exec(`DELETE FROM rsi_lessons`) }()

	task, err := m.CreateTask("verified solve idem", "escalate a low-privilege session to admin", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() {
		_, _ = m.pg.DeleteFindingsByTask(taskID)
		_ = m.pg.DeleteTask(taskID)
	}()

	if err := m.pg.UpsertVerifiedOutcome(context.Background(), taskID, "solved", "oracle", ""); err != nil {
		t.Fatal(err)
	}
	m.extractLessons(taskID)
	m.extractLessons(taskID)
	m.extractLessons(taskID)

	if got := verifiedSolvePositiveCount(t, m, taskID); got != 1 {
		t.Fatalf("after 3 runs verified-solve positive lessons = %d, want 1 (idempotent)", got)
	}
	var evidence int
	if err := m.pg.QueryRow(`
		SELECT count(*) FROM rsi_lesson_evidence
		WHERE source_kind = 'verified_solve' AND source_id = $1 AND withdrawn_at IS NULL`,
		taskID).Scan(&evidence); err != nil {
		t.Fatal(err)
	}
	if evidence != 1 {
		t.Fatalf("verified-solve evidence rows = %d, want 1 (no support inflation)", evidence)
	}
}

// TestUnsolvedWithholdsSelfClaimedPositive covers spec case (b): a self-claimed
// "confirmed" finding mints a positive lesson while the oracle is silent, but an
// "unsolved" verdict both blocks new positive finding lessons and withdraws the
// positive evidence already written — a technique that demonstrably did not work
// must not keep teaching. No verified-solve lesson is synthesized either.
func TestUnsolvedWithholdsSelfClaimedPositive(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	if _, err := m.pg.Exec(`DELETE FROM rsi_lessons`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.pg.Exec(`DELETE FROM rsi_lessons`) }()

	task, err := m.CreateTask("unsolved withhold", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() {
		_, _ = m.pg.DeleteFindingsByTask(taskID)
		_ = m.pg.DeleteTask(taskID)
	}()

	var findingID int64
	if err := m.pg.QueryRow(`
		INSERT INTO findings(task_id,vulnclass,name,summary,severity,status)
		VALUES ($1,'xss','Reflected XSS','reflected in search','high','confirmed')
		RETURNING id`, taskID).Scan(&findingID); err != nil {
		t.Fatal(err)
	}

	// No verdict yet: the self-claimed confirmation mints a positive lesson.
	m.extractLessons(taskID)
	if got := findingPositiveCount(t, m, findingID); got != 1 {
		t.Fatalf("pre-verdict positive finding lessons = %d, want 1", got)
	}

	// Oracle says unsolved: positive finding evidence must be withdrawn, and no
	// verified-solve lesson synthesized.
	if err := m.pg.UpsertVerifiedOutcome(context.Background(), taskID, "unsolved", "oracle", ""); err != nil {
		t.Fatal(err)
	}
	m.extractLessons(taskID)
	if got := findingPositiveCount(t, m, findingID); got != 0 {
		t.Fatalf("post-unsolved positive finding lessons = %d, want 0 (withdrawn)", got)
	}
	if got := verifiedSolvePositiveCount(t, m, taskID); got != 0 {
		t.Fatalf("unsolved task synthesized %d verified-solve lessons, want 0", got)
	}
}

// TestUnknownVerdictLeavesFindingPathUnchanged covers spec case (d): a verdict of
// "unknown" (and, by the same code path, no verdict at all) must leave the
// finding-based positive path exactly as before — a confirmed finding still mints
// a positive lesson, and nothing is withheld or withdrawn.
func TestUnknownVerdictLeavesFindingPathUnchanged(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	if _, err := m.pg.Exec(`DELETE FROM rsi_lessons`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.pg.Exec(`DELETE FROM rsi_lessons`) }()

	task, err := m.CreateTask("unknown verdict", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() {
		_, _ = m.pg.DeleteFindingsByTask(taskID)
		_ = m.pg.DeleteTask(taskID)
	}()

	var findingID int64
	if err := m.pg.QueryRow(`
		INSERT INTO findings(task_id,vulnclass,name,summary,severity,status)
		VALUES ($1,'idor','Invoice IDOR','invoice read','medium','confirmed')
		RETURNING id`, taskID).Scan(&findingID); err != nil {
		t.Fatal(err)
	}

	if err := m.pg.UpsertVerifiedOutcome(context.Background(), taskID, "unknown", "oracle", ""); err != nil {
		t.Fatal(err)
	}
	m.extractLessons(taskID)

	if got := findingPositiveCount(t, m, findingID); got != 1 {
		t.Fatalf("unknown-verdict positive finding lessons = %d, want 1 (unchanged)", got)
	}
	// "unknown" must not synthesize a verified-solve lesson — that is solved-only.
	if got := verifiedSolvePositiveCount(t, m, taskID); got != 0 {
		t.Fatalf("unknown verdict synthesized %d verified-solve lessons, want 0", got)
	}
}
