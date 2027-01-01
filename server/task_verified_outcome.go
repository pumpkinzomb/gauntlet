package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// oracleFindingWorker tags the finding author when an out-of-band oracle verdict
// produces a finding. Paired with confirmation_method="oracle", it keeps the
// finding distinguishable from agent-authored ones (provenance).
const oracleFindingWorker = "oracle"

// oracleFindingPOE is the proof-of-exploitation level for an oracle-backed
// finding: the out-of-band oracle is ground truth that the goal was achieved, so
// it is the highest/confirmed level (4 = critical impact).
const oracleFindingPOE = 4

// verifiedOutcomeVerdicts is the closed set of verdicts an external verifier may
// record. Kept here (the API layer) rather than in the DB so a new verdict is a
// one-line change with no migration.
var verifiedOutcomeVerdicts = map[string]bool{
	"solved":   true,
	"unsolved": true,
	"unknown":  true,
}

// setTaskVerifiedOutcome records the authoritative verifier verdict for a task.
// This is the layer that keeps the UI from mis-reading the agent's self-declared
// "goals_met" as proof the task was solved: only an external verifier (XBEN flag
// check, a custom target's oracle) writes here. Upsert — one verdict per task.
func (s *Server) setTaskVerifiedOutcome(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	var req struct {
		Verdict     string `json:"verdict"`
		Verifier    string `json:"verifier"`
		EvidenceRef string `json:"evidence_ref"`
		// Finding, when present on a "solved" verdict, produces a visible,
		// verified ORACLE-provenance finding so the Findings UI shows "what was
		// vulnerable + proof" even when no agent logged one. vulnclass/name/summary
		// are general (they feed the RSI lesson pipeline); only evidence carries
		// target-specifics. Optional — absent leaves behavior unchanged.
		Finding *struct {
			VulnClass string `json:"vulnclass"`
			Name      string `json:"name"`
			Severity  string `json:"severity"`
			Summary   string `json:"summary"`
			Evidence  string `json:"evidence"`
		} `json:"finding"`
	}
	// 64KiB (up from 16KiB) to fit a finding's evidence blob alongside the verdict.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid request body")
		return
	}
	verdict := strings.TrimSpace(req.Verdict)
	if !verifiedOutcomeVerdicts[verdict] {
		writeErr(w, 400, "verdict must be one of solved, unsolved, unknown")
		return
	}
	verifier := strings.TrimSpace(req.Verifier)
	evidenceRef := strings.TrimSpace(req.EvidenceRef)
	if err := s.m.PG().UpsertVerifiedOutcome(r.Context(), id, verdict, verifier, evidenceRef); err != nil {
		if isFKViolation(err) {
			writeErr(w, 404, "task not found")
			return
		}
		slog.Error("[tasks] verified outcome upsert failed", "task_id", id, "err", err)
		writeErr(w, 500, "verified outcome upsert failed")
		return
	}
	vo, found, err := s.m.PG().VerifiedOutcome(r.Context(), id)
	if err != nil {
		slog.Error("[tasks] verified outcome read-back failed", "task_id", id, "err", err)
		writeErr(w, 500, "verified outcome read-back failed")
		return
	}
	// A genuine oracle-confirmed solve may carry no agent-logged finding, so the
	// Findings UI would show nothing. When the verdict is "solved" and a finding
	// payload is present, upsert a verified ORACLE-provenance finding for the task
	// BEFORE re-driving extraction, so the finding-based lesson path can learn from
	// it. Idempotent (dedup on task/confirmation_method/vulnclass). Best-effort: the
	// verdict already committed, so a finding error is logged, not surfaced.
	if verdict == "solved" && req.Finding != nil {
		vulnclass := strings.TrimSpace(req.Finding.VulnClass)
		summary := strings.TrimSpace(req.Finding.Summary)
		if vulnclass != "" && summary != "" {
			if err := s.upsertOracleFinding(r.Context(), id, vulnclass, summary, req.Finding.Name, req.Finding.Severity, req.Finding.Evidence, verifier); err != nil {
				slog.Error("[tasks] oracle finding upsert failed", "task_id", id, "err", err)
			}
		}
	}
	// Re-drive RSI lesson extraction now that the authoritative verdict exists.
	// Lesson extraction at task completion keys on the verdict (gate self-claimed
	// findings on "unsolved", synthesize a positive methodology lesson on
	// "solved"), but a verdict often lands later (async verifier, backfill) than
	// the completion that first ran extraction. Re-running here closes that gap.
	// It is idempotent (fixed evidence keys, dedup) and best-effort — it uses its
	// own background context and runs off the request path, so a slow or failing
	// run never delays or fails the verdict write that already committed.
	go s.m.extractLessons(id)
	writeJSON(w, 200, verifiedOutcomeDTO(vo, found))
}

// upsertOracleFinding creates or updates the single ORACLE-provenance finding for
// a task so a genuine oracle-confirmed solve is visible in the Findings UI with
// proof. It is idempotent: OracleFindingID dedups on
// (task_id, confirmation_method="oracle", vulnclass), so a re-recorded verdict
// updates that row in place rather than adding another.
//
// The finding is attached to no exploration node (nodeID 0 → NULL): it has no
// originating agent node, and a NULL node keeps the node-payload mirror out of
// the picture. confirmation_method="oracle" (set first, so the dedup key is in
// place right after insert) + worker="oracle" mark its provenance; evidence and
// verification_note (the verifier) are the only target-specific fields — the
// general vulnclass/name/summary are what the lesson pipeline reads.
func (s *Server) upsertOracleFinding(ctx context.Context, taskID int64, vulnclass, summary, name, severity, evidence, verifier string) error {
	pg := s.m.PG()
	name = db.ResolveFindingName(name, summary, vulnclass)
	fid, found, err := pg.OracleFindingID(taskID, vulnclass)
	if err != nil {
		return err
	}
	if !found {
		if fid, err = pg.AddFinding(taskID, 0, vulnclass, name, severity, summary, evidence, oracleFindingWorker, nil); err != nil {
			return err
		}
	}
	// Record provenance + verified state first, so confirmation_method="oracle"
	// (the dedup key) is set immediately after insert and a retry can never create
	// a second row. Reuses the shared verification setter and its enum validation.
	if err := pg.SetFindingVerification(fid, db.VerificationVerified, oracleFindingPOE, verifier, db.ConfirmationOracle); err != nil {
		return err
	}
	// Content + confirmed triage, re-applied verbatim on re-POST.
	status := db.FindingConfirmed
	_, _, _, err = pg.PatchFinding(ctx, fid, db.FindingPatch{
		Name:     &name,
		Severity: &severity,
		Summary:  &summary,
		Evidence: &evidence,
		Status:   &status,
	})
	return err
}
