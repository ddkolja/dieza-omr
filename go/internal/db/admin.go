package db

import (
	"context"
	"fmt"
	"time"
)

// GrantRow — действующая выдача доступа.
type GrantRow struct {
	AccountID   int64     `db:"account_id"`
	DiezaUID    int64     `db:"dieza_uid"`
	DisplayName *string   `db:"display_name"`
	ValidUntil  time.Time `db:"valid_until"`
	Note        *string   `db:"note"`
}

// ListActiveGrants возвращает действующие выдачи доступа, самые долгие первыми.
func (d *DB) ListActiveGrants(ctx context.Context) ([]GrantRow, error) {
	return queryAll[GrantRow](ctx, d, `
		SELECT e.account_id, a.dieza_uid, a.display_name, e.valid_until, e.note
		FROM entitlement e
		JOIN account a ON a.id = e.account_id
		WHERE e.source IN ('grant', 'admin') AND e.valid_until > now()
		ORDER BY e.valid_until DESC`)
}

// PromoRow — промокод для админки.
type PromoRow struct {
	Code    string  `db:"code"`
	Days    int     `db:"days"`
	Used    int     `db:"used"`
	MaxUses *int    `db:"max_uses"`
	Active  bool    `db:"active"`
	Note    *string `db:"note"`
}

// ListPromoCodes возвращает промокоды, новые первыми.
func (d *DB) ListPromoCodes(ctx context.Context) ([]PromoRow, error) {
	return queryAll[PromoRow](ctx, d, `SELECT code, days, used, max_uses, active, note FROM promo_code ORDER BY created_at DESC`)
}

// AccountMatch — найденный аккаунт.
type AccountMatch struct {
	ID          int64   `db:"id"`
	DiezaUID    int64   `db:"dieza_uid"`
	DisplayName *string `db:"display_name"`
}

// SearchAccounts ищет аккаунты по подстроке в dieza_uid или имени (без учёта регистра).
// Поиск по почте не поддержан: колонки account.email нет в миграциях.
func (d *DB) SearchAccounts(ctx context.Context, query string, limit int) ([]AccountMatch, error) {
	return queryAll[AccountMatch](ctx, d, `
		SELECT id, dieza_uid, display_name
		FROM account
		WHERE dieza_uid::text ILIKE #{pattern} OR display_name ILIKE #{pattern}
		ORDER BY id
		LIMIT #{limit}`,
		P("pattern", "%"+query+"%"), P("limit", limit))
}

// GrantAccess открывает аккаунту доступ на days дней от сейчас (повторная выдача перезаписывает срок и комментарий).
func (d *DB) GrantAccess(ctx context.Context, accountID int64, days int, note string) error {
	if _, err := d.Exec(ctx, `
		INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
		VALUES (#{account}, 'grant', 'admin_grant', now(), now() + make_interval(days => #{days}), #{note})
		ON CONFLICT (account_id, source, external_id) DO UPDATE SET
			valid_until = EXCLUDED.valid_until, note = EXCLUDED.note`,
		P("account", accountID), P("days", days), P("note", note)); err != nil {
		return fmt.Errorf("grant access: %w", err)
	}
	return nil
}

// RevokeGrants снимает все выдачи доступа аккаунта.
func (d *DB) RevokeGrants(ctx context.Context, accountID int64) error {
	if _, err := d.Exec(ctx, `DELETE FROM entitlement WHERE account_id = #{account} AND source IN ('grant', 'admin')`, P("account", accountID)); err != nil {
		return fmt.Errorf("revoke grants: %w", err)
	}
	return nil
}

// CreatePromoCode создаёт активный промокод.
func (d *DB) CreatePromoCode(ctx context.Context, code string, days, maxUses int, note string) error {
	if _, err := d.Exec(ctx, `
		INSERT INTO promo_code (code, days, max_uses, used, active, note, created_at)
		VALUES (#{code}, #{days}, #{max}, 0, true, #{note}, now())`,
		P("code", code), P("days", days), P("max", maxUses), P("note", note)); err != nil {
		return fmt.Errorf("create promo code: %w", err)
	}
	return nil
}

// SetPromoActive включает или отключает промокод.
func (d *DB) SetPromoActive(ctx context.Context, code string, active bool) error {
	if _, err := d.Exec(ctx, `UPDATE promo_code SET active = #{active} WHERE code = #{code}`, P("code", code), P("active", active)); err != nil {
		return fmt.Errorf("set promo active: %w", err)
	}
	return nil
}
