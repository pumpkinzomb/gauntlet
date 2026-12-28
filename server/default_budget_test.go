package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeSetting struct {
	value string
	ok    bool
	err   error
}

func (f fakeSetting) GetSetting(key string) (string, bool, error) {
	if key != "default_task_budget_tokens" {
		return "", false, errors.New("unexpected key " + key)
	}
	return f.value, f.ok, f.err
}

func TestStoredDefaultTaskBudgetTokens(t *testing.T) {
	failed := errors.New("down")
	for _, tc := range []struct {
		in     fakeSetting
		want   int64
		wantOK bool
	}{
		{fakeSetting{}, 0, false},
		{fakeSetting{value: "40000000", ok: true}, 40_000_000, true},
		{fakeSetting{value: "0", ok: true}, 0, false},
		{fakeSetting{value: "-5", ok: true}, 0, false},
		{fakeSetting{value: "4e7", ok: true}, 0, false},
		{fakeSetting{err: failed}, 0, false},
	} {
		got, ok, err := storedDefaultTaskBudgetTokens(tc.in)
		if got != tc.want || ok != tc.wantOK || !errors.Is(err, tc.in.err) {
			t.Errorf("%+v: got %d %v %v", tc.in, got, ok, err)
		}
	}
}

func TestDefaultBudgetHandlerRejectsInvalid(t *testing.T) {
	s := &Server{m: &Manager{}}
	for _, body := range []string{`{}`, `{"tokens":0}`, `{"tokens":-1}`, `{"tokens":1000000000001}`, `{"tokens":1.5}`, `{"tokens":"5"}`, `x`} {
		w := httptest.NewRecorder()
		s.defaultBudgetHandler(w, httptest.NewRequest(http.MethodPost, "/api/config/default-budget", strings.NewReader(body)))
		if w.Code != 400 {
			t.Errorf("%s: status %d, want 400", body, w.Code)
		}
	}
}

func TestDefaultBudgetRoundTrip(t *testing.T) {
	pg := openToolsPG(t)
	del := func() { _, _ = pg.Exec("DELETE FROM settings WHERE key=$1", settingDefaultTaskBudgetTokens) }
	del()
	t.Cleanup(del)
	s := &Server{m: &Manager{pg: pg}}
	read := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		s.defaultBudgetReadHandler(w, httptest.NewRequest(http.MethodGet, "/api/config/default-budget", nil))
		if got := strings.TrimSpace(w.Body.String()); w.Code != 200 || got != want {
			t.Fatalf("GET = %d %s, want %s", w.Code, got, want)
		}
	}
	read(`{"source":"builtin","tokens":5000000}`)
	w := httptest.NewRecorder()
	s.defaultBudgetHandler(w, httptest.NewRequest(http.MethodPost, "/api/config/default-budget", strings.NewReader(`{"tokens":40000000}`)))
	if w.Code != 200 {
		t.Fatalf("POST = %d %s", w.Code, w.Body)
	}
	read(`{"source":"db","tokens":40000000}`)
}
