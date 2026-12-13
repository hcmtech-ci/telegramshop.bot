package main

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"time"
)

// prepareAutomationAfterRestore runs only against the validated restore staging
// database pair. Restored active consent and in-flight claims are not proof of
// current customer authorization or remote completion, so they are suspended
// before the staged data can be activated.
func prepareAutomationAfterRestore(ctx context.Context, stage string, now time.Time) error {
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(stage, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	stamp := automationNow(now)
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		// Purchase mandates are retained only as historical records. Restoring an
		// archive must never reactivate its legacy feature flag.
		if _, err := c.ExecContext(ctx, `UPDATE go_automation_policy SET purchase_enabled=0 WHERE purchase_enabled<>0`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_notification_outbox SET delivered_at=?
			WHERE delivered_at IS NULL AND kind='telegram_customer:automation'`, stamp); err != nil {
			return err
		}
		type affected struct {
			id       string
			customer int64
			notify   bool
		}
		rows, err := c.QueryContext(ctx, `SELECT DISTINCT m.id,m.customer_id,m.notification_enabled
			FROM go_automation_mandates m LEFT JOIN go_automation_executions e ON e.mandate_id=m.id
			WHERE m.state='active' OR e.state='claimed' ORDER BY m.id`)
		if err != nil {
			return err
		}
		items := []affected{}
		for rows.Next() {
			var item affected
			var notify int
			if err := rows.Scan(&item.id, &item.customer, &notify); err != nil {
				_ = rows.Close()
				return err
			}
			item.notify = notify == 1
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		if _, err := c.ExecContext(ctx, `UPDATE go_automation_executions SET state='uncertain',next_attempt_at=NULL,last_error_code='restore_reconciliation_required'
			WHERE state='claimed'`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET state='suspended',last_result='restore_revalidation_required',revision=revision+1,updated_at=?
			WHERE state='active' OR id IN (SELECT mandate_id FROM go_automation_executions WHERE state='uncertain' AND last_error_code='restore_reconciliation_required')`, stamp); err != nil {
			return err
		}
		for _, item := range items {
			if err := appendAutomationAudit(ctx, c, item.id, item.customer, "system", 0, "restore_requires_revalidation", `{"remote_state":"unverified","consent":"fresh_confirmation_required"}`, stamp); err != nil {
				return err
			}
			if item.notify {
				if err := automationNoticeTx(ctx, c, item.id, "automation_action_required", fmt.Sprintf("auto-restore:%s:%s", item.id, stamp), item.customer, map[string]string{"reason": "restore_revalidation_required"}, stamp, true); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
