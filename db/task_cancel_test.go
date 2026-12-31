package db

import (
	"testing"
	"time"
)

// CancelTask marks a non-settled task cancelled with the operator_cancelled
// reason, is idempotent (re-cancel preserves the first completed_at), and
// refuses to clobber a task that already reached a natural terminal state.
func TestCancelTask(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })

	// A running task cancels cleanly.
	tk, err := d.CreateTask("cancel running", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := tk.ID
	t.Cleanup(func() { _ = d.DeleteTask(id) })
	if _, err := d.Exec(`UPDATE tasks SET status='running' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}

	got, changed, err := d.CancelTask(id)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatalf("cancel of a running task reported changed=false")
	}
	if got.Status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", got.Status)
	}
	if got.EndReason != EndReasonOperatorCancelled {
		t.Fatalf("end_reason = %q, want %q", got.EndReason, EndReasonOperatorCancelled)
	}
	var firstCompleted time.Time
	if err := d.QueryRow(`SELECT completed_at FROM tasks WHERE id=$1`, id).Scan(&firstCompleted); err != nil {
		t.Fatal(err)
	}
	if firstCompleted.IsZero() {
		t.Fatalf("completed_at not stamped on cancel")
	}

	// Re-cancel is idempotent: completed_at is preserved (COALESCE), state stays.
	time.Sleep(5 * time.Millisecond)
	again, _, err := d.CancelTask(id)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != "cancelled" || again.EndReason != EndReasonOperatorCancelled {
		t.Fatalf("re-cancel changed state: status=%q reason=%q", again.Status, again.EndReason)
	}
	var secondCompleted time.Time
	if err := d.QueryRow(`SELECT completed_at FROM tasks WHERE id=$1`, id).Scan(&secondCompleted); err != nil {
		t.Fatal(err)
	}
	if !secondCompleted.Equal(firstCompleted) {
		t.Fatalf("re-cancel moved completed_at: %v -> %v", firstCompleted, secondCompleted)
	}

	// A task that already reached a natural terminal state is left untouched.
	done, err := d.CreateTask("cancel done", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	doneID := done.ID
	t.Cleanup(func() { _ = d.DeleteTask(doneID) })
	if _, err := d.Exec(`UPDATE tasks SET status='done' WHERE id=$1`, doneID); err != nil {
		t.Fatal(err)
	}
	after, changed, err := d.CancelTask(doneID)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatalf("cancel of a done task reported changed=true")
	}
	if after.Status != "done" {
		t.Fatalf("done task was clobbered to %q", after.Status)
	}
	if after.EndReason == EndReasonOperatorCancelled {
		t.Fatalf("done task picked up operator_cancelled reason")
	}
}
