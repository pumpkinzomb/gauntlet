package db

import (
	"fmt"
	"testing"
	"time"
)

const errorClassMigration = "0052_llm_usage_error_class.sql"

// A database from before the column keeps counting its old rows as turns.
func TestLLMUsageErrorClassMigration(t *testing.T) {
	d, err := openWithMigrations(scratchDSN(t, "usage_error_class"), migrationsBefore(t, errorClassMigration))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO llm_usage(task_id, worker, status) VALUES('1','worker','error')`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // idempotent
		if err := d.execEmbeddedMigration(errorClassMigration); err != nil {
			t.Fatal(err)
		}
	}
	if _, turns, err := d.TaskLLMSpend("1"); err != nil || turns != 1 {
		t.Fatalf("turns=%d err=%v, want 1", turns, err)
	}
}

// The restore query applies the rule of llmpolicy.Class.Unmetered.
func TestTaskLLMSpendSkipsUnmeteredCalls(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	taskID := fmt.Sprintf("unmetered-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE task_id=$1`, taskID) })
	for _, u := range []LLMUsage{
		{Status: "ok", InputTokens: 100},
		{Status: "error", ErrorClass: "auth"},
		{Status: "error", ErrorClass: "quota_exhausted"},
		{Status: "error", ErrorClass: "model_not_found"},
		{Status: "error", ErrorClass: "quota_exhausted", InputTokens: 10}, // spent tokens first
		{Status: "error", ErrorClass: "transient"},
		{Status: "error"},
	} {
		u.TaskID, u.Worker = taskID, "worker"
		if err := d.InsertLLMUsage(&u); err != nil {
			t.Fatal(err)
		}
	}
	for _, factor := range []float64{1, 0.5} {
		if tokens, turns, err := d.TaskLLMSpendWithCacheFactor(taskID, factor); err != nil || tokens != 110 || turns != 4 {
			t.Errorf("factor %v: %d tokens / %d turns (%v), want 110/4", factor, tokens, turns, err)
		}
	}
	if tokens, turns, _, err := d.TaskLLMSpendWithCost(taskID); err != nil || tokens != 110 || turns != 4 {
		t.Errorf("with cost: %d tokens / %d turns (%v), want 110/4", tokens, turns, err)
	}
}
