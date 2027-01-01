package db

import "testing"

// ResolveDisplayStatus is a pure projection of the (status, end_reason) pair
// onto the chip-design display taxonomy. These cases lock in the precedence
// rules from .work/CANCEL_TIMEOUT_CHIP_DESIGN.md so a status is never inferred
// from anything but the explicit pair.
func TestResolveDisplayStatus(t *testing.T) {
	cases := []struct {
		name      string
		status    string
		endReason string
		want      string
	}{
		// Nonterminal states ignore any stale reason entirely.
		{"created", "created", "", DisplayCreated},
		{"queued", "queued", "", DisplayQueued},
		{"running", "running", "", DisplayRunning},
		{"running ignores stale reason", "running", EndReasonBudget, DisplayRunning},
		{"paused", "paused", "", DisplayPaused},
		{"paused ignores pending reason", "paused", EndReasonOperatorCancelled, DisplayPaused},

		// done stays done/green even when it wrapped up on budget.
		{"done", "done", "", DisplayDone},
		{"done+budget stays done", "done", EndReasonBudget, DisplayDone},

		// Raw cancelled always cancelled, except an early_stop reason, which is a
		// solve-driven auto-stop and must not read as a manual cancel.
		{"cancelled", "cancelled", EndReasonOperatorCancelled, DisplayCancelled},
		{"cancelled blank reason", "cancelled", "", DisplayCancelled},
		{"cancelled+early_stop is early_stopped", "cancelled", EndReasonEarlyStop, DisplayEarlyStopped},

		// failed stays red unless it carries a legacy operator_cancelled stamp
		// (or an early_stop stamp, recognized as early_stopped for parity).
		{"failed", "failed", "", DisplayFailed},
		{"failed+budget stays failed", "failed", EndReasonBudget, DisplayFailed},
		{"failed+operator_cancelled is cancelled", "failed", EndReasonOperatorCancelled, DisplayCancelled},
		{"failed+early_stop is early_stopped", "failed", EndReasonEarlyStop, DisplayEarlyStopped},

		// timeout rows split by reason.
		{"timeout+budget", "timeout", EndReasonBudget, DisplayBudgetExhausted},
		{"timeout+deadline", "timeout", EndReasonDeadline, DisplayDeadlineTimeout},
		{"legacy blank timeout", "timeout", "", DisplayDeadlineTimeout},
		{"timeout+operator_cancelled", "timeout", EndReasonOperatorCancelled, DisplayCancelled},
		{"timeout+early_stop is early_stopped", "timeout", EndReasonEarlyStop, DisplayEarlyStopped},
		{"timeout+unknown reason", "timeout", "weird", DisplayUnknown},

		// Unrecognized status never leaks a raw key.
		{"unknown status", "zombie", "", DisplayUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ResolveDisplayStatus(c.status, c.endReason); got != c.want {
				t.Fatalf("ResolveDisplayStatus(%q, %q) = %q, want %q", c.status, c.endReason, got, c.want)
			}
		})
	}
}

// DisplayEndReason drops stale reasons on any nonterminal status and passes the
// reason through unchanged on terminal ones.
func TestDisplayEndReason(t *testing.T) {
	cases := []struct {
		status    string
		endReason string
		want      string
	}{
		{"running", EndReasonBudget, ""},
		{"paused", EndReasonOperatorCancelled, ""},
		{"created", "", ""},
		{"queued", "anything", ""},
		{"done", EndReasonBudget, EndReasonBudget},
		{"failed", EndReasonOperatorCancelled, EndReasonOperatorCancelled},
		{"timeout", EndReasonDeadline, EndReasonDeadline},
		{"cancelled", EndReasonOperatorCancelled, EndReasonOperatorCancelled},
		{"timeout", "", ""},
	}
	for _, c := range cases {
		if got := DisplayEndReason(c.status, c.endReason); got != c.want {
			t.Errorf("DisplayEndReason(%q, %q) = %q, want %q", c.status, c.endReason, got, c.want)
		}
	}
}
