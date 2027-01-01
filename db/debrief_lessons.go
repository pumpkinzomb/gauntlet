package db

import (
	"context"
	"database/sql"
)

// DebriefLesson is one distilled, already-redacted lesson derived from a worker
// debrief by the agent layer. The agent layer owns debrief parsing, traffic
// verification, and secret redaction (it holds the Debrief types); this db layer
// only applies task scope, the evidence gate, and an idempotent upsert into the
// shared rsi_lessons store. Debrief support is recorded with source_kind
// "debrief" so it is distinguishable from finding- and retest-sourced support in
// rsi_lesson_evidence, and so repeated extraction of the same activity stays
// idempotent through uq_rsi_lesson_evidence_live.
type DebriefLesson struct {
	Kind     string // positive | negative | caution (schema-constrained)
	Cue      string
	Action   string
	SourceID int64 // the activity id the debrief was attached to
	Detail   string
	// SourceKind overrides the evidence source_kind recorded for this lesson.
	// Empty means "debrief", the default for worker-debrief-derived lessons. A
	// synthesized verified-solve lesson passes "verified_solve" so its evidence is
	// keyed apart from debrief support and stays idempotent on re-runs through
	// uq_rsi_lesson_evidence_live (see agent.DistillDebriefLessonsForTask).
	SourceKind string
	// NonInjectable marks a lesson the abstractor ran on but could not generalize:
	// it stayed raw/target-specific, so it is non-transferable and must not be
	// injected into student prompts. It is still written (lossless/auditable) but
	// with status 'retired', which the injection selection excludes. The agent
	// layer sets this only for a per-lesson decline, never for a whole-batch
	// abstractor failure (see DistillDebriefLessonsForTask).
	NonInjectable bool
}

// UpsertDebriefLessonsForTaskTx records distilled debrief lessons for one task
// inside the caller's transaction, so lesson writes commit or roll back with the
// status change that triggered extraction. It mirrors extractLessonsForTaskQ's
// scope and evidence-gate rules: a task that resolves to several companies only
// ever retracts elsewhere (a new row cannot name one company), so debrief
// lessons are written only when the task resolves to zero or one company. A
// lesson without a cue, an action, a valid kind, or a source id is dropped by
// the evidence gate rather than written empty. Returns the number of distinct
// lessons touched.
func UpsertDebriefLessonsForTaskTx(ctx context.Context, tx *sql.Tx, taskID int64, lessons []DebriefLesson) (int, error) {
	if len(lessons) == 0 {
		return 0, nil
	}
	categoryID, companyIDs, err := taskLessonScopeQ(ctx, tx, taskID)
	if err != nil {
		return 0, err
	}
	// Several companies: retract-only semantics apply, as in finding extraction;
	// a debrief lesson cannot name one company, so write nothing.
	if len(companyIDs) > 1 {
		return 0, nil
	}
	companyID := lessonExtractCompanyID(companyIDs)

	touched := map[int64]bool{}
	for _, l := range lessons {
		switch l.Kind {
		case "positive", "negative", "caution":
		default:
			continue // only the three schema-allowed kinds are writable
		}
		cue := lessonText(l.Cue, lessonCueMax)
		action := lessonText(l.Action, lessonActionMax)
		if cue == "" || action == "" || l.SourceID == 0 {
			continue // evidence gate: no write without cue + action + source
		}
		// A non-generalizable lesson is inserted as 'retired' (excluded from
		// injection) and must not be resurrected to 'candidate' on conflict — it is
		// non-transferable by nature, not merely stale. A normal debrief lesson
		// keeps the default 'candidate' and the usual resurrect-on-new-evidence
		// behavior, matching finding extraction.
		initialStatus, resurrectRetired := "candidate", true
		if l.NonInjectable {
			initialStatus, resurrectRetired = "retired", false
		}
		id, err := upsertLessonQ(ctx, tx, lessonDedupeKey(l.Kind, categoryID, companyID, cue, action),
			l.Kind, cue, action, categoryID, companyID, initialStatus, resurrectRetired,
			LintAttackTechniques(MapAttackTechniques(cue+" "+action)))
		if err != nil {
			return 0, err
		}
		sourceKind := l.SourceKind
		if sourceKind == "" {
			sourceKind = "debrief"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO rsi_lesson_evidence(lesson_id,source_kind,source_id,detail)
			VALUES($1,$2,$3,$4)
			ON CONFLICT (lesson_id, source_kind, source_id) WHERE withdrawn_at IS NULL
			DO UPDATE SET detail=EXCLUDED.detail`,
			id, sourceKind, l.SourceID, lessonText(l.Detail, lessonDetailMax)); err != nil {
			return 0, err
		}
		touched[id] = true
	}
	return len(touched), nil
}

// UpsertDebriefLessonsForTask runs UpsertDebriefLessonsForTaskTx in its own
// transaction. The agent layer distills and redacts the lessons, then calls this
// so debrief-sourced lesson writes commit atomically, mirroring how
// ExtractLessonsForTask wraps extractLessonsForTaskQ.
func (d *DB) UpsertDebriefLessonsForTask(ctx context.Context, taskID int64, lessons []DebriefLesson) (int, error) {
	if len(lessons) == 0 {
		return 0, nil
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	n, err := UpsertDebriefLessonsForTaskTx(ctx, tx, taskID, lessons)
	if err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
