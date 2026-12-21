package main

import (
	"context"
	"database/sql"
)

const botSettingsDDL = `
CREATE TABLE console_bot_settings (
 id INTEGER PRIMARY KEY CHECK(id=1),
 token_enc TEXT,
 reminder_minutes INTEGER NOT NULL CHECK(reminder_minutes BETWEEN 1 AND 1440),
 low_quota_percent INTEGER NOT NULL CHECK(low_quota_percent BETWEEN 1 AND 50),
 revision INTEGER NOT NULL CHECK(revision>0),
 updated_at INTEGER NOT NULL
);
PRAGMA user_version=27;`

func migrateBotSettings(ctx context.Context, db *sql.DB) error {
	if err := migrateSystemSettings(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		v, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || v.version >= 27 {
			return err
		}
		if v.version != 26 {
			return errConflict
		}
		if _, err = c.ExecContext(ctx, botSettingsDDL); err != nil {
			return err
		}
		if _, err = identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}
