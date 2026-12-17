package main

import (
	"context"
	"database/sql"
)

const panelMonitoringV6DDL = `CREATE TABLE IF NOT EXISTS go_panel_monitor_alert_state (
    panel_id INTEGER NOT NULL REFERENCES panel_monitoring(panel_id) ON DELETE CASCADE,
    event TEXT NOT NULL,
    active INTEGER NOT NULL CHECK(active IN (0,1)),
    failures INTEGER NOT NULL CHECK(failures>=0),
    last_alert_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY(panel_id,event));
CREATE TABLE IF NOT EXISTS go_notification_outbox (
    id TEXT PRIMARY KEY,
    recipient_telegram_id INTEGER NOT NULL CHECK(recipient_telegram_id>0),
    kind TEXT NOT NULL,
    body TEXT NOT NULL CHECK(length(body) BETWEEN 1 AND 4000),
    created_at TEXT NOT NULL,
    delivered_at TEXT);
CREATE INDEX IF NOT EXISTS idx_go_notification_outbox_pending ON go_notification_outbox(delivered_at,created_at);`

const panelAlertV7DDL = `CREATE TABLE IF NOT EXISTS go_panel_client_audit (
    id INTEGER PRIMARY KEY,
    panel_id INTEGER NOT NULL,
    actor_account_id INTEGER NOT NULL,
    actor_username TEXT NOT NULL,
    actor_role TEXT NOT NULL CHECK(actor_role IN ('owner','admin')),
    client_email TEXT NOT NULL,
    action TEXT NOT NULL,
    created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_go_panel_client_audit_history ON go_panel_client_audit(panel_id,client_email,id);`

func migratePanelMonitoring(ctx context.Context, shop *sql.DB) error {
	return migratePanelMonitoringVersion(ctx, shop, 7)
}

func migratePanelMonitoringV6(ctx context.Context, shop *sql.DB) error {
	return migratePanelMonitoringVersion(ctx, shop, 6)
}

func migratePanelMonitoringVersion(ctx context.Context, shop *sql.DB, target int) error {
	if err := migrateProvisioningTargets(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version >= target {
			return nil
		}
		if version.version == 5 {
			columns, err := tableColumns(ctx, c, "panel_monitoring")
			if err != nil {
				return err
			}
			if !columns["poll_interval_sec"] {
				if _, err := c.ExecContext(ctx, `ALTER TABLE panel_monitoring ADD COLUMN poll_interval_sec INTEGER NOT NULL DEFAULT 20 CHECK(poll_interval_sec BETWEEN 15 AND 25)`); err != nil {
					return err
				}
			}
			if _, err := c.ExecContext(ctx, panelMonitoringV6DDL+" PRAGMA user_version=6"); err != nil {
				return err
			}
			version.version = 6
		}
		if target == 6 {
			if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
				return err
			}
			return integrity(ctx, c, "main")
		}
		if version.version == 6 {
			columns, err := tableColumns(ctx, c, "panel_monitoring")
			if err != nil {
				return err
			}
			if !columns["failure_threshold"] {
				if _, err := c.ExecContext(ctx, `ALTER TABLE panel_monitoring ADD COLUMN failure_threshold INTEGER NOT NULL DEFAULT 3 CHECK(failure_threshold BETWEEN 1 AND 10)`); err != nil {
					return err
				}
			}
			columns, err = tableColumns(ctx, c, "go_notification_outbox")
			if err != nil {
				return err
			}
			if !columns["attempt_count"] {
				if _, err := c.ExecContext(ctx, `ALTER TABLE go_notification_outbox ADD COLUMN attempt_count INTEGER NOT NULL DEFAULT 0 CHECK(attempt_count>=0)`); err != nil {
					return err
				}
			}
			if !columns["next_attempt_at"] {
				if _, err := c.ExecContext(ctx, `ALTER TABLE go_notification_outbox ADD COLUMN next_attempt_at TEXT NOT NULL DEFAULT ''`); err != nil {
					return err
				}
			}
			if _, err := c.ExecContext(ctx, panelAlertV7DDL+`; DROP INDEX IF EXISTS idx_go_notification_outbox_pending;
CREATE INDEX idx_go_notification_outbox_pending ON go_notification_outbox(delivered_at,next_attempt_at,created_at);
PRAGMA user_version=7`); err != nil {
				return err
			}
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

func tableColumns(ctx context.Context, db queryer, table string) (map[string]bool, error) {
	if table != "panel_monitoring" && table != "go_notification_outbox" {
		return nil, errInvalid
	}
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typeName string
		var notNull, primary int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &typeName, &notNull, &defaultValue, &primary); err != nil {
			return nil, err
		}
		columns[name] = true
	}
	return columns, rows.Err()
}
