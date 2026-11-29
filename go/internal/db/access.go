package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Entitled сообщает, открыто ли распознавание: администратор или действующее право (подписка, выдача, промокод).
func (d *DB) Entitled(ctx context.Context, accountID int64) (bool, error) {
	if d.openAccess.Load() {
		return true, nil
	}
	return Scalar[bool](ctx, d, `
		SELECT COALESCE((SELECT is_admin FROM account WHERE id = #{id}), false)
		    OR EXISTS (SELECT 1 FROM entitlement WHERE account_id = #{id} AND valid_from <= now() AND valid_until > now()) AS v`,
		P("id", accountID))
}

var (
	ErrPromoUnknown = errors.New("Такого кода нет или он больше не действует.")
	ErrPromoUsed    = errors.New("Этот код вы уже использовали.")
	ErrPromoLimit   = errors.New("Код уже использован максимальное число раз.")
)

// RedeemPromo применяет промокод: добавляет право на days дней, считая от конца текущего.
// Порядок блокировок: promo_code FOR UPDATE → promo_redemption → promo_code.used → entitlement.
func (d *DB) RedeemPromo(ctx context.Context, accountID int64, code string) (time.Time, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	var until time.Time
	err := d.InTx(ctx, func(tx *Tx) error {
		type promo struct {
			Days    int  `db:"days"`
			MaxUses *int `db:"max_uses"`
			Used    int  `db:"used"`
			Active  bool `db:"active"`
		}
		p, err := queryOne[promo](ctx, tx, `SELECT days, max_uses, used, active FROM promo_code WHERE code = #{code} FOR UPDATE`, P("code", code))
		if errors.Is(err, ErrNotFound) || err == nil && !p.Active {
			return ErrPromoUnknown
		}
		if err != nil {
			return fmt.Errorf("load promo code: %w", err)
		}
		if p.MaxUses != nil && *p.MaxUses > 0 && p.Used >= *p.MaxUses {
			return ErrPromoLimit
		}
		inserted, err := tx.Exec(ctx, `INSERT INTO promo_redemption (code, account_id) VALUES (#{code}, #{account}) ON CONFLICT DO NOTHING RETURNING code`,
			P("code", code), P("account", accountID))
		if err != nil {
			return fmt.Errorf("record redemption: %w", err)
		}
		if inserted == 0 {
			return ErrPromoUsed
		}
		if _, err := tx.Exec(ctx, `UPDATE promo_code SET used = used + 1 WHERE code = #{code} RETURNING code`, P("code", code)); err != nil {
			return fmt.Errorf("count promo use: %w", err)
		}
		until, err = ScalarTx[time.Time](ctx, tx, `
			INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
			VALUES (#{account}, 'promo', #{code}, now(),
			        GREATEST(now(), COALESCE((SELECT max(valid_until) FROM entitlement WHERE account_id = #{account}), now())) + make_interval(days => #{days}),
			        #{note})
			RETURNING valid_until AS v`,
			P("account", accountID), P("code", code), P("days", p.Days), P("note", "промокод "+code))
		if err != nil {
			return fmt.Errorf("grant entitlement: %w", err)
		}
		return nil
	})
	if err != nil {
		return time.Time{}, err
	}
	return until, nil
}

// AddSupportMessage сохраняет обращение в поддержку.
func (d *DB) AddSupportMessage(ctx context.Context, contact, message string) error {
	_, err := d.Exec(ctx, `INSERT INTO support_message (contact, message) VALUES (#{contact}, #{message})`, P("contact", contact), P("message", message))
	return err
}

// SetAdmin выставляет признак администратора (источник — подписанная сессия WordPress).
func (d *DB) SetAdmin(ctx context.Context, accountID int64, admin bool) error {
	_, err := d.Exec(ctx, `UPDATE account SET is_admin = #{admin} WHERE id = #{id}`, P("id", accountID), P("admin", admin))
	return err
}
