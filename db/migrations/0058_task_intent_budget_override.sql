-- Per-task live override of the per-INTENT (worker-run) budget, the companion to
-- migration 0054's task-level override. A NULL column means "no override for this
-- dimension" (fall back to the ARTEX_INTENT_BUDGET_* env or built-in default); a
-- stored value follows the ledger convention used by agent.NewBudgetWithCost: a
-- value > 0 is the cap, 0 means explicitly unlimited. Additive and nullable so a
-- fresh/empty database and the test fixtures keep the env/default behavior.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS intent_budget_tokens_override BIGINT;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS intent_budget_turns_override BIGINT;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS intent_budget_cost_micros_override BIGINT;
