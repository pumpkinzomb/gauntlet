package agent

import (
	"context"
	"encoding/json"
	"log"

	"github.com/Autumn-27/artex/db"
)

// debriefLessonNodeLimit bounds how many of a task's nodes the debrief
// distillation scans. Real tasks never approach this; it is a runaway guard.
const debriefLessonNodeLimit = 5000

// overfitAssetScanLimit bounds how many of a task's assets the overfit token
// builder reads. Real tasks have far fewer; it is a runaway guard.
const overfitAssetScanLimit = 2000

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

	// Overfit auto-guard. Even a lesson the abstractor rewrote into clean prose
	// can still name an identifier specific to THIS deployment (a challenge/host
	// proper noun the model failed to strip). Injecting such a lesson lets the
	// RSI student memorize one target's answer key instead of transferable
	// technique, so we retire it automatically: NonInjectable → persisted
	// 'retired' (kept for audit, excluded from injection selection). This runs
	// regardless of whether a distiller is wired — the check is on the FINAL
	// lesson text, not on how it was produced. The token set is built from this
	// task's own scope/assets/facts and excludes short + generic class terms, so
	// a genuinely general lesson is kept (false-negative preferred). See
	// applyOverfitGuard / buildTaskOverfitTokens.
	if len(lessons) > 0 {
		applyOverfitGuard(taskID, lessons, buildTaskOverfitTokens(pg, store, taskID, nodes))
	}
	return pg.UpsertDebriefLessonsForTask(ctx, taskID, lessons)
}

// applyOverfitGuard marks every still-injectable lesson whose cue+action names a
// per-task deployment token or a static deployment artifact as NonInjectable, so
// it persists 'retired' instead of injectable 'candidate'. Each auto-retire is
// logged for audit (task id, lesson kind + cue, and the token/artifact matched).
// Lessons already NonInjectable (the abstractor declined them) are left as-is.
func applyOverfitGuard(taskID int64, lessons []db.DebriefLesson, tokenSet map[string]struct{}) {
	for i := range lessons {
		if lessons[i].NonInjectable {
			continue
		}
		combined := lessons[i].Cue + " " + lessons[i].Action
		if tok := lessonOverfitForTask(combined, tokenSet); tok != "" {
			lessons[i].NonInjectable = true
			log.Printf("[rsi] auto-retire overfit debrief lesson (task %d kind=%s cue=%q): matched deployment-specific token %q",
				taskID, lessons[i].Kind, lessons[i].Cue, tok)
			continue
		}
		if art := lessonMatchesStaticOverfit(combined); art != "" {
			lessons[i].NonInjectable = true
			log.Printf("[rsi] auto-retire overfit debrief lesson (task %d kind=%s cue=%q): matched static deployment artifact %q",
				taskID, lessons[i].Kind, lessons[i].Cue, art)
		}
	}
}

// buildTaskOverfitTokens gathers the identifiers specific to THIS task's
// deployment — the tokens that can never appear in a transferable lesson. It
// draws from three task-scoped sources and classifies each by how it should be
// tokenized (see taskOverfitTokensFrom):
//   - scope hosts (HostsByTask) and asset identifier fields (domain/root_domain,
//     url, app_name, bundle_id, service_name, bound_domains, record_value, auth
//     usernames): structured identifiers, so a long distinctive label counts.
//   - asset prose fields (page_title, app_description, technologies) and fact
//     node payloads: free text, so only tokens with identifier structure survive
//     and ordinary words are ignored.
//
// It is best-effort: a DB read error degrades the set but never fails
// distillation. Harvesting a secret value here is harmless — the set is
// ephemeral and only ever makes lessons MORE restricted (it is never persisted
// or injected), so a leaked token can only cause extra retiring, never exposure.
func buildTaskOverfitTokens(pg *db.DB, store *db.ExplorationStore, taskID int64, nodes []*db.Node) map[string]struct{} {
	if pg == nil {
		return nil
	}
	var idents, freeText []string
	as := pg.Assets()
	if as != nil {
		if hosts, err := as.HostsByTask(taskID); err == nil {
			idents = append(idents, hosts...)
		}
		if assets, err := as.QueryByTask(taskID, "", overfitAssetScanLimit, 0); err == nil {
			for _, a := range assets {
				if a == nil {
					continue
				}
				idents = append(idents, a.Domain, a.RootDomain, a.URL, a.AppName, a.BundleID, a.ServiceName)
				idents = append(idents, a.BoundDomains...)
				idents = append(idents, a.RecordValue...)
				for _, au := range a.Auth {
					if u, ok := au["username"].(string); ok {
						idents = append(idents, u)
					}
				}
				freeText = append(freeText, a.PageTitle, a.AppDescription)
				freeText = append(freeText, a.Technologies...)
			}
		}
	}
	for _, n := range nodes {
		if n == nil || n.Kind != "fact" {
			continue
		}
		freeText = append(freeText, payloadStrings(n.Payload)...)
	}
	return taskOverfitTokensFrom(idents, freeText)
}

// payloadStrings returns every string leaf in a fact node's JSON payload, so the
// overfit tokenizer sees the fact's text/summary/filename values. Malformed
// payloads yield nothing (best-effort).
func payloadStrings(payload json.RawMessage) []string {
	if len(payload) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(payload, &v); err != nil {
		return nil
	}
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case string:
			out = append(out, t)
		case []any:
			for _, e := range t {
				walk(e)
			}
		case map[string]any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}
