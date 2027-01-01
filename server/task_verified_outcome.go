package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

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
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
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
