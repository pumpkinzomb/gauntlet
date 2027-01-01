-- Authoritative, verifier-supplied outcome for a task, kept apart from the
-- agent's self-declared goals/status. A task's "goals_met" is the agent's own
-- claim and cannot be trusted as proof that the task was actually solved; the
-- real verdict comes from an external verifier (an XBEN flag check, a custom
-- target's external oracle). This table holds that verdict so the UI can show
-- an independent "solved/unsolved/unknown" instead of mis-reading a self-claim
-- as "done". It is additive: it never touches the existing status/goals meaning.
--
-- One row per task (task_id PK). verdict is validated at the API layer, kept as
-- free text here so a new verifier verdict does not need a migration. A hard
-- task delete cascades; a soft delete (tasks.deleted_at) leaves the row, which
-- the read paths ignore the same way they ignore the deleted task.
CREATE TABLE IF NOT EXISTS task_verified_outcome (
    task_id      BIGINT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    verdict      TEXT NOT NULL,
    verifier     TEXT NOT NULL DEFAULT '',
    evidence_ref TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
