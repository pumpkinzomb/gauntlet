package server

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// rsiLessonsMode reads the shadow-mode switch:
//
//	off (default)  no selection, no logging, no prompt change
//	shadow         select lessons and log what would have been shown
//	inject         select, log, and append the block to planner/worker prompts
//
// The flag is read per task-bundle build, so changing it needs a new task or a
// task-agent invalidation, not a restart.
func rsiLessonsMode() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ARTEX_RSI_LESSONS"))) {
	case "shadow":
		return "shadow"
	case "inject":
		return "inject"
	default:
		return "off"
	}
}

// lessonPruneOptionsFromEnv reads the bounded-self-pruning switch. Pruning is
// OFF by default (consistent with ARTEX_RSI_LESSONS and the distiller profile):
// it runs only when ARTEX_RSI_LESSON_PRUNE is a truthy value. The TTL and cap are
// read from ARTEX_RSI_LESSON_TTL_DAYS / ARTEX_RSI_LESSON_MAX, each falling back
// to its conservative default on an unset or invalid value, so a typo can never
// prune more aggressively than intended. Returns ok=false when pruning is off.
func lessonPruneOptionsFromEnv() (db.PruneOptions, bool) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ARTEX_RSI_LESSON_PRUNE"))) {
	case "on", "1", "true", "yes":
	default:
		return db.PruneOptions{}, false
	}
	opts := db.PruneOptions{
		TTLDays:       db.LessonPruneDefaultTTLDays,
		MaxCandidates: db.LessonPruneDefaultMaxCandidates,
	}
	if raw := strings.TrimSpace(os.Getenv("ARTEX_RSI_LESSON_TTL_DAYS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			opts.TTLDays = n
		}
	}
	if raw := strings.TrimSpace(os.Getenv("ARTEX_RSI_LESSON_MAX")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			opts.MaxCandidates = n
		}
	}
	return opts, true
}

// wireTaskLessons selects the lessons visible to a task and, in inject mode,
// attaches the rendered block to the planner and worker. The block is
// code-owned: it is appended after the rendered prompt and cannot be removed
// by editing the prompt in the UI. Usage is logged in both modes so a later
// comparison can tell which tasks saw which lessons.
func (s *Server) wireTaskLessons(t *Task, wk *agent.Worker, pl *agent.Planner) {
	mode := rsiLessonsMode()
	if mode == "off" || t == nil {
		return
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil {
		return
	}
	// Start context: the task goal and description are all that is known before
	// recon, so the initial selection is relevance-ranked against them (thin for
	// black-box tasks, strong for described engagements).
	startCtx := t.Goal + "\n" + t.Description
	lessons, err := s.m.PG().TaskLessonsForContext(context.Background(), taskID, 8, startCtx)
	if err != nil {
		log.Printf("[rsi] lesson selection failed for task %s: %v", t.ID, err)
		return
	}
	block, ids := db.RenderLessons(lessons, 1800)
	if block == "" {
		return
	}
	if mode == "inject" {
		wk.SetLessonsBlock(block)
		pl.SetLessonsBlock(block)
		// Dynamic relevance: re-select each planning round against the planner's
		// current context (goal + discovered overview). As the task fingerprints
		// the target, lessons matching that technology are promoted. Logging is
		// deduped so the usage log records a row only when the selected set
		// actually changes.
		var mu sync.Mutex
		lastKey := lessonIDKey(ids)
		pl.SetLessonsProvider(func(tid int64, cctx string) string {
			ls, e := s.m.PG().TaskLessonsForContext(context.Background(), tid, 8, cctx)
			if e != nil || len(ls) == 0 {
				return ""
			}
			blk, bids := db.RenderLessons(ls, 1800)
			if blk == "" {
				return ""
			}
			mu.Lock()
			key := lessonIDKey(bids)
			changed := key != lastKey
			lastKey = key
			mu.Unlock()
			if changed {
				if err := s.m.PG().LogLessonUsage(context.Background(), tid, bids, mode); err != nil {
					log.Printf("[rsi] lesson usage log failed for task %d: %v", tid, err)
				}
			}
			return blk
		})
	}
	if err := s.m.PG().LogLessonUsage(context.Background(), taskID, ids, mode); err != nil {
		log.Printf("[rsi] lesson usage log failed for task %s: %v", t.ID, err)
	}
}

// lessonIDKey is a stable string key for a selected lesson-id set, used to
// dedupe per-round usage logging: identical selections map to the same key.
func lessonIDKey(ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	var b strings.Builder
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(id, 10))
	}
	return b.String()
}

// taskLessons returns the lessons visible to one task plus the rendered block.
// Read-only: it never extracts.
func (s *Server) taskLessons(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	lessons, err := s.m.PG().TaskLessons(r.Context(), id, 50)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "task not found")
		return
	}
	if err != nil {
		log.Printf("[rsi] lesson list failed for task %d: %v", id, err)
		writeErr(w, 500, "lesson query failed")
		return
	}
	block, _ := db.RenderLessons(lessons, 1800)
	writeJSON(w, 200, map[string]any{
		"mode":    rsiLessonsMode(),
		"lessons": lessons,
		"block":   block,
		"count":   len(lessons),
	})
}

// allLessons returns the whole live lesson library for the global lessons view.
// Read-only and unscoped: it never extracts and applies no company gate, so it
// is an operator overview, not a prompt selection. An optional ?kind= filters to
// positive, negative or caution; ?limit caps the rows (default 200, max 500).
func (s *Server) allLessons(w http.ResponseWriter, r *http.Request) {
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			offset = n
		}
	}
	lessons, total, err := s.m.PG().AllLessons(r.Context(), kind, q, offset, limit)
	if err != nil {
		if strings.HasPrefix(err.Error(), "unknown lesson kind") {
			writeErr(w, 400, "invalid kind")
			return
		}
		log.Printf("[rsi] lesson library read failed: %v", err)
		writeErr(w, 500, "lesson query failed")
		return
	}
	writeJSON(w, 200, map[string]any{
		"mode":    rsiLessonsMode(),
		"lessons": lessons,
		"count":   len(lessons),
		"total":   total,
		"offset":  offset,
		"limit":   limit,
	})
}

// extractTaskLessons derives candidate lessons from one task's findings and
// retests. It is idempotent; call it after the task closes (the manager does
// this automatically on terminal status) or manually for a backfill.
func (s *Server) extractTaskLessons(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	n, err := s.m.PG().ExtractLessonsForTask(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "task not found")
		return
	}
	if err != nil {
		log.Printf("[rsi] lesson extraction failed for task %d: %v", id, err)
		writeErr(w, 500, "lesson extraction failed")
		return
	}
	writeJSON(w, 200, map[string]any{"extracted": n})
}
