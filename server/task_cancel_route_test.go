package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// TestCancelRoute exercises POST /api/tasks/{id}/cancel end-to-end: the route
// settles a task as cancelled/operator_cancelled, the response DTO carries both
// the end_reason and the resolved display_status, and the cancel is idempotent.
// It also asserts the three terminal reasons (cancel, budget, deadline) project
// to distinct display-status keys.
func TestCancelRoute(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()

	td := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, td, td, td)
	defer stopTestServer(t, s, cancel)
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}

	mkTask := func(name string) string {
		t.Helper()
		task, err := m.CreateTask(name, "cancel route coverage", nil, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		id, err := strconv.ParseInt(task.ID, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.pg.DeleteTask(id) })
		return task.ID
	}

	cancelReq := func(id string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/tasks/"+id+"/cancel", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	decode := func(rec *httptest.ResponseRecorder) TaskDTO {
		t.Helper()
		var dto TaskDTO
		if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
			t.Fatalf("decode dto: %v (body=%s)", err, rec.Body.String())
		}
		return dto
	}

	// Unknown task -> 404.
	if rec := cancelReq("999999999"); rec.Code != http.StatusNotFound {
		t.Fatalf("cancel missing task: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Functional cancel: a live task settles cancelled/operator_cancelled and
	// the DTO carries end_reason + display_status without a refetch.
	strID := mkTask("cancel route")
	rec := cancelReq(strID)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel: status=%d body=%s", rec.Code, rec.Body.String())
	}
	dto := decode(rec)
	if dto.Status != "cancelled" {
		t.Fatalf("status=%q want cancelled", dto.Status)
	}
	if dto.EndReason != db.EndReasonOperatorCancelled {
		t.Fatalf("end_reason=%q want %q", dto.EndReason, db.EndReasonOperatorCancelled)
	}
	if dto.DisplayStatus != DisplayCancelled {
		t.Fatalf("display_status=%q want %q", dto.DisplayStatus, DisplayCancelled)
	}

	// Idempotent: a second cancel re-affirms the same committed state.
	rec2 := cancelReq(strID)
	if rec2.Code != http.StatusOK {
		t.Fatalf("re-cancel: status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	if d2 := decode(rec2); d2.Status != "cancelled" || d2.EndReason != db.EndReasonOperatorCancelled {
		t.Fatalf("re-cancel drifted: status=%q end_reason=%q", d2.Status, d2.EndReason)
	}

	// Distinct display keys for the three terminal reasons. A budget cut and a
	// deadline timeout share the raw 'timeout' status but split by end_reason; a
	// cancel is its own status.
	projection := func(id string) TaskDTO {
		t.Helper()
		tk, ok := m.Task(id)
		if !ok {
			t.Fatalf("task %s missing from manager", id)
		}
		return taskDTO(tk, s.resolvedTaskStatus(tk))
	}

	budgetID := mkTask("budget cut")
	if _, won, err := m.SettleTaskTerminal(budgetID, false, db.EndReasonBudget); err != nil || !won {
		t.Fatalf("budget settle won=%v err=%v", won, err)
	}
	if got := projection(budgetID); got.Status != "timeout" || got.DisplayStatus != DisplayBudgetExhausted {
		t.Fatalf("budget: status=%q display=%q want timeout/%s", got.Status, got.DisplayStatus, DisplayBudgetExhausted)
	}

	deadlineID := mkTask("deadline timeout")
	if _, won, err := m.SettleTaskTerminal(deadlineID, false, db.EndReasonDeadline); err != nil || !won {
		t.Fatalf("deadline settle won=%v err=%v", won, err)
	}
	if got := projection(deadlineID); got.Status != "timeout" || got.DisplayStatus != DisplayDeadlineTimeout {
		t.Fatalf("deadline: status=%q display=%q want timeout/%s", got.Status, got.DisplayStatus, DisplayDeadlineTimeout)
	}

	// All three display keys must differ so the UI can tell them apart.
	if DisplayCancelled == DisplayBudgetExhausted ||
		DisplayCancelled == DisplayDeadlineTimeout ||
		DisplayBudgetExhausted == DisplayDeadlineTimeout {
		t.Fatalf("display keys not distinct: cancel=%s budget=%s deadline=%s",
			DisplayCancelled, DisplayBudgetExhausted, DisplayDeadlineTimeout)
	}
}
