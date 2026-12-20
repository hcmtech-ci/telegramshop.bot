package main

import (
	"context"
	"database/sql"
)

const allocationControlDDL = `CREATE TABLE IF NOT EXISTS panel_allocation_controls (
	panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
	mode TEXT NOT NULL CHECK(mode IN ('active','draining','maintenance')));
CREATE TABLE IF NOT EXISTS inbound_allocation_controls (
	panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE CASCADE,
	inbound_id INTEGER NOT NULL CHECK(inbound_id>0),
	accept_new INTEGER NOT NULL CHECK(accept_new IN (0,1)),
	PRIMARY KEY(panel_id,inbound_id));`

func migrateAllocationControls(ctx context.Context, db *sql.DB) error {
	if err := migrateAllocation(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || version.version >= 14 {
			return err
		}
		if _, err := c.ExecContext(ctx, allocationControlDDL+" PRAGMA user_version=14"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

func acceptsNewAllocation(ctx context.Context, db schemaReader, panel, inbound int64) (bool, error) {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return false, err
	}
	if version < 14 {
		return true, nil
	}
	if err := emergencyGuard(ctx, db, panel); err != nil {
		if err == errStopped {
			return false, nil
		}
		return false, err
	}
	var allowed bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM panels p
		WHERE p.id=? AND p.enabled=1
		AND coalesce((SELECT mode FROM panel_allocation_controls WHERE panel_id=p.id),'active')='active'
		AND coalesce((SELECT accept_new FROM inbound_allocation_controls WHERE panel_id=p.id AND inbound_id=?),1)=1)`, panel, inbound).Scan(&allowed)
	return allowed, err
}
