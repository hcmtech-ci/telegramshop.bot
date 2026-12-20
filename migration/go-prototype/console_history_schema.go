package main

import (
	"context"
	"database/sql"
)

const consoleHistoryDDL = `
CREATE TABLE console_notification_reads (
 admin_id INTEGER NOT NULL CHECK(admin_id>0),
 notification_kind TEXT NOT NULL CHECK(notification_kind IN ('outbox','financial')),
 notification_id TEXT NOT NULL,
 read_at INTEGER NOT NULL,
 PRIMARY KEY(admin_id,notification_kind,notification_id));
CREATE TABLE capacity_reservation_events (
 id INTEGER PRIMARY KEY,
 operation_id TEXT NOT NULL,
 panel_id INTEGER NOT NULL,
 inbound_id INTEGER NOT NULL,
 prior_state TEXT,
 state TEXT NOT NULL CHECK(state IN ('reserved','uncertain','confirmed','observed','released')),
 at TEXT NOT NULL);
CREATE INDEX idx_capacity_reservation_events_operation ON capacity_reservation_events(operation_id,id);
CREATE TRIGGER capacity_reservation_event_insert AFTER INSERT ON capacity_reservations
 BEGIN INSERT INTO capacity_reservation_events(operation_id,panel_id,inbound_id,prior_state,state,at)
 VALUES(NEW.operation_id,NEW.panel_id,NEW.inbound_id,NULL,NEW.state,NEW.updated_at); END;
CREATE TRIGGER capacity_reservation_event_update AFTER UPDATE OF state ON capacity_reservations
 WHEN OLD.state<>NEW.state
 BEGIN INSERT INTO capacity_reservation_events(operation_id,panel_id,inbound_id,prior_state,state,at)
 VALUES(NEW.operation_id,NEW.panel_id,NEW.inbound_id,OLD.state,NEW.state,NEW.updated_at); END;
PRAGMA user_version=25;`

func migrateConsoleHistory(ctx context.Context, db *sql.DB) error {
	if err := migrateRecovery(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		v, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || v.version >= 25 {
			return err
		}
		if v.version != 24 {
			return errConflict
		}
		if _, err = c.ExecContext(ctx, consoleHistoryDDL); err != nil {
			return err
		}
		if _, err = identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}
