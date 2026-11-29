package db_test

import (
	"context"
	"strings"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

// Регрессия на инъекцию: параметры обязаны связываться (#{} -> $n), а не подставляться в текст SQL.
// Покрывает bind-параметры juice на всех уровнях: прямой SQL, транзакции и доменные методы.
var hostileValues = []string{
	`x\', chr(77)); INSERT INTO victim (v) VALUES (chr(80)); --`, // исходная эксплуатация
	`'); INSERT INTO victim (v) VALUES (chr(80)); --`,
	`it's`,
	`a'b'c`,
	`\`,
	`\\`,
	`'\`,
	`\'`,
	`x'; DROP TABLE victim; --`,
	`'' OR 1=1 --`,
	`$$; INSERT INTO victim (v) VALUES (chr(80)); $$`,
	`${table}`,
	`#{m}`,
	`<if test="true">x</if>`,
	`$1`,
	`%_ \ ' "`,
	"line1\nline2\r\n\ttab",
	`юникод ' ударение́ 音符 🎼`,
	`E'\x41'`,
	strings.Repeat("'", 50),
	strings.Repeat(`\'`, 50),
}

func injectionDB(t *testing.T) *db.DB {
	t.Helper()
	d := dbtest.Open(t)
	ctx := context.Background()
	if _, err := d.Exec(ctx, `CREATE TABLE victim (v text)`); err != nil {
		t.Fatal(err)
	}
	return d
}

func victimRows(t *testing.T, d *db.DB) int {
	t.Helper()
	n, err := db.Scalar[int](context.Background(), d, `SELECT count(*) AS v FROM victim`)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStringParamsAreBoundNotInterpolated(t *testing.T) {
	d := injectionDB(t)
	ctx := context.Background()
	type row struct {
		V string `column:"v"`
	}
	for _, payload := range hostileValues {
		if _, err := d.Exec(ctx, `INSERT INTO support_message (contact, message) VALUES (#{c}, #{m})`, db.P("c", payload), db.P("m", payload)); err != nil {
			t.Fatalf("insert %q: %v", payload, err)
		}
		got, err := db.Query[row](ctx, d, `SELECT message AS v FROM support_message WHERE contact = #{c}`, db.P("c", payload))
		if err != nil || len(got) != 1 || got[0].V != payload {
			t.Fatalf("round trip of %q: %+v, %v", payload, got, err)
		}
		if _, err := d.Exec(ctx, `DELETE FROM support_message`); err != nil {
			t.Fatal(err)
		}
	}
	if n := victimRows(t, d); n != 0 {
		t.Fatalf("SQL injection: %d rows written to victim", n)
	}
	if _, err := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM victim`); err != nil {
		t.Fatalf("victim table must still exist: %v", err)
	}
}

func TestInjectionThroughTransactionAndLike(t *testing.T) {
	d := injectionDB(t)
	ctx := context.Background()
	payload := hostileValues[1] // без обратной косой: в шаблоне LIKE она экранирующий символ
	err := d.InTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO support_message (contact, message) VALUES (#{c}, 'm') RETURNING id`, db.P("c", payload)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	n, err := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM support_message WHERE contact LIKE #{p}`, db.P("p", "%"+payload+"%"))
	if err != nil || n != 1 {
		t.Fatalf("LIKE with hostile value: n=%d err=%v", n, err)
	}
	if victimRows(t, d) != 0 {
		t.Fatal("SQL injection through transaction path")
	}
}

func TestInjectionThroughDomainMethods(t *testing.T) {
	d := injectionDB(t)
	ctx := context.Background()
	payload := hostileValues[0]

	acc, err := d.CreateAccount(ctx, 9801, payload)
	if err != nil || acc.DisplayName == nil || *acc.DisplayName != payload {
		t.Fatalf("CreateAccount with hostile name: %+v, %v", acc, err)
	}
	if err := d.AddSupportMessage(ctx, payload, payload); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RedeemPromo(ctx, acc.ID, payload); err == nil {
		t.Fatal("hostile promo code must be rejected as unknown")
	}
	if _, err := d.DequeueRun(ctx, payload); err == nil {
		t.Fatal("empty queue expected")
	}
	if victimRows(t, d) != 0 {
		t.Fatal("SQL injection through repository methods")
	}
}

func TestNulByteInParameterIsRejectedNotExecuted(t *testing.T) {
	d := injectionDB(t)
	ctx := context.Background()
	if _, err := d.Exec(ctx, "INSERT INTO victim (v) VALUES (#{v})", db.P("v", "a\x00b")); err == nil {
		t.Fatal("PostgreSQL text cannot hold NUL: the call must fail")
	}
	if victimRows(t, d) != 0 {
		t.Fatal("rejected insert left rows behind")
	}
}
