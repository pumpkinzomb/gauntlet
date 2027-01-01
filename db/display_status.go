package db

// Display-status taxonomy (see .work/CANCEL_TIMEOUT_CHIP_DESIGN.md). These are
// the lower-case machine keys the frontend maps to labels/tones. They are a
// projection of the raw lifecycle (status, end_reason) pair; the raw status is
// still what timers, controls and terminal checks use. The taxonomy lives in
// the db package so both the live DTO projection and the cold archive snapshot
// derive the same display key from the same (status, end_reason) pair.
const (
	DisplayCreated         = "created"
	DisplayQueued          = "queued"
	DisplayRunning         = "running"
	DisplayPaused          = "paused"
	DisplayDone            = "done"
	DisplayFailed          = "failed"
	DisplayDeadlineTimeout = "deadline_timeout"
	DisplayBudgetExhausted = "budget_exhausted"
	DisplayCancelled       = "cancelled"
	DisplayEarlyStopped    = "early_stopped"
	DisplayUnknown         = "unknown"
)

// ResolveDisplayStatus maps a resolved lifecycle status and its end_reason to a
// display-status key, following the precedence rules in the chip design spec.
//
// Nonterminal states (created/queued/running/paused) ignore any stale reason.
// A done task stays "done" even with end_reason='budget' (completed wrap-up).
// A raw 'cancelled' status displays as cancelled, except an early_stop reason
// (auto-stopped on an oracle-confirmed solve) displays as early_stopped, so a
// solve-driven auto-stop is not conflated with a manual cancel. A legacy
// operator_cancelled reason stamped on a failed/timeout row is recognized as a
// cancellation (and early_stop likewise as early_stopped there, for parity).
// Timeout rows split by reason: budget -> budget_exhausted,
// deadline (or empty/absent legacy blank) -> deadline_timeout, any other
// non-empty unrecognized reason -> unknown. The status is NEVER inferred from
// elapsed time, cost, names or free text.
func ResolveDisplayStatus(status, endReason string) string {
	switch status {
	case "created":
		return DisplayCreated
	case "queued":
		return DisplayQueued
	case "running":
		return DisplayRunning
	case "paused":
		return DisplayPaused
	case "done":
		// done+budget stays done/green: a completed wrap-up is not a timeout.
		return DisplayDone
	case "cancelled":
		if endReason == EndReasonEarlyStop {
			// Auto-stopped on an oracle-confirmed solve, not a manual cancel.
			return DisplayEarlyStopped
		}
		return DisplayCancelled
	case "failed":
		if endReason == EndReasonEarlyStop {
			return DisplayEarlyStopped
		}
		if endReason == EndReasonOperatorCancelled {
			return DisplayCancelled
		}
		return DisplayFailed
	case "timeout":
		switch endReason {
		case EndReasonEarlyStop:
			return DisplayEarlyStopped
		case EndReasonOperatorCancelled:
			return DisplayCancelled
		case EndReasonBudget:
			return DisplayBudgetExhausted
		case EndReasonDeadline, "":
			// Legacy timeout rows predate the deadline reason and carry a
			// blank end_reason; treat them as deadline timeouts.
			return DisplayDeadlineTimeout
		default:
			return DisplayUnknown
		}
	default:
		return DisplayUnknown
	}
}

// DisplayEndReason returns the end_reason to surface for a resolved status.
// Nonterminal states never carry an end reason, so any stale value is dropped.
func DisplayEndReason(status, endReason string) string {
	if !IsTerminal(status) {
		return ""
	}
	return endReason
}
