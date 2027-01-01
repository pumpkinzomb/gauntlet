package db

import (
	"context"
	"testing"
)

// CancelTask is verdict-aware: the orchestrator posts a verified outcome before
// it cancels a solve, so a cancel of a task with a solved verdict is an early
// stop (end_reason=early_stop), while a cancel with an unsolved verdict or none
// is a plain operator cancel. The status stays 'cancelled' either way.
func TestCancelTaskEarlyStopVerdictAware(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()

	cancelRunning := func(name string) int64 {
		t.Helper()
		tk, err := d.CreateTask(name, "goal", nil, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.DeleteTask(tk.ID) })
		if _, err := d.Exec(`UPDATE tasks SET status='running' WHERE id=$1`, tk.ID); err != nil {
			t.Fatal(err)
		}
		return tk.ID
	}

	// (b) A solved verdict turns the cancel into an early stop, status unchanged.
	solvedID := cancelRunning("cancel solved")
	if err := d.UpsertVerifiedOutcome(ctx, solvedID, "solved", "flag", "traffic:1"); err != nil {
		t.Fatal(err)
	}
	got, changed, err := d.CancelTask(solvedID)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatalf("cancel of a running task reported changed=false")
	}
	if got.Status != "cancelled" {
		t.Fatalf("solved cancel status = %q, want cancelled", got.Status)
	}
	if got.EndReason != EndReasonEarlyStop {
		t.Fatalf("solved cancel end_reason = %q, want %q", got.EndReason, EndReasonEarlyStop)
	}

	// (c) An unsolved verdict keeps the plain operator_cancelled reason.
	unsolvedID := cancelRunning("cancel unsolved")
	if err := d.UpsertVerifiedOutcome(ctx, unsolvedID, "unsolved", "oracle", "note"); err != nil {
		t.Fatal(err)
	}
	gotU, _, err := d.CancelTask(unsolvedID)
	if err != nil {
		t.Fatal(err)
	}
	if gotU.Status != "cancelled" {
		t.Fatalf("unsolved cancel status = %q, want cancelled", gotU.Status)
	}
	if gotU.EndReason != EndReasonOperatorCancelled {
		t.Fatalf("unsolved cancel end_reason = %q, want %q", gotU.EndReason, EndReasonOperatorCancelled)
	}

	// (c) No verdict at all: unchanged behavior, operator_cancelled.
	noneID := cancelRunning("cancel no verdict")
	gotN, _, err := d.CancelTask(noneID)
	if err != nil {
		t.Fatal(err)
	}
	if gotN.Status != "cancelled" {
		t.Fatalf("no-verdict cancel status = %q, want cancelled", gotN.Status)
	}
	if gotN.EndReason != EndReasonOperatorCancelled {
		t.Fatalf("no-verdict cancel end_reason = %q, want %q", gotN.EndReason, EndReasonOperatorCancelled)
	}

	// (d) An early-stopped task is still a terminal (finished) state, so it stays
	// archivable exactly like any other cancelled task.
	if !IsTerminal(got.Status) {
		t.Fatalf("early-stopped task status %q is not terminal", got.Status)
	}
}
