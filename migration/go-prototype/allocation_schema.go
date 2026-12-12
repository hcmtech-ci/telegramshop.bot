package main

import (
	"context"
	"database/sql"
)

const allocationDDL = `CREATE TABLE IF NOT EXISTS panel_allocation_priorities (
	panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
	priority INTEGER NOT NULL CHECK(priority BETWEEN 0 AND 1000000));
CREATE TABLE IF NOT EXISTS inbound_allocation_priorities (
	panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE CASCADE,
	inbound_id INTEGER NOT NULL CHECK(inbound_id>0),
	priority INTEGER NOT NULL CHECK(priority BETWEEN 0 AND 1000000),
	PRIMARY KEY(panel_id,inbound_id));
CREATE TABLE IF NOT EXISTS allocation_decisions (
	operation_id TEXT PRIMARY KEY REFERENCES capacity_reservations(operation_id) ON DELETE RESTRICT,
	group_id INTEGER NOT NULL,
	panel_id INTEGER NOT NULL,
	inbound_id INTEGER NOT NULL,
	created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS free_key_allocation_groups (
	free_key_id INTEGER PRIMARY KEY REFERENCES free_keys(id) ON DELETE CASCADE,
	group_id INTEGER NOT NULL REFERENCES server_groups(id) ON DELETE RESTRICT);`

func migrateAllocation(ctx context.Context, db *sql.DB) error {
	if err := migrateCapacity(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || version.version >= 13 {
			return err
		}
		if _, err := c.ExecContext(ctx, allocationDDL+" PRAGMA user_version=13"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}
