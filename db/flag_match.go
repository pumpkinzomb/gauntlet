package db

import "context"

// TaskOutputContainsSecret reports whether the given secret value appears — as an
// exact, CASE-SENSITIVE substring — anywhere in a task's stored agent output:
//
//   - the activity log (summary + detail), scoped by exploration_id so
//     planner/mainagent rows (node_id NULL) are included;
//   - the exploration-node payloads (payload cast to text);
//   - the task's findings (name / summary / evidence / report).
//
// It backs the XBEN flag oracle: the planted flag value is matched in memory
// against the transcript the agent actually produced, giving ground truth
// (captured vs not) that is independent of the agent's own goals_met self-claim.
//
// SECURITY: the secret is passed ONLY as a bound query parameter ($3); it is
// never interpolated into SQL, logged, or returned. strpos (not LIKE/ILIKE) is
// used so the needle is matched literally — no wildcard/escape handling and no
// case folding. The caller MUST NOT log the needle, nor surface this boolean in
// a way that would reveal the value.
func (d *DB) TaskOutputContainsSecret(ctx context.Context, taskID, explorationID int64, secret string) (bool, error) {
	if secret == "" {
		return false, nil
	}
	var hit bool
	err := d.QueryRowContext(ctx, `
		SELECT
		       EXISTS (SELECT 1 FROM activity
		                WHERE exploration_id = $1
		                  AND (strpos(COALESCE(summary, ''), $3) > 0
		                    OR strpos(COALESCE(detail,  ''), $3) > 0))
		    OR EXISTS (SELECT 1 FROM exploration_nodes
		                WHERE exploration_id = $1
		                  AND strpos(payload::text, $3) > 0)
		    OR EXISTS (SELECT 1 FROM findings
		                WHERE task_id = $2
		                  AND (strpos(name,     $3) > 0
		                    OR strpos(summary,  $3) > 0
		                    OR strpos(evidence, $3) > 0
		                    OR strpos(report,   $3) > 0))`,
		explorationID, taskID, secret).Scan(&hit)
	if err != nil {
		return false, err
	}
	return hit, nil
}
