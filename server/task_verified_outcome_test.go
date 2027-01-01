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
