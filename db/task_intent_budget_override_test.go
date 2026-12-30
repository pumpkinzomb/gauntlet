package db

import (
	"errors"
	"testing"
)

func TestTaskIntentBudgetOverrideRoundTrip(t *testing.T) {
	d, _, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	task, err := d.CreateTask("intent budget override", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	// No override by default: all nil.
	ov, err := d.TaskIntentBudgetOverride(task.ID)
	if err != nil {
		t.Fatalf("read default override: %v", err)
	}
	if ov.Any() {
		t.Fatalf("expected no override by default, got %+v", ov)
	}

	// Set tokens + turns, leave cost unset.
	tok := int64(4_000_000)
	turns := int64(150)
	if err := d.SetTaskIntentBudgetOverride(task.ID, TaskBudgetOverride{Tokens: &tok, Turns: &turns}); err != nil {
		t.Fatalf("set override: %v", err)
	}
	ov, err = d.TaskIntentBudgetOverride(task.ID)
	if err != nil {
		t.Fatalf("read override: %v", err)
	}
	if ov.Tokens == nil || *ov.Tokens != tok {
		t.Fatalf("tokens override not persisted: %+v", ov)
	}
	if ov.Turns == nil || *ov.Turns != turns {
		t.Fatalf("turns override not persisted: %+v", ov)
	}
	if ov.CostMicros != nil {
		t.Fatalf("cost should remain unset, got %v", *ov.CostMicros)
	}

	// 0 is a valid stored value (explicit unlimited) and must round-trip as non-nil.
	zero := int64(0)
	if err := d.SetTaskIntentBudgetOverride(task.ID, TaskBudgetOverride{CostMicros: &zero}); err != nil {
		t.Fatalf("set zero override: %v", err)
	}
	ov, err = d.TaskIntentBudgetOverride(task.ID)
	if err != nil {
		t.Fatalf("read zero override: %v", err)
	}
	if ov.CostMicros == nil || *ov.CostMicros != 0 {
		t.Fatalf("explicit-0 cost override should persist as non-nil 0, got %+v", ov)
	}
	if ov.Tokens != nil {
		t.Fatalf("writing a full snapshot should have cleared the tokens override, got %v", *ov.Tokens)
	}

	// Unknown task id -> ErrTaskNotFound on both read and write.
	if _, err := d.TaskIntentBudgetOverride(999_000_111); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("read of missing task: want ErrTaskNotFound, got %v", err)
	}
	if err := d.SetTaskIntentBudgetOverride(999_000_111, TaskBudgetOverride{Tokens: &tok}); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("write to missing task: want ErrTaskNotFound, got %v", err)
	}
}
