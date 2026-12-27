package db

import (
	"database/sql"
	"errors"
)

// TaskBudgetOverride is a per-task live override of the task-level run budget.
// A nil pointer for a dimension means "no override" (use the env/default); a
// non-nil value follows the ledger convention: > 0 is the cap, 0 is unlimited.
type TaskBudgetOverride struct {
	Tokens     *int64
	Turns      *int64
	CostMicros *int64
}

// Any reports whether at least one dimension is overridden.
func (o TaskBudgetOverride) Any() bool {
	return o.Tokens != nil || o.Turns != nil || o.CostMicros != nil
}

// TaskBudgetOverride reads the stored per-task budget override. A missing or
// deleted task returns a zero (no-override) value with ErrTaskNotFound only for
// the explicit not-found case; absent values read as nil.
func (d *DB) TaskBudgetOverride(id int64) (TaskBudgetOverride, error) {
	var o TaskBudgetOverride
	err := d.QueryRow(
		`SELECT budget_tokens_override, budget_turns_override, budget_cost_micros_override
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

// SetTaskBudgetOverride persists the full per-task budget override snapshot. A
// nil pointer clears that dimension's override (restores env/default on the next
// ledger build); a non-nil value stores it. Returns ErrTaskNotFound when the
// task does not exist or is deleted.
func (d *DB) SetTaskBudgetOverride(id int64, o TaskBudgetOverride) error {
	res, err := d.Exec(
		`UPDATE tasks
		    SET budget_tokens_override=$2,
		        budget_turns_override=$3,
		        budget_cost_micros_override=$4,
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
