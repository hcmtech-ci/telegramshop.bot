package main

import (
	"context"
	"database/sql"
	"time"
)

// Only the numeric recipient is sent to the notifier. The message is fixed
// by the delivery adapter, so it cannot contain credentials or form data.
func (s securityStore) failedVerification(ctx context.Context, now time.Time) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_security_events(account_id,action,created_at) VALUES(NULL,'login_failed',?)", now.Unix()); err != nil {
		return 0, err
	}
	var failures, alerts int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM admin_security_events WHERE action='login_failed' AND created_at>=?", now.Add(-5*time.Minute).Unix()).Scan(&failures); err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM admin_security_events WHERE action='owner_security_alert' AND created_at>=?", now.Add(-15*time.Minute).Unix()).Scan(&alerts); err != nil {
		return 0, err
	}
	var recipient int64
	if failures >= 5 && alerts == 0 {
		var id int64
		err := tx.QueryRowContext(ctx, "SELECT id,COALESCE(telegram_id,0) FROM admin_accounts WHERE role='owner' AND active=1").Scan(&id, &recipient)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
		if recipient != 0 {
			if err := securityEvent(ctx, tx, id, "owner_security_alert", now); err != nil {
				return 0, err
			}
		}
	}
	return recipient, tx.Commit()
}
