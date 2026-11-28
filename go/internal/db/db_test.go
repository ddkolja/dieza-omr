package db_test

import (
	"context"
	"testing"

	"dieza-omr/internal/dbtest"
)

func TestDequeueAndCompleteRun(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()

	account := dbtest.Account(t, d, 9301)
	scoreID := dbtest.Score(t, d, account.ID, "queue-test", "/tmp/queue-test.pdf")
	queued, err := d.EnqueueRun(ctx, scoreID, []int{1}, "engine-version-test", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Status != "queued" || queued.ScoreID != scoreID {
		t.Fatalf("unexpected queued run: %+v", queued)
	}

	got, err := d.DequeueRun(ctx, "worker-test")
	if err != nil {
		t.Fatalf("dequeue: %v", err)
	}
	if got.ID != queued.ID || got.Status != "running" {
		t.Fatalf("dequeued wrong run: %+v", got)
	}
	if got.LockedBy == nil || *got.LockedBy != "worker-test" || got.StartedAt == nil {
		t.Fatalf("run not locked by worker: %+v", got)
	}

	// Очередь пуста: вторая задача того же запуска не выдаётся.
	if _, err := d.DequeueRun(ctx, "worker-test"); err == nil {
		t.Fatal("empty queue must return an error")
	}

	msg := "stopped by test"
	if err := d.CompleteRun(ctx, got.ID, "error", &msg); err != nil {
		t.Fatal(err)
	}
	var status string
	var stored *string
	var lockedBy *string
	if err := d.Pool().QueryRow(ctx,
		`SELECT status, error, locked_by FROM run WHERE id = $1`, got.ID).Scan(&status, &stored, &lockedBy); err != nil {
		t.Fatal(err)
	}
	if status != "error" || stored == nil || *stored != msg || lockedBy != nil {
		t.Fatalf("run not completed: status=%q error=%v locked_by=%v", status, stored, lockedBy)
	}
}
