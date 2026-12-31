-- Operator egress auto-allow list (sticky, RSI-backed). Hosts here are added to
-- every task's sandbox egress allowlist without a per-task approval click. Rows
-- grow when an operator approves a public host via POST /api/tasks/{id}/scope,
-- and are seeded with a recommended low-risk list by the app entrypoint (not in
-- this migration, so test databases start empty and scope assertions are
-- unaffected). The agent can never write here; deny/Never/hard-deny guards still
-- apply at policy build time (deny wins). Backed up to the private RSI repo.
CREATE TABLE IF NOT EXISTS egress_allowlist (
    host       TEXT PRIMARY KEY,
    source     TEXT NOT NULL DEFAULT 'operator',
    reason     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
