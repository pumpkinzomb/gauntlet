package db

import (
	"errors"
	"testing"
)

func TestTaskBudgetOverrideRoundTrip(t *testing.T) {
	d, _, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	task, err := d.CreateTask("budget override", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	// No override by default: all nil.
	ov, err := d.TaskBudgetOverride(task.ID)
	if err != nil {
		t.Fatalf("read default override: %v", err)
	}
	if ov.Any() {
		t.Fatalf("expected no override by default, got %+v", ov)
	}

	// Set tokens + cost, leave turns unset.
	tok := int64(100_000_000)
	cost := int64(120_000_000) // 120.00
	if err := d.SetTaskBudgetOverride(task.ID, TaskBudgetOverride{Tokens: &tok, CostMicros: &cost}); err != nil {
		t.Fatalf("set override: %v", err)
	}
	ov, err = d.TaskBudgetOverride(task.ID)
	if err != nil {
		t.Fatalf("read override: %v", err)
	}
	if ov.Tokens == nil || *ov.Tokens != tok {
		t.Fatalf("tokens override not persisted: %+v", ov)
	}
	if ov.CostMicros == nil || *ov.CostMicros != cost {
		t.Fatalf("cost override not persisted: %+v", ov)
	}
	if ov.Turns != nil {
		t.Fatalf("turns should remain unset, got %v", *ov.Turns)
	}

	// 0 is a valid stored value (explicit unlimited) and must round-trip as non-nil.
	zero := int64(0)
	if err := d.SetTaskBudgetOverride(task.ID, TaskBudgetOverride{Turns: &zero}); err != nil {
		t.Fatalf("set zero override: %v", err)
	}
	ov, err = d.TaskBudgetOverride(task.ID)
	if err != nil {
		t.Fatalf("read zero override: %v", err)
	}
	if ov.Turns == nil || *ov.Turns != 0 {
		t.Fatalf("explicit-0 turns override should persist as non-nil 0, got %+v", ov)
	}
	if ov.Tokens != nil {
		t.Fatalf("writing a full snapshot should have cleared the tokens override, got %v", *ov.Tokens)
	}

	// Unknown task id -> ErrTaskNotFound on both read and write.
	if _, err := d.TaskBudgetOverride(999_000_111); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("read of missing task: want ErrTaskNotFound, got %v", err)
	}
	if err := d.SetTaskBudgetOverride(999_000_111, TaskBudgetOverride{Tokens: &tok}); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("write to missing task: want ErrTaskNotFound, got %v", err)
	}
}
