package db_test

import (
	"context"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestRunRunningLockedIndexExists(t *testing.T) {
	d := dbtest.Open(t)
	n, err := db.Scalar[int](context.Background(), d,
		`SELECT count(*)::int AS v FROM pg_indexes
		 WHERE schemaname = current_schema() AND indexname = 'run_running_locked_idx'`)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("run_running_locked_idx not found in current schema (count=%d)", n)
	}
}
