package db_test

import (
	"context"
	"strings"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestDequeueUsesPartialIndexExplain(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9851)
	score := dbtest.Score(t, d, acc.ID, "idx", "idx.pdf")

	// Наполняем таблицу run историей done, чтобы планировщик выбирал селективный частичный индекс.
	if _, err := d.Exec(ctx, `
		INSERT INTO run (score_id, status, pages, engine_version, engine)
		SELECT #{score}, 'done', ARRAY[1], 'v1', 'go'
		FROM generate_series(1, 2000)
	`, db.P("score", score)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.EnqueueRun(ctx, score, []int{1}, "v1", "go", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `ANALYZE run`); err != nil {
		t.Fatal(err)
	}

	type planRow struct {
		Plan string `column:"QUERY PLAN"`
	}

	// Проверяем через прямой EXPLAIN (на 2001 строках Postgres сам выбирает частичный индекс).
	rows, err := db.Query[planRow](ctx, d, `EXPLAIN (FORMAT TEXT) SELECT id FROM run WHERE status = 'queued' ORDER BY queued_at LIMIT 1 FOR UPDATE SKIP LOCKED`)
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for _, r := range rows {
		plan.WriteString(r.Plan)
		plan.WriteByte('\n')
	}
	if !strings.Contains(plan.String(), "run_queue") {
		t.Fatalf("dequeue query plan did not use partial index run_queue:\n%s", plan.String())
	}

	reclaimRows, err := db.Query[planRow](ctx, d, `EXPLAIN (FORMAT TEXT) SELECT id FROM run WHERE status = 'running' AND (locked_at IS NULL OR locked_at < now() - make_interval(mins => 30)) FOR UPDATE SKIP LOCKED`)
	if err != nil {
		t.Fatal(err)
	}
	plan.Reset()
	for _, r := range reclaimRows {
		plan.WriteString(r.Plan)
		plan.WriteByte('\n')
	}
	if !strings.Contains(plan.String(), "run_running_locked_at_idx") {
		t.Fatalf("reclaim query plan did not use partial index run_running_locked_at_idx:\n%s", plan.String())
	}
}

func TestSchemaOrphansAndComments(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()

	// 1. Чистая схема без сирот.
	orphans, err := d.FindSchemaOrphans(ctx)
	if err != nil {
		t.Fatalf("FindSchemaOrphans: %v", err)
	}
	if len(orphans) != 0 {
		t.Fatalf("expected 0 orphans on clean schema, got %+v", orphans)
	}

	// 2. Валидные записи не считаются сиротами.
	acc := dbtest.Account(t, d, 9861)
	scoreID := dbtest.Score(t, d, acc.ID, "ok", "ok.pdf")
	run, err := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Audit(ctx, acc.ID, "upload", "score", scoreID, map[string]any{"ok": true}); err != nil {
		t.Fatal(err)
	}
	if err := d.Audit(ctx, acc.ID, "start", "run", itoa64(run.ID), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO promo_code (code, days) VALUES ('VALID', 7)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RedeemPromo(ctx, acc.ID, "VALID"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertStripeSubscription(ctx, acc.ID, "sub_valid", acc.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err := d.GrantEntitlement(ctx, acc.ID, "stripe", "sub_valid", acc.CreatedAt, "stripe"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO appstore_receipt (account_id, original_transaction_id) VALUES (#{a}, 'tx_valid')`, db.P("a", acc.ID)); err != nil {
		t.Fatal(err)
	}
	if err := d.GrantEntitlement(ctx, acc.ID, "appstore", "tx_valid", acc.CreatedAt, "apple"); err != nil {
		t.Fatal(err)
	}

	orphans, err = d.FindSchemaOrphans(ctx)
	if err != nil {
		t.Fatalf("FindSchemaOrphans(valid): %v", err)
	}
	if len(orphans) != 0 {
		t.Fatalf("expected 0 orphans with valid refs, got %+v", orphans)
	}

	// 3. Внедряем сирот в полиморфные и внешние ссылки и проверяем обнаружение.
	if err := d.Audit(ctx, acc.ID, "upload", "score", "missing-score-uuid", nil); err != nil {
		t.Fatal(err)
	}
	if err := d.GrantEntitlement(ctx, acc.ID, "promo", "MISSING_PROMO", acc.CreatedAt, "orphan"); err != nil {
		t.Fatal(err)
	}
	if err := d.GrantEntitlement(ctx, acc.ID, "stripe", "sub_missing", acc.CreatedAt, "orphan"); err != nil {
		t.Fatal(err)
	}
	if err := d.GrantEntitlement(ctx, acc.ID, "appstore", "tx_missing", acc.CreatedAt, "orphan"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO model_set (models) VALUES (ARRAY[999999]::bigint[])`); err != nil {
		t.Fatal(err)
	}

	orphans, err = d.FindSchemaOrphans(ctx)
	if err != nil {
		t.Fatalf("FindSchemaOrphans(dirty): %v", err)
	}
	foundKinds := map[string]bool{}
	for _, o := range orphans {
		foundKinds[o.Kind] = true
	}
	for _, want := range []string{
		"audit_log.target_id(score)",
		"entitlement.external_id(promo)",
		"entitlement.external_id(stripe)",
		"entitlement.external_id(appstore)",
		"model_set.models",
	} {
		if !foundKinds[want] {
			t.Fatalf("expected orphan kind %q, got %+v", want, orphans)
		}
	}

	// 4. Проверяем, что все таблицы/колонки из P1-11 и P2-11 имеют непустые COMMENT в PostgreSQL.
	for _, tbl := range []string{"dataset", "model", "model_set", "eval_result", "correction"} {
		cmt, err := db.Scalar[*string](ctx, d, `SELECT obj_description((current_schema() || '.' || #{tbl})::regclass, 'pg_class') AS v`, db.P("tbl", tbl))
		if err != nil || cmt == nil || strings.TrimSpace(*cmt) == "" {
			t.Fatalf("table %s missing COMMENT ON TABLE (got %v, err=%v)", tbl, cmt, err)
		}
	}
	for _, tc := range []struct{ table, col string }{
		{"run", "model_set_id"},
		{"run_page", "bad_measures"},
		{"audit_log", "target_id"},
		{"edit", "note_id"},
		{"entitlement", "external_id"},
		{"appstore_receipt", "original_transaction_id"},
		{"stripe_subscription", "stripe_subscription_id"},
	} {
		cmt, err := db.Scalar[*string](ctx, d, `
			SELECT col_description((current_schema() || '.' || #{tbl})::regclass, attnum) AS v
			FROM pg_attribute
			WHERE attrelid = (current_schema() || '.' || #{tbl})::regclass AND attname = #{col}
		`, db.P("tbl", tc.table), db.P("col", tc.col))
		if err != nil || cmt == nil || strings.TrimSpace(*cmt) == "" {
			t.Fatalf("column %s.%s missing COMMENT ON COLUMN (got %v, err=%v)", tc.table, tc.col, cmt, err)
		}
	}
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
