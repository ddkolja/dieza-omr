package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

// Таблиц Stripe/App Store нет в migrations/ (P0-1), поэтому тест создаёт их по схеме из docs/DATABASE.md.
func billingDB(t *testing.T) *db.DB {
	t.Helper()
	d := dbtest.Open(t)
	ctx := context.Background()
	for _, ddl := range []string{
		`CREATE TABLE stripe_subscription (
			account_id bigint PRIMARY KEY REFERENCES account(id),
			stripe_subscription_id text NOT NULL, status text NOT NULL,
			current_period_end timestamptz, updated_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE appstore_receipt (
			account_id bigint NOT NULL REFERENCES account(id),
			original_transaction_id text PRIMARY KEY)`,
	} {
		if _, err := d.Exec(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func entitlementUntil(t *testing.T, d *db.DB, accountID int64, source, ext string) (time.Time, bool) {
	t.Helper()
	rows, err := db.Query[struct {
		Until time.Time `db:"valid_until"`
	}](context.Background(), d,
		`SELECT valid_until FROM entitlement WHERE account_id = #{a} AND source = #{s} AND external_id = #{e}`,
		db.P("a", accountID), db.P("s", source), db.P("e", ext))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return time.Time{}, false
	}
	return rows[0].Until, true
}

func TestStripeSubscriptionLifecycle(t *testing.T) {
	d := billingDB(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9901)
	end1 := time.Now().Add(30 * 24 * time.Hour).Truncate(time.Second)

	if _, err := d.StripeSubscriptionAccount(ctx, "sub_1"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown subscription: want ErrNotFound, got %v", err)
	}
	if err := d.UpsertStripeSubscription(ctx, acc.ID, "sub_1", end1); err != nil {
		t.Fatal(err)
	}
	if id, err := d.StripeSubscriptionAccount(ctx, "sub_1"); err != nil || id != acc.ID {
		t.Fatalf("subscription account: %d, %v", id, err)
	}
	// Повторный checkout того же аккаунта с другой подпиской заменяет привязку.
	if err := d.UpsertStripeSubscription(ctx, acc.ID, "sub_2", end1); err != nil {
		t.Fatal(err)
	}
	if _, err := d.StripeSubscriptionAccount(ctx, "sub_1"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("replaced subscription must disappear: got %v", err)
	}

	end2 := end1.Add(30 * 24 * time.Hour)
	if err := d.UpdateStripeSubscription(ctx, acc.ID, "active", end2); err != nil {
		t.Fatal(err)
	}
	type sub struct {
		Status string    `db:"status"`
		End    time.Time `db:"current_period_end"`
	}
	rows, _ := db.Query[sub](ctx, d, `SELECT status, current_period_end FROM stripe_subscription WHERE account_id = #{a}`, db.P("a", acc.ID))
	if len(rows) != 1 || rows[0].Status != "active" || !rows[0].End.Equal(end2) {
		t.Fatalf("subscription row: %+v (want end %v)", rows, end2)
	}

	if err := d.GrantEntitlement(ctx, acc.ID, "stripe", "sub_2", end2, "Stripe subscription"); err != nil {
		t.Fatal(err)
	}
	if until, ok := entitlementUntil(t, d, acc.ID, "stripe", "sub_2"); !ok || !until.Equal(end2) {
		t.Fatalf("entitlement: %v %v", until, ok)
	}
	if ok, _ := d.Entitled(ctx, acc.ID); !ok {
		t.Fatal("account must be entitled by the stripe subscription")
	}
	// Продление: тот же ключ, новый срок.
	end3 := end2.Add(24 * time.Hour)
	if err := d.GrantEntitlement(ctx, acc.ID, "stripe", "sub_2", end3, "Stripe subscription"); err != nil {
		t.Fatal(err)
	}
	if until, _ := entitlementUntil(t, d, acc.ID, "stripe", "sub_2"); !until.Equal(end3) {
		t.Fatalf("renewal must move valid_until to %v, got %v", end3, until)
	}
	if n, _ := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM entitlement WHERE account_id = #{a}`, db.P("a", acc.ID)); n != 1 {
		t.Fatalf("renewal must not duplicate rows, have %d", n)
	}

	if err := d.MarkStripePastDue(ctx, acc.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := db.Scalar[string](ctx, d, `SELECT status AS v FROM stripe_subscription WHERE account_id = #{a}`, db.P("a", acc.ID)); st != "past_due" {
		t.Fatalf("status = %q", st)
	}

	// Чужое право с тем же external_id не затрагивается.
	other := dbtest.Account(t, d, 9902)
	if err := d.GrantEntitlement(ctx, other.ID, "stripe", "sub_2", end2, "x"); err != nil {
		t.Fatal(err)
	}
	if err := d.RevokeStripeEntitlement(ctx, acc.ID, "sub_2"); err != nil {
		t.Fatal(err)
	}
	if _, ok := entitlementUntil(t, d, acc.ID, "stripe", "sub_2"); ok {
		t.Fatal("entitlement must be revoked")
	}
	if _, ok := entitlementUntil(t, d, other.ID, "stripe", "sub_2"); !ok {
		t.Fatal("revoking one account's entitlement removed another's")
	}
}

func TestAppStoreReceipts(t *testing.T) {
	d := billingDB(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9911)
	until := time.Now().Add(24 * time.Hour).Truncate(time.Second)

	if _, err := d.AppStoreReceiptAccount(ctx, "tx-1"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unlinked receipt: want ErrNotFound, got %v", err)
	}
	// Без привязки чека продление ничего не создаёт.
	if err := d.GrantAppStoreEntitlementByReceipt(ctx, "tx-1", until); err != nil {
		t.Fatal(err)
	}
	if _, ok := entitlementUntil(t, d, acc.ID, "appstore", "tx-1"); ok {
		t.Fatal("unlinked receipt must not grant access")
	}

	if _, err := d.Exec(ctx, `INSERT INTO appstore_receipt (account_id, original_transaction_id) VALUES (#{a}, 'tx-1')`, db.P("a", acc.ID)); err != nil {
		t.Fatal(err)
	}
	if id, err := d.AppStoreReceiptAccount(ctx, "tx-1"); err != nil || id != acc.ID {
		t.Fatalf("receipt account: %d, %v", id, err)
	}
	if err := d.GrantAppStoreEntitlementByReceipt(ctx, "tx-1", until); err != nil {
		t.Fatal(err)
	}
	if got, ok := entitlementUntil(t, d, acc.ID, "appstore", "tx-1"); !ok || !got.Equal(until) {
		t.Fatalf("appstore entitlement: %v %v", got, ok)
	}
	later := until.Add(48 * time.Hour)
	if err := d.GrantEntitlement(ctx, acc.ID, "appstore", "tx-1", later, "App Store receipt"); err != nil {
		t.Fatal(err)
	}
	if got, _ := entitlementUntil(t, d, acc.ID, "appstore", "tx-1"); !got.Equal(later) {
		t.Fatalf("receipt renewal: %v want %v", got, later)
	}
	if err := d.RevokeAppStoreEntitlement(ctx, "tx-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := entitlementUntil(t, d, acc.ID, "appstore", "tx-1"); ok {
		t.Fatal("appstore entitlement must be revoked")
	}
}

func TestBillingFailsLoudlyWithoutTables(t *testing.T) {
	d := dbtest.Open(t) // таблиц stripe_subscription/appstore_receipt нет, как в production
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9921)
	if err := d.UpsertStripeSubscription(ctx, acc.ID, "sub", time.Now()); err == nil {
		t.Fatal("a missing table must surface as an error, not be swallowed")
	}
	if _, err := d.StripeSubscriptionAccount(ctx, "sub"); err == nil || errors.Is(err, db.ErrNotFound) {
		t.Fatalf("lookup must report the SQL error, got %v", err)
	}
}

func TestAdminGrantsAndPromos(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9931)
	other := dbtest.Account(t, d, 9932)

	if g, err := d.ListActiveGrants(ctx); err != nil || len(g) != 0 {
		t.Fatalf("no grants yet: %+v, %v", g, err)
	}
	if err := d.GrantAccess(ctx, acc.ID, 30, "для Ани"); err != nil {
		t.Fatal(err)
	}
	if err := d.GrantAccess(ctx, other.ID, 90, "для Бори"); err != nil {
		t.Fatal(err)
	}
	if err := d.GrantAccess(ctx, acc.ID, 10, "обновлено"); err != nil {
		t.Fatalf("regrant: %v", err)
	}
	grants, err := d.ListActiveGrants(ctx)
	if err != nil || len(grants) != 2 {
		t.Fatalf("grants: %+v, %v", grants, err)
	}
	if grants[0].AccountID != other.ID || grants[0].DiezaUID != 9932 || grants[0].Note == nil || *grants[0].Note != "для Бори" {
		t.Fatalf("longest grant must be first: %+v", grants[0])
	}
	if grants[1].AccountID != acc.ID || *grants[1].Note != "обновлено" || grants[1].DisplayName == nil {
		t.Fatalf("regrant must overwrite note and term: %+v", grants[1])
	}
	if ok, _ := d.Entitled(ctx, acc.ID); !ok {
		t.Fatal("grant must open access")
	}
	if err := d.RevokeGrants(ctx, acc.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := d.Entitled(ctx, acc.ID); ok {
		t.Fatal("revoked grant must close access")
	}
	if ok, _ := d.Entitled(ctx, other.ID); !ok {
		t.Fatal("revoking one account's grants must not affect another")
	}
	if err := d.RevokeGrants(ctx, acc.ID); err != nil {
		t.Fatalf("revoking nothing must not fail: %v", err)
	}

	if err := d.CreatePromoCode(ctx, "SPRING", 14, 5, "весенний"); err != nil {
		t.Fatal(err)
	}
	if err := d.CreatePromoCode(ctx, "SPRING", 1, 1, ""); err == nil {
		t.Fatal("duplicate promo code must fail")
	}
	if err := d.CreatePromoCode(ctx, "EVER", 7, 0, ""); err != nil {
		t.Fatal(err)
	}
	promos, err := d.ListPromoCodes(ctx)
	if err != nil || len(promos) != 2 {
		t.Fatalf("promos: %+v, %v", promos, err)
	}
	byCode := map[string]db.PromoRow{promos[0].Code: promos[0], promos[1].Code: promos[1]}
	if p := byCode["SPRING"]; p.Days != 14 || p.Used != 0 || p.MaxUses == nil || *p.MaxUses != 5 || !p.Active || p.Note == nil || *p.Note != "весенний" {
		t.Fatalf("SPRING: %+v", p)
	}
	if err := d.SetPromoActive(ctx, "SPRING", false); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RedeemPromo(ctx, acc.ID, "SPRING"); !errors.Is(err, db.ErrPromoUnknown) {
		t.Fatalf("disabled promo: want ErrPromoUnknown, got %v", err)
	}
	if err := d.SetPromoActive(ctx, "SPRING", true); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RedeemPromo(ctx, acc.ID, "SPRING"); err != nil {
		t.Fatalf("re-enabled promo must work: %v", err)
	}
}

func TestSearchAccounts(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	if _, err := d.CreateAccount(ctx, 123456, "Анна Иванова"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateAccount(ctx, 777, "Борис"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateAccount(ctx, 888, "anna smith"); err != nil {
		t.Fatal(err)
	}

	got, err := d.SearchAccounts(ctx, "анна", 20)
	if err != nil || len(got) != 1 || got[0].DiezaUID != 123456 {
		t.Fatalf("search by name (case-insensitive, cyrillic): %+v, %v", got, err)
	}
	if got, _ := d.SearchAccounts(ctx, "ANNA", 20); len(got) != 1 || got[0].DiezaUID != 888 {
		t.Fatalf("search by latin name: %+v", got)
	}
	if got, _ := d.SearchAccounts(ctx, "3456", 20); len(got) != 1 || got[0].DiezaUID != 123456 {
		t.Fatalf("search by uid digits: %+v", got)
	}
	if got, _ := d.SearchAccounts(ctx, "", 20); len(got) != 3 {
		t.Fatalf("empty query matches everyone: %d", len(got))
	}
	if got, _ := d.SearchAccounts(ctx, "", 2); len(got) != 2 {
		t.Fatalf("limit not applied: %d", len(got))
	}
	if got, err := d.SearchAccounts(ctx, "'; DROP TABLE account; --", 20); err != nil || len(got) != 0 {
		t.Fatalf("hostile query: %+v, %v", got, err)
	}
	if n, _ := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM account`); n != 3 {
		t.Fatalf("accounts table damaged: %d", n)
	}
}
