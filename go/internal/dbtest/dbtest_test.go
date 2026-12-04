package dbtest_test

import (
	"context"
	"os"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestOpenCreatesMigratedSchemaAndDropsIt(t *testing.T) {
	raw := os.Getenv("OMR_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set OMR_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	ctx := context.Background()
	var schema string
	t.Run("session", func(t *testing.T) {
		d := dbtest.Open(t)
		var err error
		schema, err = db.Scalar[string](ctx, d, `SELECT current_schema() AS v`)
		if err != nil || schema == "" {
			t.Fatalf("current_schema: %q, %v", schema, err)
		}
		for _, table := range []string{"account", "score", "run", "promo_code", "entitlement", "edit"} {
			ok, err := db.Scalar[bool](ctx, d, `SELECT to_regclass(#{t}) IS NOT NULL AS v`, db.P("t", table))
			if err != nil || !ok {
				t.Errorf("table %s missing after schema.sql (err=%v)", table, err)
			}
		}
		acc := dbtest.Account(t, d, 7001)
		if sid := dbtest.Score(t, d, acc.ID, "t", "src/a.pdf"); sid == "" {
			t.Error("Score fixture returned empty id")
		}
	})

	admin, err := db.Connect(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	exists, err := db.Scalar[bool](ctx, admin, `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = #{s}) AS v`, db.P("s", schema))
	if err != nil || exists {
		t.Fatalf("test schema %s must be dropped after the test (exists=%v err=%v)", schema, exists, err)
	}
}
