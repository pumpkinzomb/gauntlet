package db

import (
	"context"
	"fmt"
	"testing"
)

func sharedBrowserActivity(t *testing.T, d *DB, explorationID int64) string {
	t.Helper()
	var got string
	if err := d.QueryRow(`SELECT COALESCE(jsonb_agg(metadata ORDER BY id), '[]')::text
		FROM activity WHERE exploration_id=$1 AND kind='shared_browser_changed'`, explorationID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

// The shared-browser opt-in is off by default, is stored at creation and by a
// patch, and records one activity per real switch. Turbo and the gate stay.
func TestTaskSharedBrowserOptIn(t *testing.T) {
	d, err := Open(scratchDSN(t, "task_shared_browser"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	check := func(id int64, want bool) {
		t.Helper()
		if on, err := d.TaskSharedBrowser(ctx, id); err != nil || on != want {
			t.Fatalf("TaskSharedBrowser(%d) = %v, %v; want %v", id, on, err, want)
		}
		if stored, err := d.GetTask(id); err != nil || stored == nil || stored.SharedBrowser != want {
			t.Fatalf("stored task %+v, %v; want shared_browser %v", stored, err, want)
		}
	}

	plain, err := d.CreateTaskWithOptions("shared browser default", "goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	check(plain.ID, false)
	gateBefore := gateColumns(t, d, plain.ID)

	on, off, name := true, false, "renamed"
	for _, step := range []struct {
		patch TaskPatch
		want  bool
	}{
		{TaskPatch{SharedBrowser: &on, ChangedBy: "alice", ClientIP: "192.0.2.5"}, true},
		{TaskPatch{SharedBrowser: &on, ChangedBy: "alice", ClientIP: "192.0.2.5"}, true},
		{TaskPatch{Name: &name}, true},
		{TaskPatch{SharedBrowser: &off, ChangedBy: "bob", ClientIP: "192.0.2.6"}, false},
	} {
		task, err := d.UpdateTask(plain.ID, step.patch)
		if err != nil || task == nil || task.SharedBrowser != step.want {
			t.Fatalf("patch %+v: %+v, %v; want shared_browser %v", step.patch, task, err, step.want)
		}
		check(plain.ID, step.want)
	}
	want := normJSON(t, d, fmt.Sprintf(`[
		{"task_id":%[1]d,"changed_by":"alice","client_ip":"192.0.2.5","before":false,"after":true},
		{"task_id":%[1]d,"changed_by":"bob","client_ip":"192.0.2.6","before":true,"after":false}
	]`, plain.ID))
	if got := sharedBrowserActivity(t, d, plain.ExplorationID); got != want {
		t.Fatalf("activity = %s, want %s", got, want)
	}
	if after := gateColumns(t, d, plain.ID); after != gateBefore {
		t.Fatalf("gate and turbo columns = %s, want %s", after, gateBefore)
	}
	if got := turboActivity(t, d, plain.ExplorationID); got != "[]" {
		t.Fatalf("turbo activity = %s, want none", got)
	}

	created, err := d.CreateTaskWithOptions("shared browser at creation", "goal",
		TaskCreateOptions{SharedBrowser: true, TurboChangedBy: "carol", TurboClientIP: "192.0.2.7"})
	if err != nil || !created.SharedBrowser {
		t.Fatalf("created %+v, %v", created, err)
	}
	check(created.ID, true)
	want = normJSON(t, d, fmt.Sprintf(`[{"task_id":%d,"changed_by":"carol","client_ip":"192.0.2.7","before":false,"after":true}]`, created.ID))
	if got := sharedBrowserActivity(t, d, created.ExplorationID); got != want {
		t.Fatalf("creation activity = %s, want %s", got, want)
	}

	if err := d.DeleteTask(created.ID); err != nil {
		t.Fatal(err)
	}
	if on, err := d.TaskSharedBrowser(ctx, created.ID); err != nil || on {
		t.Fatalf("deleted task: %v, %v; want off", on, err)
	}
}
