-- Why a failed LLM call failed (llmpolicy.Class). NULL for a completed call and
-- for rows from before the column existed; those still count as turns.
ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS error_class TEXT;
