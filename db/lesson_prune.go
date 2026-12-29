package db

import "context"

// Bounded self-pruning for the RSI lesson store.
//
// The store grows every time a new task confirms or falsifies something. Without
// a bound the injection pool keeps widening and the relevance ranker has more
// stale candidates to sift. PruneLessons bounds it three ways, all of which only
// ever flip a CANDIDATE lesson to 'retired' via the SAME retire path the rest of
// the subsystem uses — no row is deleted, evidence is preserved, and a pruned
// lesson can be resurrected later (subject to the strike gate), so pruning is
// non-destructive and auditable:
//
//   - TTL: a candidate that has not been updated or shown for TTLDays is stale.
//   - LRU cap: when live candidates exceed MaxCandidates, the least recently used
//     / least supported overflow is retired, keeping the most useful MaxCandidates.
//   - Strike (handled in upsertLessonQ / retireLessonsIfEmptyQ, not here): a
//     lesson falsified lessonStrikeThreshold times is never resurrected.
//
// Adopted lessons are operator-owned and exempt from TTL and LRU; retired lessons
// are already out. TTL and LRU do NOT add a strike: they are capacity/age
// eviction, not falsification, so an evicted-but-correct lesson can come straight
// back on new evidence.
//
// Everything here is best-effort and fail-safe: callers log and swallow errors,
// and pruning is independent of (and cannot block) extraction, distillation, or
// injection.

// PruneOptions configures one PruneLessons pass. A non-positive field disables
// that mechanism, so a caller can run TTL-only or LRU-only.
type PruneOptions struct {
	// TTLDays retires candidate lessons neither updated nor shown within this
	// many days. <= 0 disables the TTL sweep.
	TTLDays int
	// MaxCandidates caps the number of live candidate lessons; the least
	// recently used / least supported overflow is retired. <= 0 disables the cap.
	MaxCandidates int
}

// PruneStats reports what a PruneLessons pass retired.
type PruneStats struct {
	TTLRetired int
	LRURetired int
}

// PruneLessons applies the configured TTL and LRU bounds and returns how many
// candidate lessons each retired. It never touches adopted or already-retired
// lessons and never deletes a row or its evidence. On the first error it returns
// the stats gathered so far and that error; a partial prune is harmless.
func (d *DB) PruneLessons(ctx context.Context, opts PruneOptions) (PruneStats, error) {
	var stats PruneStats

	if opts.TTLDays > 0 {
		// Stale = not updated for TTLDays AND not shown (shadow or inject) within
		// TTLDays. A lesson in active use keeps its place regardless of age.
		res, err := d.ExecContext(ctx, `
			UPDATE rsi_lessons l
			SET status='retired', updated_at=now()
			WHERE l.status='candidate'
			  AND l.updated_at < now() - make_interval(days => $1)
			  AND NOT EXISTS (
			      SELECT 1 FROM rsi_lesson_usage u
			      WHERE u.lesson_id=l.id
			        AND u.shown_at >= now() - make_interval(days => $1)
			  )`, opts.TTLDays)
		if err != nil {
			return stats, err
		}
		if n, err := res.RowsAffected(); err == nil {
			stats.TTLRetired = int(n)
		}
	}

	if opts.MaxCandidates > 0 {
		// Rank live candidates best-first: most recently shown, then most
		// supported, then most recently updated. Keep the top MaxCandidates and
		// retire the rest. NULLS LAST pushes never-shown lessons toward eviction.
		res, err := d.ExecContext(ctx, `
			WITH ranked AS (
			    SELECT l.id,
			           row_number() OVER (
			               ORDER BY (
			                   SELECT max(u.shown_at) FROM rsi_lesson_usage u
			                   WHERE u.lesson_id=l.id
			               ) DESC NULLS LAST,
			               (
			                   SELECT count(*) FROM rsi_lesson_evidence e
			                   WHERE e.lesson_id=l.id AND e.withdrawn_at IS NULL
			               ) DESC,
			               l.updated_at DESC, l.id DESC
			           ) AS rn
			    FROM rsi_lessons l
			    WHERE l.status='candidate'
			)
			UPDATE rsi_lessons l
			SET status='retired', updated_at=now()
			FROM ranked r
			WHERE l.id=r.id AND r.rn > $1`, opts.MaxCandidates)
		if err != nil {
			return stats, err
		}
		if n, err := res.RowsAffected(); err == nil {
			stats.LRURetired = int(n)
		}
	}

	return stats, nil
}
