package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// --- pure boundary test (no database) ------------------------------------

func TestStrikeAllowsResurrect(t *testing.T) {
	for strikes, want := range map[int]bool{0: true, 1: true, 2: false, 3: false} {
		if got := strikeAllowsResurrect(strikes); got != want {
			t.Fatalf("strikeAllowsResurrect(%d)=%v, want %v (threshold=%d)", strikes, got, want, lessonStrikeThreshold)
		}
	}
}

// --- DB integration tests (skip when postgres is unavailable) -------------

func lessonStrikeCount(t *testing.T, d *DB, id int64) int {
	t.Helper()
	var n int
	if err := d.QueryRow(`SELECT strike_count FROM rsi_lessons WHERE id=$1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// snapshotCandidateIDs returns every currently-live candidate id. The prune
// tests use it to restore any row they retire, so a global prune never leaves a
// shared dev database altered.
func snapshotCandidateIDs(t *testing.T, d *DB) []int64 {
	t.Helper()
	rows, err := d.Query(`SELECT id FROM rsi_lessons WHERE status='candidate'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

func restoreCandidates(t *testing.T, d *DB, ids []int64) {
	t.Helper()
	if len(ids) == 0 {
		return
	}
	if _, err := d.Exec(`UPDATE rsi_lessons SET status='candidate'
		WHERE id = ANY($1::bigint[]) AND status='retired'`, ids); err != nil {
		t.Fatalf("restore candidates: %v", err)
	}
}

// Strike eviction: a lesson falsified lessonStrikeThreshold times is no longer
// resurrected on fresh evidence. A single reversal still resurrects.
func TestStrikeEvictionAfterRepeatedFalsification(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()

	stamp := time.Now().UnixNano()
	task, err := d.CreateTask(fmt.Sprintf("strike task %d", stamp), "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })

	cue := fmt.Sprintf("xss-strike-%d", stamp)
	label := fmt.Sprintf("reflected in search %d", stamp)
	var fid int64
	if err := d.QueryRow(`
		INSERT INTO findings(task_id,vulnclass,name,summary,severity,status)
		VALUES ($1,$2,'Reflected XSS',$3,'high','confirmed')
		RETURNING id`, task.ID, cue, label).Scan(&fid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM findings WHERE id=$1`, fid) })

	if _, err := d.ExtractLessonsForTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	pos := findLessonByAction(t, d, task.ID, "positive", "Confirmed", label)
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM rsi_lessons WHERE id=$1`, pos.ID) })
	if n := lessonStrikeCount(t, d, pos.ID); n != 0 {
		t.Fatalf("fresh lesson strike_count=%d, want 0", n)
	}

	// Strike 1: falsify.
	if _, _, _, err := d.SetFindingStatusWithNotify(ctx, fid, FindingFalsePositive); err != nil {
		t.Fatal(err)
	}
	if status, _ := lessonStatusSupport(t, d, pos.ID); status != "retired" {
		t.Fatalf("after 1st falsification status=%s, want retired", status)
	}
	if n := lessonStrikeCount(t, d, pos.ID); n != 1 {
		t.Fatalf("after 1st falsification strike_count=%d, want 1", n)
	}

	// Below threshold: re-confirming resurrects.
	if _, _, _, err := d.SetFindingStatusWithNotify(ctx, fid, FindingConfirmed); err != nil {
		t.Fatal(err)
	}
	if status, _ := lessonStatusSupport(t, d, pos.ID); status != "candidate" {
		t.Fatalf("1 strike should resurrect, status=%s", status)
	}
	if n := lessonStrikeCount(t, d, pos.ID); n != 1 {
		t.Fatalf("resurrect must not change strike_count, got %d want 1", n)
	}

	// Strike 2: falsify again -> reaches threshold.
	if _, _, _, err := d.SetFindingStatusWithNotify(ctx, fid, FindingFalsePositive); err != nil {
		t.Fatal(err)
	}
	if n := lessonStrikeCount(t, d, pos.ID); n != 2 {
		t.Fatalf("after 2nd falsification strike_count=%d, want 2", n)
	}

	// At threshold: re-confirming must NOT resurrect; the lesson stays benched.
	if _, _, _, err := d.SetFindingStatusWithNotify(ctx, fid, FindingConfirmed); err != nil {
		t.Fatal(err)
	}
	if status, _ := lessonStatusSupport(t, d, pos.ID); status != "retired" {
		t.Fatalf("2 strikes must stay benched, status=%s", status)
	}
}

func insertCandidateLesson(t *testing.T, d *DB, stamp int64, i int) int64 {
	t.Helper()
	key := fmt.Sprintf("prune-test-%d-%d", stamp, i)
	cue := fmt.Sprintf("prune cue %d", i)
	action := fmt.Sprintf("prune action %d-%d", stamp, i)
	var id int64
	if err := d.QueryRow(`
		INSERT INTO rsi_lessons(dedupe_key,kind,cue,action,status)
		VALUES($1,'positive',$2,$3,'candidate') RETURNING id`, key, cue, action).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// LRU cap: a MaxCandidates at/above the live count evicts nothing; below it, the
// overflow count is retired. Non-destructive: every candidate retired by the
// pass is restored, so the shared store is unchanged afterwards.
func TestPruneLessonsLRUCap(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()

	stamp := time.Now().UnixNano()
	before := snapshotCandidateIDs(t, d)
	var mine []int64
	for i := 0; i < 5; i++ {
		mine = append(mine, insertCandidateLesson(t, d, stamp, i))
	}
	t.Cleanup(func() {
		cleanupExec(t, d, `DELETE FROM rsi_lessons WHERE id = ANY($1::bigint[])`, mine)
	})

	total := len(before) + len(mine)

	// At capacity: no eviction.
	stats, err := d.PruneLessons(ctx, PruneOptions{MaxCandidates: total})
	if err != nil {
		t.Fatal(err)
	}
	if stats.LRURetired != 0 {
		t.Fatalf("cap at capacity evicted %d, want 0", stats.LRURetired)
	}

	// Below capacity: exactly the overflow is retired (which rows is global, so
	// assert the count, then restore).
	overflow := 3
	stats, err = d.PruneLessons(ctx, PruneOptions{MaxCandidates: total - overflow})
	if err != nil {
		t.Fatal(err)
	}
	restoreCandidates(t, d, append(append([]int64{}, before...), mine...))
	if stats.LRURetired != overflow {
		t.Fatalf("LRU retired %d, want overflow %d", stats.LRURetired, overflow)
	}

	// Disabled cap is a no-op.
	stats, err = d.PruneLessons(ctx, PruneOptions{MaxCandidates: 0})
	if err != nil {
		t.Fatal(err)
	}
	if stats.LRURetired != 0 {
		t.Fatalf("disabled cap retired %d, want 0", stats.LRURetired)
	}
}

// TTL: a candidate neither updated nor shown within TTLDays is retired; a fresh
// one is not. Non-destructive via snapshot restore.
func TestPruneLessonsTTL(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()

	stamp := time.Now().UnixNano()
	before := snapshotCandidateIDs(t, d)

	oldID := insertCandidateLesson(t, d, stamp, 1)
	freshID := insertCandidateLesson(t, d, stamp, 2)
	t.Cleanup(func() {
		cleanupExec(t, d, `DELETE FROM rsi_lessons WHERE id = ANY($1::bigint[])`, []int64{oldID, freshID})
	})
	// Backdate the old one well past the TTL.
	if _, err := d.Exec(`UPDATE rsi_lessons SET updated_at = now() - interval '200 days' WHERE id=$1`, oldID); err != nil {
		t.Fatal(err)
	}

	stats, err := d.PruneLessons(ctx, PruneOptions{TTLDays: 90})
	if err != nil {
		t.Fatal(err)
	}

	// Assert on the post-prune state BEFORE restoring anything.
	if stats.TTLRetired < 1 {
		t.Fatalf("TTL retired %d, want >= 1 (the backdated lesson)", stats.TTLRetired)
	}
	if status, _ := lessonStatusSupport(t, d, oldID); status != "retired" {
		t.Fatalf("backdated lesson status=%s, want retired", status)
	}
	if status, _ := lessonStatusSupport(t, d, freshID); status != "candidate" {
		t.Fatalf("fresh lesson status=%s, want candidate (TTL must not touch it)", status)
	}

	// Restore any genuinely-stale rows the global pass retired (including ours).
	restoreCandidates(t, d, append(append([]int64{}, before...), oldID))
}
