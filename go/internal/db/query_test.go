package db_test

import (
	"context"
	"errors"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

type scratchRow struct {
	ID    int64   `column:"id"`
	Label *string `column:"label"`
}

func scratch(t *testing.T) *db.DB {
	t.Helper()
	d := dbtest.Open(t)
	if _, err := d.Exec(context.Background(), `CREATE TABLE scratch (id serial PRIMARY KEY, label text UNIQUE)`); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestExecRowsAffected(t *testing.T) {
	d := scratch(t)
	ctx := context.Background()
	n, err := d.Exec(ctx, `INSERT INTO scratch (label) VALUES (#{l}) ON CONFLICT DO NOTHING`, db.P("l", "a"))
	if err != nil || n != 1 {
		t.Fatalf("first insert: n=%d err=%v", n, err)
	}
	n, err = d.Exec(ctx, `INSERT INTO scratch (label) VALUES (#{l}) ON CONFLICT DO NOTHING`, db.P("l", "a"))
	if err != nil || n != 0 {
		t.Fatalf("conflicting insert must affect 0 rows: n=%d err=%v", n, err)
	}
	n, err = d.Exec(ctx, `UPDATE scratch SET label = label`)
	if err != nil || n != 1 {
		t.Fatalf("update: n=%d err=%v", n, err)
	}
}

func TestNullParams(t *testing.T) {
	d := scratch(t)
	ctx := context.Background()
	var s *string
	rows, err := db.Query[scratchRow](ctx, d, `INSERT INTO scratch (label) VALUES (#{l}) RETURNING id, label`, db.P("l", s))
	if err != nil || len(rows) != 1 || rows[0].Label != nil {
		t.Fatalf("typed nil pointer param: rows=%+v err=%v", rows, err)
	}
	rows, err = db.Query[scratchRow](ctx, d, `INSERT INTO scratch (label) VALUES (#{l}) RETURNING id, label`, db.P("l", nil))
	if err != nil || len(rows) != 1 || rows[0].Label != nil {
		t.Fatalf("untyped nil param: rows=%+v err=%v", rows, err)
	}
	v := "x"
	rows, err = db.Query[scratchRow](ctx, d, `INSERT INTO scratch (label) VALUES (#{l}) RETURNING id, label`, db.P("l", &v))
	if err != nil || len(rows) != 1 || rows[0].Label == nil || *rows[0].Label != "x" {
		t.Fatalf("non-nil pointer param: rows=%+v err=%v", rows, err)
	}
}

func TestInTxCommitAndRollback(t *testing.T) {
	d := scratch(t)
	ctx := context.Background()
	count := func() int {
		n, err := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM scratch`)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	boom := errors.New("boom")
	err := d.InTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO scratch (label) VALUES ('rolled-back') RETURNING id`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) || count() != 0 {
		t.Fatalf("rollback: err=%v count=%d (want boom, 0)", err, count())
	}

	err = d.InTx(ctx, func(tx *db.Tx) error {
		for _, l := range []string{"one", "two"} {
			if n, err := tx.Exec(ctx, `INSERT INTO scratch (label) VALUES (#{l}) RETURNING id`, db.P("l", l)); err != nil || n != 1 {
				return errors.Join(err, errors.New("tx insert must return 1 RETURNING row"))
			}
		}
		return nil
	})
	if err != nil || count() != 2 {
		t.Fatalf("commit: err=%v count=%d (want nil, 2)", err, count())
	}

	// Упавший оператор внутри транзакции откатывает и предыдущие.
	err = d.InTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO scratch (label) VALUES ('three') RETURNING id`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO scratch (label) VALUES ('one') RETURNING id`) // дубликат
		return err
	})
	if err == nil || count() != 2 {
		t.Fatalf("failed statement must roll back: err=%v count=%d (want error, 2)", err, count())
	}
}

func TestInTxPanicRollsBack(t *testing.T) {
	d := scratch(t)
	ctx := context.Background()
	func() {
		defer func() { _ = recover() }()
		_ = d.InTx(ctx, func(tx *db.Tx) error {
			_, _ = tx.Exec(ctx, `INSERT INTO scratch (label) VALUES ('p') RETURNING id`)
			panic("boom")
		})
	}()
	if n, err := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM scratch`); err != nil || n != 0 {
		t.Fatalf("panic must roll back: n=%d err=%v", n, err)
	}
	// Соединение вернулось в пул: транзакция не повисла.
	if _, err := d.Exec(ctx, `INSERT INTO scratch (label) VALUES ('after')`); err != nil {
		t.Fatalf("pool unusable after panic: %v", err)
	}
}

func TestScalarNotFound(t *testing.T) {
	d := scratch(t)
	_, err := db.Scalar[int64](context.Background(), d, `SELECT id AS v FROM scratch WHERE label = #{l}`, db.P("l", "missing"))
	if !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCancelledContext(t *testing.T) {
	d := scratch(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.Exec(ctx, `SELECT 1`); err == nil {
		t.Fatal("cancelled context must fail the query")
	}
}
