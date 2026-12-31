package agent

import "testing"

func TestSetTaskBudgetRaisesCapsAndRelievesExhaustion(t *testing.T) {
	l := NewBudgetLedger(NewBudget(1000, 10), NewBudget(0, 0))
	if l == nil {
		t.Fatal("expected a ledger")
	}
	// Spend far past the small caps (beyond the wrap-up reserve floor) so the
	// task reads as hard-exhausted.
	l.RestoreSpend(Spend{Tokens: 30000, Turns: 20})
	if !l.State().HardExhausted {
		t.Fatal("precondition: expected hard-exhausted before raising the budget")
	}
	got := l.SetTaskBudget(100_000_000, 2000, 0)
	if got.Tokens != 100_000_000 || got.Turns != 2000 {
		t.Fatalf("caps not applied: %+v", got)
	}
	if got.CostMicros != Unlimited {
		t.Fatalf("cost 0 should map to Unlimited, got %d", got.CostMicros)
	}
	if tb := l.TaskBudget(); tb != got {
		t.Fatalf("TaskBudget() = %+v, want %+v", tb, got)
	}
	if l.State().HardExhausted {
		t.Fatal("raising the budget should relieve hard-exhaustion")
	}
}

func TestSetTaskBudgetZeroMeansUnlimited(t *testing.T) {
	l := NewBudgetLedger(NewBudget(1000, 10), NewBudget(0, 0))
	got := l.SetTaskBudget(0, 0, 0)
	if got.Tokens != Unlimited || got.Turns != Unlimited || got.CostMicros != Unlimited {
		t.Fatalf("zero dimensions should map to Unlimited: %+v", got)
	}
}

func TestSetTaskBudgetNilLedgerSafe(t *testing.T) {
	var l *BudgetLedger
	if got := l.SetTaskBudget(1, 2, 3); got != NewBudget(0, 0) {
		t.Fatalf("nil ledger should return zero budget, got %+v", got)
	}
	if got := l.TaskBudget(); got != NewBudget(0, 0) {
		t.Fatalf("nil ledger TaskBudget should return zero budget, got %+v", got)
	}
}
