package agent

import (
	"context"

	"github.com/Autumn-27/artex/db"
)

// debriefLessonNodeLimit bounds how many of a task's nodes the debrief
// distillation scans. Real tasks never approach this; it is a runaway guard.
const debriefLessonNodeLimit = 5000

// DistillDebriefLessonsForTask reads every worker debrief recorded for a task
// and persists the durable, cross-task knowledge it carries into the shared
// rsi_lessons store. It runs at task completion alongside ExtractLessonsForTask,
// which only mines finding outcomes; this closes the gap where a worker's
// end-of-run debrief — what it tried and disproved — evaporated after the task.
//
// Falsified claims become negative lessons ("this hypothesis was disproven here,
// do not re-pursue without new mechanics") — the family-closure knowledge the
// finding-only extractor never captured. Observed deltas whose cited exchanges
// are traffic-verified become positive lessons ("this state change reproduces").
// Adjacent pivots are left out: they are speculative next directions, not
// verified knowledge, and would only add noise to the cross-task store.
//
// Secrets: debrief metadata is redacted and traffic-verified when written
// (attachDebriefMetadata); empty/placeholder markers are dropped here; and the
// db evidence gate rejects any row missing a cue, action, or source. No raw
// secret or empty row reaches the lesson store. Returns the number of distinct
// lessons touched.
func DistillDebriefLessonsForTask(ctx context.Context, pg *db.DB, store *db.ExplorationStore, taskID int64, abstract func(context.Context, []db.DebriefLesson) AbstractResult) (int, error) {
	if pg == nil || store == nil {
		return 0, nil
	}
	nodes, err := store.Nodes(debriefLessonNodeLimit)
	if err != nil {
		return 0, err
	}
	var lessons []db.DebriefLesson
	for _, n := range nodes {
		if n == nil {
			continue
		}
		// Non-intent nodes have no worker output and yield nil here, so scanning
		// every node is correct, just a superset of the intent nodes.
		resAct, _, err := store.LatestWorkerOutput(n.ID)
		if err != nil || resAct == nil {
			continue
		}
		d := debriefFromMetadata(resAct.Metadata)
		if d == nil {
			continue
		}
		for _, fc := range d.FalsifiedClaims {
			claim := cleanDebriefText(fc.Claim, debriefMaxText)
			if claim == "" || isDebriefEmptyMarker(claim) {
				continue
			}
			detail := ""
			if ev := cleanDebriefText(fc.Evidence, debriefMaxEvidence); ev != "" && !isDebriefEmptyMarker(ev) {
				detail = "evidence: " + ev
			}
			lessons = append(lessons, db.DebriefLesson{
				Kind:     "negative",
				Cue:      "falsified hypothesis",
				Action:   "Falsified here — do not re-pursue without new mechanics: " + claim,
				SourceID: resAct.ID,
				Detail:   detail,
			})
		}
		for _, od := range d.ObservedDeltas {
			// effect-vs-readout: a delta survives into stored metadata with its
			// exchange IDs intact only when every cited exchange is traffic-
			// verified; a citation-less delta is an unbacked observation, not an
			// effect-grade signal, so it is not promoted to a lesson.
			if len(od.ExchangeIDs) == 0 {
				continue
			}
			delta := cleanDebriefText(od.Delta, debriefMaxText)
			if delta == "" || isDebriefEmptyMarker(delta) {
				continue
			}
			cue := "observed delta"
			if field := cleanDebriefText(od.Field, debriefMaxField); field != "" && !isDebriefEmptyMarker(field) {
				cue = "delta: " + field
			}
			detail := ""
			if ev := cleanDebriefText(od.Evidence, debriefMaxEvidence); ev != "" && !isDebriefEmptyMarker(ev) {
				detail = "evidence: " + ev
			}
			lessons = append(lessons, db.DebriefLesson{
				Kind:     "positive",
				Cue:      cue,
				Action:   "Confirmed state change — " + delta,
				SourceID: resAct.ID,
				Detail:   detail,
			})
		}
	}
	// Generalize episodic lessons into transferable methodology when a distiller
	// is wired (opt-in). Fail-safe: abstract() returns the originals on any error.
	//
	// Contamination guard: a lesson the abstractor RAN on but could not generalize
	// stays raw and target-specific (names this run's app/host/paths). Raw =
	// non-transferable = contamination risk in a sibling target's student prompt,
	// so we persist it NON-INJECTED (NonInjectable → stored 'retired': kept for the
	// record/audit, excluded from the injection selection) rather than dropping it
	// (lossless) or injecting it (overfit). We only down-rank per-lesson declines:
	// if the abstractor could not run at all for this batch (nil, LLM error, or
	// off-contract output → res.Ran=false), we keep every lesson injectable, so a
	// transient outage never silently kills a whole batch of learning.
	if abstract != nil {
		res := abstract(ctx, lessons)
		lessons = res.Lessons
		if res.Ran {
			for i := range lessons {
				if i < len(res.Generalized) && !res.Generalized[i] {
					lessons[i].NonInjectable = true
				}
			}
		}
	}
	return pg.UpsertDebriefLessonsForTask(ctx, taskID, lessons)
}
