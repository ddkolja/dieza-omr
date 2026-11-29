package service

import (
	"context"
	"fmt"
	"time"

	"dieza-omr/internal/db"
)

// Entitled сообщает, открыто ли распознавание для аккаунта.
func (s *Service) Entitled(ctx context.Context, accountID int64) (bool, error) {
	ok, err := s.db.Entitled(ctx, accountID)
	if err != nil {
		return false, fmt.Errorf("entitled: %w", err)
	}
	return ok, nil
}

// RedeemPromo применяет промокод к аккаунту и возвращает конец действия права.
// Ошибки db.ErrPromoUnknown/ErrPromoUsed/ErrPromoLimit — доменные, пробрасываются как есть.
func (s *Service) RedeemPromo(ctx context.Context, accountID int64, code string) (time.Time, error) {
	until, err := s.db.RedeemPromo(ctx, accountID, code)
	if err != nil {
		return time.Time{}, err
	}
	return until, nil
}

// SetAdmin выставляет признак администратора.
func (s *Service) SetAdmin(ctx context.Context, accountID int64, admin bool) error {
	if err := s.db.SetAdmin(ctx, accountID, admin); err != nil {
		return fmt.Errorf("set admin: %w", err)
	}
	return nil
}

// ActiveGrants возвращает действующие выдачи доступа.
func (s *Service) ActiveGrants(ctx context.Context) ([]db.GrantRow, error) {
	grants, err := s.db.ListActiveGrants(ctx)
	if err != nil {
		return nil, fmt.Errorf("list active grants: %w", err)
	}
	return grants, nil
}

// PromoCodes возвращает промокоды для админки.
func (s *Service) PromoCodes(ctx context.Context) ([]db.PromoRow, error) {
	codes, err := s.db.ListPromoCodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list promo codes: %w", err)
	}
	return codes, nil
}

// GrantAccess открывает аккаунту доступ на days дней от сейчас.
func (s *Service) GrantAccess(ctx context.Context, accountID int64, days int, note string) error {
	if err := s.db.GrantAccess(ctx, accountID, days, note); err != nil {
		return fmt.Errorf("grant access: %w", err)
	}
	return nil
}

// RevokeGrants снимает все выдачи доступа аккаунта.
func (s *Service) RevokeGrants(ctx context.Context, accountID int64) error {
	if err := s.db.RevokeGrants(ctx, accountID); err != nil {
		return fmt.Errorf("revoke grants: %w", err)
	}
	return nil
}

// CreatePromoCode создаёт активный промокод.
func (s *Service) CreatePromoCode(ctx context.Context, code string, days, maxUses int, note string) error {
	if err := s.db.CreatePromoCode(ctx, code, days, maxUses, note); err != nil {
		return fmt.Errorf("create promo code: %w", err)
	}
	return nil
}

// SetPromoActive включает или отключает промокод.
func (s *Service) SetPromoActive(ctx context.Context, code string, active bool) error {
	if err := s.db.SetPromoActive(ctx, code, active); err != nil {
		return fmt.Errorf("set promo active: %w", err)
	}
	return nil
}
