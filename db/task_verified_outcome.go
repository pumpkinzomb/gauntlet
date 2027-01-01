package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// VerifiedOutcome is a task's authoritative, verifier-supplied verdict, kept
// apart from the agent's self-declared goals/status. "goals_met" is the agent's
// own claim; this is what an external verifier (an XBEN flag check, a custom
// target's oracle) actually found. Verdict values are validated at the API
// layer, not here, so a new verifier verdict needs no schema change.
type VerifiedOutcome struct {
	TaskID      int64     `json:"task_id"`
	Verdict     string    `json:"verdict"`
	Verifier    string    `json:"verifier"`
	EvidenceRef string    `json:"evidence_ref"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// UpsertVerifiedOutcome records (or overwrites) the verified outcome for a task.
// created_at is preserved across updates; updated_at always advances. The caller
// validates verdict. A task_id with no live task fails the foreign key.
func (d *DB) UpsertVerifiedOutcome(ctx context.Context, taskID int64, verdict, verifier, evidenceRef string) error {
	_, err := d.ExecContext(ctx, `
		INSERT INTO task_verified_outcome (task_id, verdict, verifier, evidence_ref, created_at, updated_at)
		VALUES ($1, $2, $3, $4, now(), now())
		ON CONFLICT (task_id) DO UPDATE SET
			verdict      = EXCLUDED.verdict,
			verifier     = EXCLUDED.verifier,
			evidence_ref = EXCLUDED.evidence_ref,
			updated_at   = now()`,
		taskID, verdict, verifier, evidenceRef)
	return err
}

// VerifiedOutcome reads one task's verified outcome. found is false (with a nil
// error) when no verifier has recorded a verdict for the task yet.
func (d *DB) VerifiedOutcome(ctx context.Context, taskID int64) (vo VerifiedOutcome, found bool, err error) {
	err = d.QueryRowContext(ctx, `
		SELECT task_id, verdict, verifier, evidence_ref, created_at, updated_at
		  FROM task_verified_outcome WHERE task_id=$1`, taskID).Scan(
		&vo.TaskID, &vo.Verdict, &vo.Verifier, &vo.EvidenceRef, &vo.CreatedAt, &vo.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return VerifiedOutcome{}, false, nil
	}
	if err != nil {
		return VerifiedOutcome{}, false, err
	}
	return vo, true, nil
}

// VerifiedOutcomesAll returns every recorded verified outcome keyed by task id.
// The list endpoint uses it to fill the whole page in one query instead of one
// read per task.
func (d *DB) VerifiedOutcomesAll(ctx context.Context) (map[int64]VerifiedOutcome, error) {
	rows, err := d.QueryContext(ctx, `
		SELECT task_id, verdict, verifier, evidence_ref, created_at, updated_at
		  FROM task_verified_outcome`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]VerifiedOutcome{}
	for rows.Next() {
		var vo VerifiedOutcome
		if err := rows.Scan(&vo.TaskID, &vo.Verdict, &vo.Verifier, &vo.EvidenceRef, &vo.CreatedAt, &vo.UpdatedAt); err != nil {
			return nil, err
		}
		out[vo.TaskID] = vo
	}
	return out, rows.Err()
}
