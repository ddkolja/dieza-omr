package db

import (
	"context"
	"fmt"
	"time"
)

// Таблицы stripe_subscription и appstore_receipt пока не описаны в migrations/ (P0-1, docs/tarable.md):
// на базе без них методы ниже возвращают ошибку SQL, а не молча «ничего не делают».

// UpsertStripeSubscription привязывает подписку Stripe к аккаунту (активна до periodEnd).
func (d *DB) UpsertStripeSubscription(ctx context.Context, accountID int64, subscriptionID string, periodEnd time.Time) error {
	if _, err := d.Exec(ctx, `
		INSERT INTO stripe_subscription (account_id, stripe_subscription_id, status, current_period_end)
		VALUES (#{account}, #{sub}, 'active', #{end})
		ON CONFLICT (account_id) DO UPDATE SET
			stripe_subscription_id = EXCLUDED.stripe_subscription_id,
			status = EXCLUDED.status,
			current_period_end = EXCLUDED.current_period_end,
			updated_at = now()`,
		P("account", accountID), P("sub", subscriptionID), P("end", periodEnd)); err != nil {
		return fmt.Errorf("upsert stripe subscription: %w", err)
	}
	return nil
}

// StripeSubscriptionAccount находит аккаунт по подписке Stripe; ErrNotFound, если подписка неизвестна.
func (d *DB) StripeSubscriptionAccount(ctx context.Context, subscriptionID string) (int64, error) {
	return Scalar[int64](ctx, d, `SELECT account_id AS v FROM stripe_subscription WHERE stripe_subscription_id = #{sub}`, P("sub", subscriptionID))
}

// UpdateStripeSubscription записывает статус и конец оплаченного периода подписки аккаунта.
func (d *DB) UpdateStripeSubscription(ctx context.Context, accountID int64, status string, periodEnd time.Time) error {
	if _, err := d.Exec(ctx, `
		UPDATE stripe_subscription SET status = #{status}, current_period_end = #{end}, updated_at = now()
		WHERE account_id = #{account}`,
		P("account", accountID), P("status", status), P("end", periodEnd)); err != nil {
		return fmt.Errorf("update stripe subscription: %w", err)
	}
	return nil
}

// MarkStripePastDue помечает подписку аккаунта просроченной.
func (d *DB) MarkStripePastDue(ctx context.Context, accountID int64) error {
	if _, err := d.Exec(ctx, `UPDATE stripe_subscription SET status = 'past_due', updated_at = now() WHERE account_id = #{account}`,
		P("account", accountID)); err != nil {
		return fmt.Errorf("mark stripe past_due: %w", err)
	}
	return nil
}

// GrantEntitlement выдаёт или продлевает право (источник stripe/appstore) до until.
func (d *DB) GrantEntitlement(ctx context.Context, accountID int64, source, externalID string, until time.Time, note string) error {
	if _, err := d.Exec(ctx, `
		INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
		VALUES (#{account}, #{source}, #{ext}, now(), #{until}, #{note})
		ON CONFLICT (account_id, source, external_id) DO UPDATE SET valid_until = EXCLUDED.valid_until`,
		P("account", accountID), P("source", source), P("ext", externalID), P("until", until), P("note", note)); err != nil {
		return fmt.Errorf("grant %s entitlement: %w", source, err)
	}
	return nil
}

// RevokeStripeEntitlement снимает право, выданное подпиской Stripe.
func (d *DB) RevokeStripeEntitlement(ctx context.Context, accountID int64, subscriptionID string) error {
	if _, err := d.Exec(ctx, `DELETE FROM entitlement WHERE account_id = #{account} AND source = 'stripe' AND external_id = #{sub}`,
		P("account", accountID), P("sub", subscriptionID)); err != nil {
		return fmt.Errorf("revoke stripe entitlement: %w", err)
	}
	return nil
}

// AppStoreReceiptAccount находит аккаунт по original_transaction_id чека App Store; ErrNotFound, если чек не привязан.
func (d *DB) AppStoreReceiptAccount(ctx context.Context, originalTransactionID string) (int64, error) {
	return Scalar[int64](ctx, d, `SELECT account_id AS v FROM appstore_receipt WHERE original_transaction_id = #{tx}`, P("tx", originalTransactionID))
}

// GrantAppStoreEntitlementByReceipt продлевает право аккаунта, к которому привязан чек; без привязки ничего не меняет.
func (d *DB) GrantAppStoreEntitlementByReceipt(ctx context.Context, originalTransactionID string, until time.Time) error {
	if _, err := d.Exec(ctx, `
		INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
		SELECT a.id, 'appstore', #{tx}, now(), #{until}, 'App Store subscription'
		FROM account a
		JOIN appstore_receipt ar ON ar.account_id = a.id
		WHERE ar.original_transaction_id = #{tx}
		ON CONFLICT (account_id, source, external_id) DO UPDATE SET valid_until = EXCLUDED.valid_until`,
		P("tx", originalTransactionID), P("until", until)); err != nil {
		return fmt.Errorf("grant appstore entitlement: %w", err)
	}
	return nil
}

// RevokeAppStoreEntitlement снимает право по original_transaction_id.
func (d *DB) RevokeAppStoreEntitlement(ctx context.Context, originalTransactionID string) error {
	if _, err := d.Exec(ctx, `DELETE FROM entitlement WHERE source = 'appstore' AND external_id = #{tx}`, P("tx", originalTransactionID)); err != nil {
		return fmt.Errorf("revoke appstore entitlement: %w", err)
	}
	return nil
}
