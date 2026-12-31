package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/agent"
)

// settingDefaultTaskBudgetTokens is the token cap of every task without its own
// budget override. Missing / invalid → agent.DefaultTaskBudgetTokens.
const settingDefaultTaskBudgetTokens = "default_task_budget_tokens"

const maxDefaultTaskBudgetTokens int64 = 1_000_000_000_000 // 1e12

// storedDefaultTaskBudgetTokens reads the stored default; ok is false when it is
// missing, invalid or not positive.
func storedDefaultTaskBudgetTokens(store interface {
	GetSetting(key string) (string, bool, error)
}) (int64, bool, error) {
	v, ok, err := store.GetSetting(settingDefaultTaskBudgetTokens)
	if err != nil || !ok {
		return 0, false, err
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n <= 0 {
		return 0, false, nil
	}
	return n, true, nil
}

// defaultBudgetReadHandler returns the default task token budget and whether it
// comes from the database or is the built-in one.
func (s *Server) defaultBudgetReadHandler(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	n, ok, err := storedDefaultTaskBudgetTokens(s.m.pg)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		writeJSON(w, 200, map[string]any{"tokens": agent.DefaultTaskBudgetTokens, "source": "builtin"})
		return
	}
	writeJSON(w, 200, map[string]any{"tokens": n, "source": "db"})
}

// defaultBudgetHandler stores the default task token budget. It applies when a
// task's ledger is next built; a running task keeps its cap (taskBudgetHandler
// changes that one).
func (s *Server) defaultBudgetHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tokens int64 `json:"tokens"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.Tokens <= 0 || req.Tokens > maxDefaultTaskBudgetTokens {
		writeErr(w, 400, fmt.Sprintf("tokens must be between 1 and %d", maxDefaultTaskBudgetTokens))
		return
	}
	if s.m.pg == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	if err := s.m.pg.SetSetting(settingDefaultTaskBudgetTokens, strconv.FormatInt(req.Tokens, 10)); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"tokens": req.Tokens, "source": "db"})
}
