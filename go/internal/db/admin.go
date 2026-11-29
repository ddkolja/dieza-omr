package db

import (
	"context"
	"fmt"
	"time"

	"github.com/go-juicedev/juice"
)

// GrantRow — действующая выдача доступа.
type GrantRow struct {
	AccountID   int64     `column:"account_id"`
	DiezaUID    int64     `column:"dieza_uid"`
	DisplayName *string   `column:"display_name"`
	ValidUntil  time.Time `column:"valid_until"`
	Note        *string   `column:"note"`
}

// ListActiveGrants возвращает действующие выдачи доступа, самые долгие первыми.
func (d *DB) ListActiveGrants(ctx context.Context) ([]GrantRow, error) {
	return juice.QueryListContext[GrantRow](ctx, d.j.Engine(), "access.list_active_grants", juice.H{})
}

// PromoRow — промокод для админки.
type PromoRow struct {
	Code    string  `column:"code"`
	Days    int     `column:"days"`
	Used    int     `column:"used"`
	MaxUses *int    `column:"max_uses"`
	Active  bool    `column:"active"`
	Note    *string `column:"note"`
}

// ListPromoCodes возвращает промокоды, новые первыми.
func (d *DB) ListPromoCodes(ctx context.Context) ([]PromoRow, error) {
	return juice.QueryListContext[PromoRow](ctx, d.j.Engine(), "access.list_promo_codes", juice.H{})
}

// AccountMatch — найденный аккаунт.
type AccountMatch struct {
	ID          int64   `column:"id"`
	DiezaUID    int64   `column:"dieza_uid"`
	DisplayName *string `column:"display_name"`
}

// SearchAccounts ищет аккаунты по подстроке в dieza_uid или имени (без учёта регистра).
// Поиск по почте не поддержан: колонки account.email нет в миграциях.
func (d *DB) SearchAccounts(ctx context.Context, query string, limit int) ([]AccountMatch, error) {
	return juice.QueryListContext[AccountMatch](ctx, d.j.Engine(), "account.search", juice.H{
		"pattern": "%" + query + "%",
		"limit":   limit,
	})
}

// GrantAccess открывает аккаунту доступ на days дней от сейчас (повторная выдача перезаписывает срок и комментарий).
func (d *DB) GrantAccess(ctx context.Context, accountID int64, days int, note string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "access.grant_access", juice.H{
		"account": accountID,
		"days":    days,
		"note":    note,
	}); err != nil {
		return fmt.Errorf("grant access: %w", err)
	}
	return nil
}

// RevokeGrants снимает все выдачи доступа аккаунта.
func (d *DB) RevokeGrants(ctx context.Context, accountID int64) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "access.revoke_grants", juice.H{"account": accountID}); err != nil {
		return fmt.Errorf("revoke grants: %w", err)
	}
	return nil
}

// CreatePromoCode создаёт активный промокод.
func (d *DB) CreatePromoCode(ctx context.Context, code string, days, maxUses int, note string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "access.create_promo_code", juice.H{
		"code": code,
		"days": days,
		"max":  maxUses,
		"note": note,
	}); err != nil {
		return fmt.Errorf("create promo code: %w", err)
	}
	return nil
}

// SetPromoActive включает или отключает промокод.
func (d *DB) SetPromoActive(ctx context.Context, code string, active bool) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "access.set_promo_active", juice.H{"code": code, "active": active}); err != nil {
		return fmt.Errorf("set promo active: %w", err)
	}
	return nil
}
