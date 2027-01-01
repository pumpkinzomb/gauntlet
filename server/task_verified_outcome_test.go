package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTaskVerifiedOutcome(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	task, err := m.CreateTask("verified outcome", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() { _ = m.pg.DeleteTask(taskID) }()

	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	defer stopTestServer(t, s, cancel)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	post := func(body string) *httptest.ResponseRecorder {
		return do(http.MethodPost, "/api/tasks/"+task.ID+"/verified-outcome", body)
	}

	// Validation: disallowed verdict, malformed body, bad id → 400.
	if rec := post(`{"verdict":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bogus verdict status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := post(`not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body status=%d", rec.Code)
	}
	if rec := do(http.MethodPost, "/api/tasks/not-a-number/verified-outcome", `{"verdict":"solved"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id status=%d", rec.Code)
	}
	// Unknown task → 404 (FK).
	if rec := do(http.MethodPost, "/api/tasks/999000111/verified-outcome", `{"verdict":"solved"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown task status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Valid upsert → 200, DTO echoes the verdict.
	rec := post(`{"verdict":"solved","verifier":"flag","evidence_ref":"traffic:7"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert status=%d body=%s", rec.Code, rec.Body.String())
	}
	var vo VerifiedOutcomeDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &vo); err != nil {
		t.Fatal(err)
	}
	if vo.Verdict != "solved" || vo.Verifier != "flag" || vo.EvidenceRef != "traffic:7" || vo.At == "" {
		t.Fatalf("upsert DTO=%+v", vo)
	}

	// Single task GET exposes verified_outcome.
	getTaskRec := do(http.MethodGet, "/api/tasks/"+task.ID, "")
	if getTaskRec.Code != http.StatusOK {
		t.Fatalf("get task status=%d", getTaskRec.Code)
	}
	var detail TaskDTO
	if err := json.Unmarshal(getTaskRec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.VerifiedOutcome == nil || detail.VerifiedOutcome.Verdict != "solved" {
		t.Fatalf("detail verified_outcome=%+v", detail.VerifiedOutcome)
	}

	// List GET exposes verified_outcome (whole-page map query).
	listRec := do(http.MethodGet, "/api/tasks", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status=%d", listRec.Code)
	}
	var list struct {
		Tasks []TaskDTO `json:"tasks"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, d := range list.Tasks {
		if d.ID == task.ID {
			seen = true
			if d.VerifiedOutcome == nil || d.VerifiedOutcome.Verdict != "solved" {
				t.Fatalf("list verified_outcome=%+v", d.VerifiedOutcome)
			}
		}
	}
	if !seen {
		t.Fatalf("task %s not in list", task.ID)
	}

	// Upsert again overwrites the verdict.
	if rec := post(`{"verdict":"unsolved","verifier":"oracle"}`); rec.Code != http.StatusOK {
		t.Fatalf("second upsert status=%d", rec.Code)
	}
	if vo, found, err := m.pg.VerifiedOutcome(context.Background(), taskID); err != nil || !found || vo.Verdict != "unsolved" {
		t.Fatalf("overwrite not persisted: found=%v err=%v vo=%+v", found, err, vo)
	}
}

// TestTaskVerifiedOutcomeOracleFinding covers the "solved" verdict producing a
// verified ORACLE-provenance finding, and the cases that must NOT create one.
func TestTaskVerifiedOutcomeOracleFinding(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()

	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	defer stopTestServer(t, s, cancel)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	post := func(taskID string, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/tasks/"+taskID+"/verified-outcome", bytes.NewReader([]byte(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	newTask := func() (string, int64) {
		task, err := m.CreateTask("oracle finding", "goal", nil, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := strconv.ParseInt(task.ID, 10, 64)
		t.Cleanup(func() { _ = m.pg.DeleteTask(id) })
		return task.ID, id
	}
	// oracleFindings returns the task's ORACLE-provenance findings.
	oracleFindings := func(taskID int64) []*db.DBFinding {
		all, err := m.pg.ListFindings(0)
		if err != nil {
			t.Fatal(err)
		}
		var out []*db.DBFinding
		for _, f := range all {
			if f.TaskID != nil && *f.TaskID == taskID && f.ConfirmationMethod == db.ConfirmationOracle {
				out = append(out, f)
			}
		}
		return out
	}

	findingBody := `{"verdict":"solved","verifier":"flag-checker","evidence_ref":"traffic:7",
		"finding":{"vulnclass":"idor","name":"IDOR on object","severity":"high",
		"summary":"Unauthorized object access via sequential id","evidence":"request/response proof blob"}}`

	// (a) solved + finding → one verified, confirmed oracle finding with evidence.
	taskA, idA := newTask()
	if rec := post(taskA, findingBody); rec.Code != http.StatusOK {
		t.Fatalf("(a) status=%d body=%s", rec.Code, rec.Body.String())
	}
	fs := oracleFindings(idA)
	if len(fs) != 1 {
		t.Fatalf("(a) want 1 oracle finding, got %d", len(fs))
	}
	f := fs[0]
	if f.VerificationStatus != db.VerificationVerified {
		t.Fatalf("(a) verification_status=%q want verified", f.VerificationStatus)
	}
	if f.ConfirmationMethod != db.ConfirmationOracle {
		t.Fatalf("(a) confirmation_method=%q want oracle", f.ConfirmationMethod)
	}
	if f.Status != db.FindingConfirmed {
		t.Fatalf("(a) status=%q want confirmed", f.Status)
	}
	if f.Worker != "oracle" {
		t.Fatalf("(a) worker=%q want oracle", f.Worker)
	}
	if f.Evidence == "" || f.VulnClass != "idor" || f.Summary == "" {
		t.Fatalf("(a) finding fields not populated: %+v", f)
	}
	if f.VerificationNote != "flag-checker" {
		t.Fatalf("(a) verification_note=%q want verifier", f.VerificationNote)
	}

	// (b) re-POST same → still exactly one (updated in place, not duplicated).
	updatedBody := `{"verdict":"solved","verifier":"flag-checker","finding":{"vulnclass":"idor",
		"name":"IDOR on object","severity":"critical","summary":"Updated summary","evidence":"new proof"}}`
	if rec := post(taskA, updatedBody); rec.Code != http.StatusOK {
		t.Fatalf("(b) status=%d body=%s", rec.Code, rec.Body.String())
	}
	fs = oracleFindings(idA)
	if len(fs) != 1 {
		t.Fatalf("(b) re-POST duplicated: want 1, got %d", len(fs))
	}
	if fs[0].ID != f.ID {
		t.Fatalf("(b) finding id changed %d -> %d", f.ID, fs[0].ID)
	}
	if fs[0].Summary != "Updated summary" || fs[0].Severity != db.SeverityCritical || fs[0].Evidence != "new proof" {
		t.Fatalf("(b) not updated in place: %+v", fs[0])
	}

	// (c) solved WITHOUT finding payload → no finding created.
	taskC, idC := newTask()
	if rec := post(taskC, `{"verdict":"solved","verifier":"flag"}`); rec.Code != http.StatusOK {
		t.Fatalf("(c) status=%d", rec.Code)
	}
	if n := len(oracleFindings(idC)); n != 0 {
		t.Fatalf("(c) want 0 findings, got %d", n)
	}

	// (d) unsolved + finding payload → no finding created.
	taskD, idD := newTask()
	unsolvedBody := `{"verdict":"unsolved","verifier":"flag","finding":{"vulnclass":"idor",
		"summary":"should be ignored","evidence":"x"}}`
	if rec := post(taskD, unsolvedBody); rec.Code != http.StatusOK {
		t.Fatalf("(d) status=%d", rec.Code)
	}
	if n := len(oracleFindings(idD)); n != 0 {
		t.Fatalf("(d) want 0 findings, got %d", n)
	}

	// (e) unknown/absent task id → 404, unchanged.
	if rec := post("999000222", findingBody); rec.Code != http.StatusNotFound {
		t.Fatalf("(e) unknown task status=%d body=%s", rec.Code, rec.Body.String())
	}
}
