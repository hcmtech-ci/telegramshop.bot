package main

import (
	"context"
	"database/sql"
)

const systemSettingsDDL = `
CREATE TABLE console_account_profiles (
 account_id INTEGER PRIMARY KEY CHECK(account_id>0),
 display_name TEXT NOT NULL DEFAULT '',
 avatar_png BLOB,
 updated_at INTEGER NOT NULL);
CREATE TABLE console_system_settings (
 id INTEGER PRIMARY KEY CHECK(id=1),
 timezone TEXT NOT NULL,
 backup_schedule TEXT NOT NULL CHECK(backup_schedule IN ('manual','daily','weekly')),
 backup_retention INTEGER NOT NULL CHECK(backup_retention BETWEEN 1 AND 365),
 updated_at INTEGER NOT NULL);
INSERT INTO console_system_settings VALUES(1,'UTC','manual',30,0);
CREATE TABLE console_system_audit (
 id INTEGER PRIMARY KEY,
 actor_id INTEGER NOT NULL,
 action TEXT NOT NULL,
 target TEXT NOT NULL,
 at INTEGER NOT NULL);
PRAGMA user_version=26;`

func migrateSystemSettings(ctx context.Context, db *sql.DB) error {
	if err := migrateConsoleHistory(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		v, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || v.version >= 26 {
			return err
		}
		if v.version != 25 {
			return errConflict
		}
		if _, err = c.ExecContext(ctx, systemSettingsDDL); err != nil {
			return err
		}
		if _, err = identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}
