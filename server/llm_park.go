package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmpolicy"
	"github.com/Autumn-27/artex/llmpool"
	"github.com/Autumn-27/norma/harness"
)

// A profile outside a task chain and outside the failover pool has nothing to
// fall back on. When its key, balance or model name is rejected, every further
// call fails the same way, so it is parked: the engine claims and plans nothing
// that would run on it until the breaker lets one probe through, the operator
// recovers it, or its configuration changes.

// llmParkEnvWindow parks the environment-only configuration, which has no
// profile row and therefore no breaker window.
const llmParkEnvWindow = 5 * time.Minute

type llmPark struct {
	cfg      agent.Config // the rejected configuration; an edited one is not parked
	rejected bool         // the last failure was a rejection, not an outage
	envUntil time.Time    // profile 0 only; other profiles follow their breaker
	notified map[string]bool
}

type llmParking struct {
	mu sync.Mutex
	m  map[int64]*llmPark // by llm_profiles id, 0 = environment configuration
}

// park records a rejection and reports whether taskID has yet to be told.
func (p *llmParking) park(id int64, cfg agent.Config, taskID string) (first bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[int64]*llmPark{}
	}
	entry := p.m[id]
	if entry == nil || entry.cfg != cfg {
		entry = &llmPark{cfg: cfg, notified: map[string]bool{}}
		p.m[id] = entry
	}
	entry.rejected = true
	entry.envUntil = time.Now().Add(llmParkEnvWindow)
	first = !entry.notified[taskID]
	entry.notified[taskID] = true
	return first
}

func (p *llmParking) clear(id int64) {
	p.mu.Lock()
	delete(p.m, id)
	p.mu.Unlock()
}

// release lifts the hold but remembers who was notified. A breaker that later
// opens on an outage must not look like the rejection.
func (p *llmParking) release(id int64) {
	p.mu.Lock()
	if entry := p.m[id]; entry != nil {
		entry.rejected = false
	}
	p.mu.Unlock()
}

func (p *llmParking) empty() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.m) == 0
}

func (p *llmParking) held(id int64, cfg agent.Config, health *llmpool.Registry) bool {
	p.mu.Lock()
	entry := p.m[id]
	held := entry != nil && entry.rejected && entry.cfg == cfg && (id != 0 || time.Now().Before(entry.envUntil))
	p.mu.Unlock()
	return held && (id == 0 || (health != nil && health.IsOpen(id)))
}

// noteLLMOutcome parks or releases the profile an unchained, unpooled call ran
// on. Chains advance to the next profile and the pool fails over on their own.
func (s *Server) noteLLMOutcome(taskID string, sel taskLLMSelection, err error) {
	if sel.profileID != 0 || sel.pooled {
		return
	}
	if err == nil {
		s.llmParks.clear(sel.healthProfileID)
		return
	}
	class := llmpolicy.Classify(err)
	if !class.FailFast() {
		s.llmParks.release(sel.healthProfileID)
		return
	}
	if !s.llmParks.park(sel.healthProfileID, sel.cfg, taskID) {
		return // this task was already told
	}
	label := "environment LLM configuration"
	if sel.healthProfileID != 0 {
		label = llmAuditProfileLabel(s.llmAuditProfile(sel.healthProfileID))
	}
	summary := fmt.Sprintf("%s %s: LLM calls on it are held until it is fixed or a later probe succeeds", label, llmClassLabel(class))
	log.Printf("[task-llm] task %s: %s: %v", taskID, summary, err)
	if sel.task != nil && s.engine != nil {
		s.engine.emitActivity(sel.task, db.Activity{Worker: "system", Kind: "llm_failover", IsError: true, Summary: summary, Detail: err.Error()})
	}
}

func llmClassLabel(class llmpolicy.Class) string {
	switch class {
	case llmpolicy.ClassQuota:
		return "quota exhausted"
	case llmpolicy.ClassAuth:
		return "rejected the credentials"
	case llmpolicy.ClassModelNotFound:
		return "does not know the configured model"
	}
	return "failed consecutive calls"
}

// llmParked reports whether the provider a role of this task would run on is
// parked. It resolves the provider only while something is parked.
func (s *Server) llmParked(t *Task, agentKey string) bool {
	if s.llmParks.empty() {
		return false
	}
	sel, err := (&taskLLMRuntime{s: s, taskID: t.ID, agentKey: agentKey}).currentFor(context.Background())
	return err == nil && sel.profileID == 0 && !sel.pooled && s.llmParks.held(sel.healthProfileID, sel.cfg, s.llmHealth)
}

func (e *Engine) llmHeld(t *Task, agentKey string) bool {
	return e.llmParked != nil && e.llmParked(t, agentKey)
}

// llmHoldsPlanning holds a planner round while the planner or the worker cannot
// reach a model: intents nobody can execute only cost planner turns.
func (e *Engine) llmHoldsPlanning(t *Task) bool {
	return e.llmHeld(t, "planner") || e.llmHeld(t, "worker")
}

// modelErrorReruns bounds how often a whole intent is rerun after err, given the
// configured limit. A rerun costs a full pass over the conversation, so only
// failures that can pass on their own get one.
//
// chained is true when the task runs on its own profile chain. Those reruns feed
// the failure streak that advances the chain (noteLLMCallFailure): one rejection
// must not bench a profile for good, three do. They keep the configured limit,
// and rejected calls among them are not metered. Errors of an exhausted pool
// carry only the last member's failure, which says nothing about the others, and
// keep the limit as well.
func modelErrorReruns(reason harness.TerminalReason, err error, limit int, chained bool) int {
	if !retryableWorkerModelError(reason, err) {
		return 0
	}
	if chained || errors.Is(err, llmpool.ErrExhausted) {
		return limit
	}
	switch llmpolicy.Classify(err) {
	case llmpolicy.ClassAuth, llmpolicy.ClassQuota, llmpolicy.ClassModelNotFound,
		llmpolicy.ClassContextOverflow, llmpolicy.ClassContentRefusal:
		return 0
	case llmpolicy.ClassUnknown:
		return min(limit, 1)
	}
	return limit
}
