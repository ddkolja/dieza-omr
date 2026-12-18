package service

import (
	"context"
	"fmt"
	"time"
)

// UpsertStripeSubscription привязывает подписку Stripe к аккаунту.
func (s *Service) UpsertStripeSubscription(ctx context.Context, accountID int64, subscriptionID string, periodEnd time.Time) error {
	if err := s.db.UpsertStripeSubscription(ctx, accountID, subscriptionID, periodEnd); err != nil {
		return fmt.Errorf("upsert stripe subscription: %w", err)
	}
	return nil
}

// StripeSubscriptionAccount находит аккаунт по подписке Stripe.
func (s *Service) StripeSubscriptionAccount(ctx context.Context, subscriptionID string) (int64, error) {
	id, err := s.db.StripeSubscriptionAccount(ctx, subscriptionID)
	if err != nil {
		return 0, mapNotFound(err, "stripe subscription account")
	}
	return id, nil
}

// UpdateStripeSubscription записывает статус и конец оплаченного периода подписки.
func (s *Service) UpdateStripeSubscription(ctx context.Context, accountID int64, status string, periodEnd time.Time) error {
	if err := s.db.UpdateStripeSubscription(ctx, accountID, status, periodEnd); err != nil {
		return fmt.Errorf("update stripe subscription: %w", err)
	}
	return nil
}

// MarkStripePastDue помечает подписку аккаунта просроченной.
func (s *Service) MarkStripePastDue(ctx context.Context, accountID int64) error {
	if err := s.db.MarkStripePastDue(ctx, accountID); err != nil {
		return fmt.Errorf("mark stripe past due: %w", err)
	}
	return nil
}

// GrantEntitlement выдаёт или продлевает право доступа.
func (s *Service) GrantEntitlement(ctx context.Context, accountID int64, source, externalID string, until time.Time, note string) error {
	if err := s.db.GrantEntitlement(ctx, accountID, source, externalID, until, note); err != nil {
		return fmt.Errorf("grant entitlement: %w", err)
	}
	return nil
}

// RevokeStripeEntitlement снимает право, выданное подпиской Stripe.
func (s *Service) RevokeStripeEntitlement(ctx context.Context, accountID int64, subscriptionID string) error {
	if err := s.db.RevokeStripeEntitlement(ctx, accountID, subscriptionID); err != nil {
		return fmt.Errorf("revoke stripe entitlement: %w", err)
	}
	return nil
}

// AppStoreReceiptAccount находит аккаунт по чеку App Store.
func (s *Service) AppStoreReceiptAccount(ctx context.Context, originalTransactionID string) (int64, error) {
	id, err := s.db.AppStoreReceiptAccount(ctx, originalTransactionID)
	if err != nil {
		return 0, mapNotFound(err, "app store receipt account")
	}
	return id, nil
}

// LinkAppStoreReceipt привязывает original_transaction_id к аккаунту, если он не занят другим аккаунтом.
func (s *Service) LinkAppStoreReceipt(ctx context.Context, accountID int64, originalTransactionID string) error {
	if err := s.db.LinkAppStoreReceipt(ctx, accountID, originalTransactionID); err != nil {
		return fmt.Errorf("link appstore receipt: %w", err)
	}
	return nil
}

// GrantAppStoreEntitlementByReceipt продлевает право по чеку App Store.
func (s *Service) GrantAppStoreEntitlementByReceipt(ctx context.Context, originalTransactionID string, until time.Time) error {
	if err := s.db.GrantAppStoreEntitlementByReceipt(ctx, originalTransactionID, until); err != nil {
		return fmt.Errorf("grant appstore entitlement: %w", err)
	}
	return nil
}

// RevokeAppStoreEntitlement снимает право по чеку App Store.
func (s *Service) RevokeAppStoreEntitlement(ctx context.Context, originalTransactionID string) error {
	if err := s.db.RevokeAppStoreEntitlement(ctx, originalTransactionID); err != nil {
		return fmt.Errorf("revoke appstore entitlement: %w", err)
	}
	return nil
}
