-- Strike counter for bounded self-pruning of RSI lessons. Incremented by one
-- each time a lesson's live evidence collapses to zero through a reversed
-- disposition (a genuine falsification, recorded via rsi_lesson_evidence
-- withdrawal) and the lesson is retired by retireLessonsIfEmptyQ. Once the count
-- reaches lessonStrikeThreshold (db/lessons.go), upsertLessonQ stops resurrecting
-- the lesson on fresh evidence, so a repeatedly-falsified lesson stays benched
-- instead of flip-flopping back into the injection pool. Default 0 keeps every
-- existing lesson resurrectable exactly as before (backward compatible).
ALTER TABLE rsi_lessons ADD COLUMN IF NOT EXISTS strike_count INTEGER NOT NULL DEFAULT 0;
