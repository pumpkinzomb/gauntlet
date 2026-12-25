package server

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmpool"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
)

// budgetRun runs one intent of a new task on an unpooled global profile whose
// provider always fails with failure, through the real runtime and recorder.
func budgetRun(t *testing.T, failure string) (g *gateServer, task *Task, prov *scriptedLLMProvider, intentID, profileID int64) {
	t.Helper()
	defaultBudgetEnv(t)
	defer withZeroRetryBackoff()()
	g = newGateServer(t)
	previous := g.m.pg.LLMRetryPolicy()
	if err := g.m.pg.SetLLMRetryPolicy(db.LLMRetryPolicy{Intent: db.RetryRule{IntervalMS: 1}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.m.pg.SetLLMRetryPolicy(previous) })
	name := fmt.Sprintf("park-%d", time.Now().UnixNano())
	profileID, err := g.m.pg.SaveProfile(&db.LLMProfile{Name: name, Format: "openai", Model: "glm-5.3", BaseURL: "http://127.0.0.1:1", APIKey: "k", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.m.pg.DeleteProfile(profileID) })

	prov = &scriptedLLMProvider{err: errors.New(failure)}
	g.s.cfgMu.Lock()
	g.s.llmOn, g.s.llmHealthProfileID = true, profileID
	g.s.llmCfg = agent.Config{Format: llm.FormatOpenAI, Model: "glm-5.3", APIKey: "k", Stream: true}
	g.s.llmProv = llmrec.Wrap(prov, g.m.pg, "glm-5.3", name, "", "", func() bool { return false })
	g.s.cfgMu.Unlock()

	task = g.newTask(t, db.TaskCreateOptions{})
	intentID, err = task.Store.AddIntent(map[string]any{"summary": "budget of a failing model"}, 1, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	intent, token, claimedAt := g.s.engine.claimNext(task, "work#1")
	if intent == nil {
		t.Fatal("no intent claimed")
	}
	worker := agent.NewWorker(&taskLLMRuntime{s: g.s, taskID: task.ID, agentKey: "worker"}, "test-model", g.m.dir, nil, 0, 8)
	g.s.engine.runIntent(context.Background(), task, "work#1", worker, intent, token, claimedAt, "", "")
	return g, task, prov, intentID, profileID
}

func intentState(t *testing.T, g *gateServer, id int64) (state string) {
	t.Helper()
	if err := g.m.pg.QueryRow(`SELECT state FROM exploration_nodes WHERE id=$1`, id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func usageRows(t *testing.T, g *gateServer, taskID, class string) (n int) {
	t.Helper()
	if err := g.m.pg.QueryRow(`SELECT count(*) FROM llm_usage WHERE task_id=$1 AND status='error' AND error_class=$2`, taskID, class).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The bug: a rejected key was rerun twice and spent three turns of the task
// budget, and the zero-token run became the average worker cost.
func TestRejectedProfileSpendsNoBudgetAndParks(t *testing.T) {
	for _, tc := range []struct{ name, failure, class string }{
		{"auth 401", `openai: status 401: {"error":{"message":"User not found."}}`, "auth"},
		{"auth 403", `openai: status 403: {"error":{"message":"key disabled"}}`, "auth"},
		{"quota", `openai: status 402: {"error":{"message":"Insufficient credits"}}`, "quota_exhausted"},
		{"model", `openai: status 404: {"error":{"code":"model_not_found"}}`, "model_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, task, prov, intentID, profileID := budgetRun(t, tc.failure)
			e := g.s.engine
			if prov.calls != 1 {
				t.Errorf("provider calls=%d, want 1", prov.calls)
			}
			st := testBudgetLedger(t, e, task.ID).State()
			if st.Spent != (agent.Spend{}) {
				t.Errorf("spent=%+v, want nothing", st.Spent)
			}
			if st.Estimate.Tokens != agent.DefaultWorkerEstimateTokens || st.Estimate.Turns != agent.DefaultWorkerEstimateTurns {
				t.Errorf("worker estimate=%+v, want the defaults", st.Estimate)
			}
			// Logged all the same, and a restored ledger agrees with the live one.
			if n := usageRows(t, g, task.ID, tc.class); n != 1 {
				t.Errorf("llm_usage rows with class %s = %d, want 1", tc.class, n)
			}
			if tokens, turns, _, err := g.m.pg.TaskLLMSpendWithCost(task.ID); err != nil || tokens != 0 || turns != 0 {
				t.Errorf("restored spend = %d tokens / %d turns (%v), want 0/0", tokens, turns, err)
			}

			// Parked: the intent waits in the frontier and nothing starts on the profile.
			if state := intentState(t, g, intentID); state != "open" {
				t.Errorf("intent state=%q, want open", state)
			}
			if !e.llmHeld(task, "worker") || !e.llmHoldsPlanning(task) {
				t.Error("a rejected profile must hold workers and planning")
			}
			// The operator is told once per configuration, not per probe.
			g.s.noteLLMOutcome(task.ID, taskLLMSelection{task: task, healthProfileID: profileID, cfg: g.s.llmCfg}, prov.err)
			var notices int
			if err := g.m.pg.QueryRow(`SELECT count(*) FROM activity WHERE exploration_id=(SELECT exploration_id FROM tasks WHERE id::text=$1) AND kind='llm_failover' AND is_error`, task.ID).Scan(&notices); err != nil || notices != 1 {
				t.Errorf("operator notices=%d (%v), want 1", notices, err)
			}

			// An outage on the still open breaker is not a rejection.
			parked := taskLLMSelection{task: task, healthProfileID: profileID, cfg: g.s.llmCfg}
			g.s.noteLLMOutcome(task.ID, parked, errors.New("openai: status 503: down"))
			if e.llmHeld(task, "worker") {
				t.Error("an outage must not hold the task")
			}
			g.s.noteLLMOutcome(task.ID, parked, prov.err)
			if !e.llmHeld(task, "worker") {
				t.Error("a repeated rejection must hold the task again")
			}

			// A new key releases it at once, and so does the operator's recovery.
			old := g.s.llmCfg
			g.s.llmCfg.APIKey = "new"
			if e.llmHeld(task, "worker") {
				t.Error("an edited configuration must not stay parked")
			}
			g.s.llmCfg = old
			g.s.llmHealth.Reset(profileID)
			if e.llmHeld(task, "worker") {
				t.Error("a recovered profile must not stay parked")
			}
		})
	}
}

// Failures that may pass keep their reruns and stay metered.
func TestTransientFailureStillRerunsAndCounts(t *testing.T) {
	g, task, prov, intentID, _ := budgetRun(t, "openai: status 503: upstream down")
	want := (1 + modelErrorRetries) * (1 + sameProviderStreamRetries)
	if prov.calls != want {
		t.Errorf("provider calls=%d, want %d", prov.calls, want)
	}
	if st := testBudgetLedger(t, g.s.engine, task.ID).State(); st.Spent.Turns != int64(want) {
		t.Errorf("spent turns=%d, want %d", st.Spent.Turns, want)
	}
	if n := usageRows(t, g, task.ID, "transient"); n != want {
		t.Errorf("transient rows=%d, want %d", n, want)
	}
	if state := intentState(t, g, intentID); state != "blocked" {
		t.Errorf("intent state=%q, want blocked", state)
	}
	if g.s.engine.llmHeld(task, "worker") {
		t.Error("a transient failure must not park the profile")
	}
}

func TestModelErrorReruns(t *testing.T) {
	for _, tc := range []struct {
		err             string
		alone, chainedN int
	}{
		{"openai: status 401: no", 0, 3},
		{"openai: status 402: insufficient credit", 0, 3},
		{"openai: status 404: model_not_found", 0, 3},
		{"openai: status 429: slow down", 3, 3},
		{"openai: status 502: bad gateway", 3, 3},
		{"openai: status 400: context_length_exceeded", 0, 3},
		{"openai: status 400: cyber_policy", 0, 3},
		{"openai: status 400: bad field", 3, 3},
		{"something odd", 1, 3},
	} {
		err := errors.New(tc.err)
		if got := modelErrorReruns(harness.ReasonModelError, err, 3, false); got != tc.alone {
			t.Errorf("%q: %d reruns, want %d", tc.err, got, tc.alone)
		}
		if got := modelErrorReruns(harness.ReasonModelError, err, 3, true); got != tc.chainedN {
			t.Errorf("%q chained: %d reruns, want %d", tc.err, got, tc.chainedN)
		}
	}
	pooled := fmt.Errorf("%w: %w", llmpool.ErrExhausted, errors.New("openai: status 401: no"))
	if got := modelErrorReruns(harness.ReasonModelError, pooled, 3, false); got != 3 {
		t.Errorf("exhausted pool: %d reruns, want 3", got)
	}
	if got := modelErrorReruns(harness.ReasonCompleted, nil, 3, false); got != 0 {
		t.Errorf("completed run: %d reruns, want 0", got)
	}
}
