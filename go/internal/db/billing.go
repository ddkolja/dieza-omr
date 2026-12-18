package db

import (
	"context"
	"fmt"
	"time"

	"github.com/go-juicedev/juice"
)

// UpsertStripeSubscription привязывает подписку Stripe к аккаунту (активна до periodEnd).
func (d *DB) UpsertStripeSubscription(ctx context.Context, accountID int64, subscriptionID string, periodEnd time.Time) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "billing.upsert_subscription", juice.H{
		"account": accountID,
		"sub":     subscriptionID,
		"end":     periodEnd,
	}); err != nil {
		return fmt.Errorf("upsert stripe subscription: %w", err)
	}
	return nil
}

// StripeSubscriptionAccount находит аккаунт по подписке Stripe; ErrNotFound, если подписка неизвестна.
func (d *DB) StripeSubscriptionAccount(ctx context.Context, subscriptionID string) (int64, error) {
	row, err := juice.QueryContext[scalarRow[int64]](ctx, d.j.Engine(), "billing.subscription_account", juice.H{"sub": subscriptionID})
	if err != nil {
		return 0, err
	}
	return row.V, nil
}

// UpdateStripeSubscription записывает статус и конец оплаченного периода подписки аккаунта.
func (d *DB) UpdateStripeSubscription(ctx context.Context, accountID int64, status string, periodEnd time.Time) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "billing.update_subscription", juice.H{
		"account": accountID,
		"status":  status,
		"end":     periodEnd,
	}); err != nil {
		return fmt.Errorf("update stripe subscription: %w", err)
	}
	return nil
}

// MarkStripePastDue помечает подписку аккаунта просроченной.
func (d *DB) MarkStripePastDue(ctx context.Context, accountID int64) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "billing.mark_past_due", juice.H{"account": accountID}); err != nil {
		return fmt.Errorf("mark stripe past_due: %w", err)
	}
	return nil
}

// GrantEntitlement выдаёт или продлевает право (источник stripe/appstore) до until.
func (d *DB) GrantEntitlement(ctx context.Context, accountID int64, source, externalID string, until time.Time, note string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "billing.grant_entitlement", juice.H{
		"account": accountID,
		"source":  source,
		"ext":     externalID,
		"until":   until,
		"note":    note,
	}); err != nil {
		return fmt.Errorf("grant %s entitlement: %w", source, err)
	}
	return nil
}

// RevokeStripeEntitlement снимает право, выданное подпиской Stripe.
func (d *DB) RevokeStripeEntitlement(ctx context.Context, accountID int64, subscriptionID string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "billing.revoke_stripe_entitlement", juice.H{
		"account": accountID,
		"sub":     subscriptionID,
	}); err != nil {
		return fmt.Errorf("revoke stripe entitlement: %w", err)
	}
	return nil
}

// AppStoreReceiptAccount находит аккаунт по original_transaction_id чека App Store; ErrNotFound, если чек не привязан.
func (d *DB) AppStoreReceiptAccount(ctx context.Context, originalTransactionID string) (int64, error) {
	row, err := juice.QueryContext[scalarRow[int64]](ctx, d.j.Engine(), "billing.receipt_account", juice.H{"tx": originalTransactionID})
	if err != nil {
		return 0, err
	}
	return row.V, nil
}

// LinkAppStoreReceipt привязывает original_transaction_id к аккаунту, если он ещё не привязан.
// Если транзакция уже привязана к другому аккаунту, возвращает ErrIdentityTaken.
func (d *DB) LinkAppStoreReceipt(ctx context.Context, accountID int64, originalTransactionID string) error {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "billing.upsert_receipt", juice.H{
		"account": accountID,
		"tx":      originalTransactionID,
	})
	if err != nil {
		return fmt.Errorf("link appstore receipt: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("link appstore receipt rows: %w", err)
	}
	if n > 0 {
		return nil
	}
	ownerID, err := d.AppStoreReceiptAccount(ctx, originalTransactionID)
	if err != nil {
		return fmt.Errorf("verify appstore receipt owner: %w", err)
	}
	if ownerID != accountID {
		return ErrIdentityTaken
	}
	return nil
}

// GrantAppStoreEntitlementByReceipt продлевает право аккаунта, к которому привязан чек; без привязки ничего не меняет.
func (d *DB) GrantAppStoreEntitlementByReceipt(ctx context.Context, originalTransactionID string, until time.Time) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "billing.grant_appstore", juice.H{
		"tx":    originalTransactionID,
		"until": until,
	}); err != nil {
		return fmt.Errorf("grant appstore entitlement: %w", err)
	}
	return nil
}

// RevokeAppStoreEntitlement снимает право по original_transaction_id.
func (d *DB) RevokeAppStoreEntitlement(ctx context.Context, originalTransactionID string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "billing.revoke_appstore", juice.H{"tx": originalTransactionID}); err != nil {
		return fmt.Errorf("revoke appstore entitlement: %w", err)
	}
	return nil
}
