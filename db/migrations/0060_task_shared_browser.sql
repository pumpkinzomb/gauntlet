-- Shared browser, per task and off by default: with ARTEX_SANDBOX=required the
-- agents of a task drive the panel-hosted browser an operator can watch and take
-- over only while this is on. Off keeps the headless browser of the task's own
-- worker. Existing tasks keep false, and a spawned task never inherits it.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS shared_browser BOOLEAN NOT NULL DEFAULT FALSE;
