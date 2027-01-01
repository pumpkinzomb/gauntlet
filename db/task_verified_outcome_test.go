package db

import (
	"context"
	"testing"
)

func TestVerifiedOutcomeRoundTrip(t *testing.T) {
	d, _, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()

	task, err := d.CreateTask("verified outcome", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	// No verdict by default: found=false, nil error.
	if _, found, err := d.VerifiedOutcome(ctx, task.ID); err != nil || found {
		t.Fatalf("expected no verdict by default, got found=%v err=%v", found, err)
	}

	// Insert.
	if err := d.UpsertVerifiedOutcome(ctx, task.ID, "solved", "flag", "traffic:42"); err != nil {
		t.Fatalf("insert upsert: %v", err)
	}
	vo, found, err := d.VerifiedOutcome(ctx, task.ID)
	if err != nil || !found {
		t.Fatalf("read after insert: found=%v err=%v", found, err)
	}
	if vo.Verdict != "solved" || vo.Verifier != "flag" || vo.EvidenceRef != "traffic:42" {
		t.Fatalf("insert not persisted: %+v", vo)
	}
	if vo.CreatedAt.IsZero() || vo.UpdatedAt.IsZero() {
		t.Fatalf("timestamps not set: %+v", vo)
	}
	created := vo.CreatedAt

	// Update: verdict/verifier/evidence change, created_at preserved, updated_at advances.
	if err := d.UpsertVerifiedOutcome(ctx, task.ID, "unsolved", "oracle", "note"); err != nil {
		t.Fatalf("update upsert: %v", err)
	}
	vo2, _, err := d.VerifiedOutcome(ctx, task.ID)
	if err != nil {
		t.Fatalf("read after update: %v", err)
	}
	if vo2.Verdict != "unsolved" || vo2.Verifier != "oracle" || vo2.EvidenceRef != "note" {
		t.Fatalf("update not persisted: %+v", vo2)
	}
	if !vo2.CreatedAt.Equal(created) {
		t.Fatalf("created_at should be preserved across update: was %v now %v", created, vo2.CreatedAt)
	}
	if vo2.UpdatedAt.Before(created) {
		t.Fatalf("updated_at should not go backwards: %v", vo2.UpdatedAt)
	}

	// All-map contains the task.
	all, err := d.VerifiedOutcomesAll(ctx)
	if err != nil {
		t.Fatalf("all: %v", err)
	}
	if got, ok := all[task.ID]; !ok || got.Verdict != "unsolved" {
		t.Fatalf("all map missing/wrong for task %d: %+v", task.ID, all)
	}
}

func TestVerifiedOutcomeUnknownTaskFK(t *testing.T) {
	d, _, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	// A task id with no row must fail the foreign key, not silently insert.
	err := d.UpsertVerifiedOutcome(context.Background(), 999_000_111, "solved", "flag", "")
	if err == nil {
		t.Fatal("expected FK violation for unknown task, got nil")
	}
}
