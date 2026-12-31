-- MITRE ATT&CK technique tags for RSI lessons. Derived deterministically at
-- distillation from the lesson's vulnerability-class / technology keywords (see
-- db/attack.go MapAttackTechniques): no model call, so there is no hallucinated
-- id and no LLM cost. Empty when nothing maps. The tags are metadata for the
-- operator library and the lesson linter (db/lesson_lint.go), not injected into
-- planner/worker prompts, so an empty or missing value is fully backward
-- compatible. Values are validated to the ATT&CK id format and a known-technique
-- set by LintAttackTechniques before they are written.
ALTER TABLE rsi_lessons ADD COLUMN IF NOT EXISTS attack_techniques TEXT[] NOT NULL DEFAULT '{}';
