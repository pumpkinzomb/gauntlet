-- Freeze the resolved display taxonomy (end_reason + display_status) into the
-- cold task_archives record at archive time, so a restored or listed archive
-- keeps the meaning it had when the task went cold, independent of any later
-- restore. Both columns are nullable and additive: archive rows written before
-- this migration keep NULL, which the DTO projection reports as an unknown
-- snapshot rather than inventing a status. New archives write the values
-- resolved by db.DisplayEndReason / db.ResolveDisplayStatus from the task's
-- (status, end_reason) pair at QueueTaskArchive time.
ALTER TABLE task_archives ADD COLUMN IF NOT EXISTS original_end_reason TEXT;
ALTER TABLE task_archives ADD COLUMN IF NOT EXISTS original_display_status TEXT;
