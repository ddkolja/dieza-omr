package db

import (
	"context"
	"fmt"
)

// Audit пишет событие в audit_log; details кодируется в JSON (nil → NULL).
func (d *DB) Audit(ctx context.Context, accountID int64, action, targetType, targetID string, details any) error {
	var js *string
	if details != nil {
		raw, err := MarshalJSONParam(details)
		if err != nil {
			return err
		}
		js = &raw
	}
	if _, err := d.Exec(ctx,
		`INSERT INTO audit_log (account_id, action, target_type, target_id, details)
		 VALUES (#{account}, #{action}, #{ttype}, #{tid}, #{details}::jsonb)`,
		P("account", accountID), P("action", action), P("ttype", targetType), P("tid", targetID), P("details", js)); err != nil {
		return fmt.Errorf("audit %s: %w", action, err)
	}
	return nil
}
