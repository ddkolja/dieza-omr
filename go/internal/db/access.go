package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-juicedev/juice"
)

// promoRow — строка promo_code, нужная для применения промокода.
type promoRow struct {
	Days    int  `column:"days"`
	MaxUses *int `column:"max_uses"`
	Used    int  `column:"used"`
	Active  bool `column:"active"`
}

// Entitled сообщает, открыто ли распознавание: администратор или действующее право (подписка, выдача, промокод).
func (d *DB) Entitled(ctx context.Context, accountID int64) (bool, error) {
	if d.openAccess.Load() {
		return true, nil
	}
	row, err := juice.QueryContext[scalarRow[bool]](ctx, d.j.Engine(), "access.entitled", juice.H{"id": accountID})
	if err != nil {
		return false, err
	}
	return row.V, nil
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
		p, err := juice.QueryContext[promoRow](ctx, tx.tx, "access.lock_promo", juice.H{"code": code})
		if errors.Is(err, ErrNotFound) || err == nil && !p.Active {
			return ErrPromoUnknown
		}
		if err != nil {
			return fmt.Errorf("load promo code: %w", err)
		}
		if p.MaxUses != nil && *p.MaxUses > 0 && p.Used >= *p.MaxUses {
			return ErrPromoLimit
		}
		res, err := juice.ExecContext(ctx, tx.tx, "access.insert_redemption", juice.H{"code": code, "account": accountID})
		if err != nil {
			return fmt.Errorf("record redemption: %w", err)
		}
		inserted, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("record redemption: %w", err)
		}
		if inserted == 0 {
			return ErrPromoUsed
		}
		if _, err := juice.ExecContext(ctx, tx.tx, "access.bump_used", juice.H{"code": code}); err != nil {
			return fmt.Errorf("count promo use: %w", err)
		}
		granted, err := juice.QueryContext[scalarRow[time.Time]](ctx, tx.tx, "access.grant_promo", juice.H{
			"account": accountID,
			"code":    code,
			"days":    p.Days,
			"note":    "промокод " + code,
		})
		if err != nil {
			return fmt.Errorf("grant entitlement: %w", err)
		}
		until = granted.V
		return nil
	})
	if err != nil {
		return time.Time{}, err
	}
	return until, nil
}

// AddSupportMessage сохраняет обращение в поддержку.
func (d *DB) AddSupportMessage(ctx context.Context, contact, message string) error {
	_, err := juice.ExecContext(ctx, d.j.Engine(), "account.add_support_message", juice.H{"contact": contact, "message": message})
	return err
}

// SetAdmin выставляет признак администратора (источник — подписанная сессия WordPress).
func (d *DB) SetAdmin(ctx context.Context, accountID int64, admin bool) error {
	_, err := juice.ExecContext(ctx, d.j.Engine(), "access.set_admin", juice.H{"id": accountID, "admin": admin})
	return err
}
