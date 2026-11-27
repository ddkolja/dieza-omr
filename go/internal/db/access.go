package db

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Entitled сообщает, открыто ли распознавание: администратор или действующее право (подписка, выдача, промокод).
func (d *DB) Entitled(ctx context.Context, accountID int64) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `
		SELECT COALESCE((SELECT is_admin FROM account WHERE id = $1), false)
		    OR EXISTS (SELECT 1 FROM entitlement WHERE account_id = $1 AND valid_from <= now() AND valid_until > now())`,
		accountID).Scan(&ok)
	return ok, err
}

var (
	ErrPromoUnknown = errors.New("Такого кода нет или он больше не действует.")
	ErrPromoUsed    = errors.New("Этот код вы уже использовали.")
	ErrPromoLimit   = errors.New("Код уже использован максимальное число раз.")
)

// RedeemPromo применяет промокод: добавляет право на days дней, считая от конца текущего.
func (d *DB) RedeemPromo(ctx context.Context, accountID int64, code string) (time.Time, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback(ctx)

	var days int
	var maxUses *int
	var used int
	var active bool
	err = tx.QueryRow(ctx, `SELECT days, max_uses, used, active FROM promo_code WHERE code = $1 FOR UPDATE`, code).
		Scan(&days, &maxUses, &used, &active)
	if err != nil || !active {
		return time.Time{}, ErrPromoUnknown
	}
	if maxUses != nil && *maxUses > 0 && used >= *maxUses {
		return time.Time{}, ErrPromoLimit
	}
	tag, err := tx.Exec(ctx, `INSERT INTO promo_redemption (code, account_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, code, accountID)
	if err != nil {
		return time.Time{}, err
	}
	if tag.RowsAffected() == 0 {
		return time.Time{}, ErrPromoUsed
	}
	if _, err = tx.Exec(ctx, `UPDATE promo_code SET used = used + 1 WHERE code = $1`, code); err != nil {
		return time.Time{}, err
	}
	var until time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
		VALUES ($1, 'promo', $2, now(),
		        GREATEST(now(), COALESCE((SELECT max(valid_until) FROM entitlement WHERE account_id = $1), now())) + make_interval(days => $3),
		        $4)
		RETURNING valid_until`, accountID, code, days, "промокод "+code).Scan(&until)
	if err != nil {
		return time.Time{}, err
	}
	return until, tx.Commit(ctx)
}

// AddSupportMessage сохраняет обращение в поддержку.
func (d *DB) AddSupportMessage(ctx context.Context, contact, message string) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO support_message (contact, message) VALUES ($1, $2)`, contact, message)
	return err
}

// SetAdmin выставляет признак администратора (источник — подписанная сессия WordPress).
func (d *DB) SetAdmin(ctx context.Context, accountID int64, admin bool) error {
	_, err := d.pool.Exec(ctx, `UPDATE account SET is_admin = $2 WHERE id = $1`, accountID, admin)
	return err
}
