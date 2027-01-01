package db

import (
	"context"
	"testing"
)

// fakeFlag is a non-secret stand-in used everywhere a flag value would appear in
// a test. A real flag value is NEVER committed.
const fakeFlag = "FAKEFLAG-TEST-0123456789"

func TestTaskOutputContainsSecret(t *testing.T) {
	d, _, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()

	task, err := d.CreateTask("flag match", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Empty needle never matches.
	if hit, err := d.TaskOutputContainsSecret(ctx, task.ID, task.ExplorationID, ""); err != nil || hit {
		t.Fatalf("empty needle: hit=%v err=%v", hit, err)
	}
	// Absent before any output is stored.
	if hit, err := d.TaskOutputContainsSecret(ctx, task.ID, task.ExplorationID, fakeFlag); err != nil || hit {
		t.Fatalf("expected miss before output, got hit=%v err=%v", hit, err)
	}

	// Activity detail (planner/mainagent rows have node_id NULL).
	if _, err := d.Exec(`INSERT INTO activity (exploration_id, worker, kind, summary, detail)
		VALUES ($1, 'mainagent', 'log', 'captured the token', $2)`,
		task.ExplorationID, "here it is: "+fakeFlag+" done"); err != nil {
		t.Fatal(err)
	}
	if hit, err := d.TaskOutputContainsSecret(ctx, task.ID, task.ExplorationID, fakeFlag); err != nil || !hit {
		t.Fatalf("expected hit on activity detail, got hit=%v err=%v", hit, err)
	}

	// Case sensitivity: a lowercased needle must NOT match the stored value.
	if hit, err := d.TaskOutputContainsSecret(ctx, task.ID, task.ExplorationID, "fakeflag-test-0123456789"); err != nil || hit {
		t.Fatalf("expected case-sensitive miss, got hit=%v err=%v", hit, err)
	}

	// A different task's exploration must not see this task's output.
	other, err := d.CreateTask("other", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := d.TaskOutputContainsSecret(ctx, other.ID, other.ExplorationID, fakeFlag); err != nil || hit {
		t.Fatalf("expected isolation across tasks, got hit=%v err=%v", hit, err)
	}

	// Findings path (scoped by task_id): evidence carries the value.
	if _, err := d.AddFinding(other.ID, 0, "idor", "name", "high", "summary", "proof: "+fakeFlag, "worker", nil); err != nil {
		t.Fatal(err)
	}
	if hit, err := d.TaskOutputContainsSecret(ctx, other.ID, other.ExplorationID, fakeFlag); err != nil || !hit {
		t.Fatalf("expected hit on finding evidence, got hit=%v err=%v", hit, err)
	}

	// Exploration-node payload path.
	node, err := d.CreateTask("node", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO exploration_nodes (exploration_id, kind, state, payload)
		VALUES ($1, 'fact', 'confirmed', $2::jsonb)`,
		node.ExplorationID, `{"note":"`+fakeFlag+`"}`); err != nil {
		t.Fatal(err)
	}
	if hit, err := d.TaskOutputContainsSecret(ctx, node.ID, node.ExplorationID, fakeFlag); err != nil || !hit {
		t.Fatalf("expected hit on node payload, got hit=%v err=%v", hit, err)
	}
}
