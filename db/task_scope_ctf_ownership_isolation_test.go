package db

import (
	"fmt"
	"testing"
	"time"
)

// Two unrelated isolated (task_mode='ctf') tasks that share the SAME scope VALUE
// — the lab/benchmark case where every challenge is scoped to overlapping
// infrastructure (e.g. the same host or root domain) — must not see each other's
// assets. This is the cross-task asset leak the shared-store, value-only
// membership in scopeTargetCTE used to allow (the 194<->191/192/193 leak).
//
// The fix (isolatedOwnershipGuard) adds a task-ownership boundary to VALUE
// matches for ctf tasks only. This test proves both halves:
//   - the leak is closed: task A's named asset does NOT appear in task B's scoped
//     reads, and vice versa, even though A and B share a root_domain scope value;
//   - the two designed exposures are preserved in ctf mode too: an unowned/fresh
//     asset (task_ids '{}') still appears for both, and an asset owned by a direct
//     source task still appears for the task that links it.
//
// A separate goal-mode (non-ctf) task over the same shared value proves the guard
// is inert outside ctf mode: it still sees every value-matching asset, so the
// existing shared-store behavior (and the shared-IP isolation test) is unchanged.
func TestCTFTaskOwnershipIsolatesSharedScopeValue(t *testing.T) {
	d, assets, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	stamp := time.Now().UnixNano()
	sharedRoot := fmt.Sprintf("shared-lab-%d.invalid", stamp)

	// Two unrelated ctf tasks plus a ctf source task linked to A.
	taskA, err := d.CreateTaskWithOptions("ctf task A", "goal", TaskCreateOptions{TaskMode: TaskModeCTF})
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := d.CreateTaskWithOptions("ctf task B", "goal", TaskCreateOptions{TaskMode: TaskModeCTF})
	if err != nil {
		t.Fatal(err)
	}
	sourceTask, err := d.CreateTaskWithOptions("ctf source for A", "goal", TaskCreateOptions{TaskMode: TaskModeCTF})
	if err != nil {
		t.Fatal(err)
	}
	// A goal-mode control over the same shared value: the guard must stay inert.
	goalTask, err := d.CreateTaskWithOptions("goal control", "goal", TaskCreateOptions{TaskMode: TaskModeGoal})
	if err != nil {
		t.Fatal(err)
	}

	type assetSpec struct {
		name    string
		domain  string
		taskIDs string
	}
	specs := []assetSpec{
		{name: "aOwned", domain: "a-only." + sharedRoot, taskIDs: fmt.Sprintf("{%d}", taskA.ID)},
		{name: "bOwned", domain: "b-only." + sharedRoot, taskIDs: fmt.Sprintf("{%d}", taskB.ID)},
		{name: "fresh", domain: "fresh." + sharedRoot, taskIDs: "{}"},
		{name: "srcOwned", domain: "src." + sharedRoot, taskIDs: fmt.Sprintf("{%d}", sourceTask.ID)},
	}
	idByName := map[string]int64{}
	var assetIDs []int64
	for _, s := range specs {
		var id int64
		if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,url,task_ids,last_seen)
			VALUES ('service',$1,$2,$3,$4::bigint[],now()) RETURNING id`,
			s.domain, sharedRoot, "https://"+s.domain+"/", s.taskIDs).Scan(&id); err != nil {
			t.Fatal(err)
		}
		idByName[s.name] = id
		assetIDs = append(assetIDs, id)
	}
	t.Cleanup(func() {
		cleanupExec(t, d, `DELETE FROM assets WHERE id=ANY($1::bigint[])`, assetIDs)
		cleanupExec(t, d, `DELETE FROM tasks WHERE id=ANY($1::bigint[])`,
			[]int64{taskA.ID, taskB.ID, sourceTask.ID, goalTask.ID})
	})

	// Every task is scoped to the SAME root_domain value.
	for _, id := range []int64{taskA.ID, taskB.ID, sourceTask.ID, goalTask.ID} {
		if err := assets.upsertTaskScope(TaskScope{
			TaskID: id, Kind: "root_domain", Domain: sharedRoot, Source: "manual", ApprovedByOperator: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// A links the source task as a direct source.
	if _, err := d.Exec(`INSERT INTO task_relations(task_id, source_task_id) VALUES ($1,$2)`, taskA.ID, sourceTask.ID); err != nil {
		t.Fatal(err)
	}

	scopedIDs := func(taskID int64) map[int64]bool {
		got, err := assets.QueryDSLInScope("", "", taskID, 500, 0)
		if err != nil {
			t.Fatalf("QueryDSLInScope(task %d): %v", taskID, err)
		}
		m := map[int64]bool{}
		for _, a := range got {
			m[a.ID] = true
		}
		return m
	}

	a := scopedIDs(taskA.ID)
	b := scopedIDs(taskB.ID)
	goal := scopedIDs(goalTask.ID)

	// --- leak closed: owned assets do not cross between unrelated ctf tasks ---
	if b[idByName["aOwned"]] {
		t.Fatalf("ctf task A's asset %d leaked into unrelated ctf task B over a shared root_domain", idByName["aOwned"])
	}
	if a[idByName["bOwned"]] {
		t.Fatalf("ctf task B's asset %d leaked into unrelated ctf task A over a shared root_domain", idByName["bOwned"])
	}
	// B must not see A's source-linked asset either (sourceTask is not in B's context).
	if b[idByName["srcOwned"]] {
		t.Fatalf("source-only asset %d leaked into unrelated ctf task B", idByName["srcOwned"])
	}

	// --- each ctf task still sees what it legitimately owns ---
	if !a[idByName["aOwned"]] {
		t.Fatalf("ctf task A missing its own asset %d", idByName["aOwned"])
	}
	if !b[idByName["bOwned"]] {
		t.Fatalf("ctf task B missing its own asset %d", idByName["bOwned"])
	}

	// --- designed exposure (a): direct-source-owned asset still appears for A ---
	if !a[idByName["srcOwned"]] {
		t.Fatalf("ctf task A missing direct-source-owned asset %d (designed source exposure broken)", idByName["srcOwned"])
	}

	// --- designed exposure (b): unowned/fresh asset still appears for both ---
	if !a[idByName["fresh"]] {
		t.Fatalf("ctf task A missing unowned/fresh asset %d (designed empty-task_ids exposure broken)", idByName["fresh"])
	}
	if !b[idByName["fresh"]] {
		t.Fatalf("ctf task B missing unowned/fresh asset %d (designed empty-task_ids exposure broken)", idByName["fresh"])
	}

	// --- guard inert for goal mode: the control still sees every value match ---
	for _, name := range []string{"aOwned", "bOwned", "fresh", "srcOwned"} {
		if !goal[idByName[name]] {
			t.Fatalf("goal-mode control missing value-matching asset %q (%d): ownership guard leaked into non-ctf mode",
				name, idByName[name])
		}
	}

	// GetByIDsInScope must enforce the same boundary: B cannot reach A's asset by id.
	byID, err := assets.GetByIDsInScope(taskB.ID, []int64{idByName["aOwned"], idByName["bOwned"], idByName["fresh"]})
	if err != nil {
		t.Fatal(err)
	}
	gotByID := map[int64]bool{}
	for _, as := range byID {
		gotByID[as.ID] = true
	}
	if gotByID[idByName["aOwned"]] {
		t.Fatalf("GetByIDsInScope let ctf task B reach ctf task A's asset %d by id", idByName["aOwned"])
	}
	if !gotByID[idByName["bOwned"]] || !gotByID[idByName["fresh"]] {
		t.Fatalf("GetByIDsInScope dropped task B's own/fresh assets: %v", gotByID)
	}
}
