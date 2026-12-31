package db

import (
	"database/sql"
	"errors"
)

// TaskIntentBudgetOverride reads the stored per-task override of the per-intent
// (worker-run) budget. It reuses the TaskBudgetOverride triple shape: a nil
// pointer for a dimension means "no override" (use the env/default per-intent
// cap); a non-nil value follows the ledger convention: > 0 is the cap, 0 is
// unlimited. A missing or deleted task returns a zero (no-override) value with
// ErrTaskNotFound only for the explicit not-found case.
func (d *DB) TaskIntentBudgetOverride(id int64) (TaskBudgetOverride, error) {
	var o TaskBudgetOverride
	err := d.QueryRow(
		`SELECT intent_budget_tokens_override, intent_budget_turns_override, intent_budget_cost_micros_override
		   FROM tasks WHERE id=$1 AND deleted_at IS NULL`, id,
	).Scan(&o.Tokens, &o.Turns, &o.CostMicros)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return TaskBudgetOverride{}, ErrTaskNotFound
		}
		return TaskBudgetOverride{}, err
	}
	return o, nil
}

// SetTaskIntentBudgetOverride persists the full per-task per-intent budget
// override snapshot. A nil pointer clears that dimension's override (restores the
// env/default on the next ledger build); a non-nil value stores it. Returns
// ErrTaskNotFound when the task does not exist or is deleted. Mirrors
// SetTaskBudgetOverride.
func (d *DB) SetTaskIntentBudgetOverride(id int64, o TaskBudgetOverride) error {
	res, err := d.Exec(
		`UPDATE tasks
		    SET intent_budget_tokens_override=$2,
		        intent_budget_turns_override=$3,
		        intent_budget_cost_micros_override=$4,
		        updated_at=now()
		  WHERE id=$1 AND deleted_at IS NULL`,
		id, o.Tokens, o.Turns, o.CostMicros,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrTaskNotFound
	}
	return nil
}
