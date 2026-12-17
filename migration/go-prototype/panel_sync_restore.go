package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"time"
)

// Restored remote observations are historical records, never current proof.
// Keep settings/history/conflicts but invalidate all evidence before activation.
func preparePanelSyncAfterRestore(ctx context.Context, stage string, now time.Time) error {
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(stage, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	if err := invalidateHealth(ctx, db); err != nil {
		return err
	}
	// Retain historical notices without replaying obsolete incidents.
	if _, err := db.ExecContext(ctx, `UPDATE go_notification_outbox SET next_attempt_at='9999-12-31' WHERE (id LIKE 'health:%' OR kind='recovery_owner') AND delivered_at IS NULL`); err != nil {
		return err
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, `UPDATE go_panel_sync_observations SET complete=0`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_sync_history SET status='cancelled',completed_at=?,error_code='cancelled' WHERE status='running'`, stamp); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET status=CASE WHEN automatic_enabled=1 AND (SELECT automatic_enabled FROM go_sync_global_settings WHERE id=1)=1 THEN 'idle' ELSE 'disabled' END,
			evidence_fresh_until=NULL,last_error_code='',next_sync_at=CASE WHEN automatic_enabled=1 AND (SELECT automatic_enabled FROM go_sync_global_settings WHERE id=1)=1 THEN ? ELSE NULL END,updated_at=?`, stamp, stamp); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

// recoverInterruptedPanelSync closes abandoned in-flight records after a
// process restart. Archived observations are not upgraded to fresh evidence.
func recoverInterruptedPanelSync(ctx context.Context, shop *sql.DB, now time.Time) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		stamp := now.UTC().Format(time.RFC3339Nano)
		rows, err := c.QueryContext(ctx, `SELECT panel_id,retry_cooldown_seconds,automatic_enabled FROM go_panel_sync_settings WHERE status='running' OR panel_id IN (SELECT panel_id FROM go_sync_history WHERE status='running')`)
		if err != nil {
			return err
		}
		type interrupted struct {
			panel    int64
			cooldown int
			enabled  int
		}
		var pending []interrupted
		for rows.Next() {
			var item interrupted
			if err := rows.Scan(&item.panel, &item.cooldown, &item.enabled); err != nil {
				rows.Close()
				return err
			}
			pending = append(pending, item)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, item := range pending {
			if _, err := c.ExecContext(ctx, `UPDATE go_sync_history SET status='cancelled',completed_at=?,error_code='cancelled' WHERE panel_id=? AND status='running'`, stamp, item.panel); err != nil {
				return err
			}
			next := now.UTC().Add(time.Duration(item.cooldown) * time.Second).Format(time.RFC3339Nano)
			if _, err := c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET status=CASE WHEN automatic_enabled=1 AND (SELECT automatic_enabled FROM go_sync_global_settings WHERE id=1)=1 THEN 'failed' ELSE 'disabled' END,
				failure_count=min(failure_count+1,32),last_error_code='cancelled',evidence_fresh_until=NULL,
				next_sync_at=CASE WHEN automatic_enabled=1 AND (SELECT automatic_enabled FROM go_sync_global_settings WHERE id=1)=1 THEN ? ELSE NULL END,updated_at=? WHERE panel_id=?`, next, stamp, item.panel); err != nil {
				return err
			}
		}
		return integrity(ctx, c, "main")
	})
}
