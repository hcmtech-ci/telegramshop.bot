package main

import (
	"context"
	"database/sql"
)

const recoverySchemaSQL = `
CREATE TABLE recovery_reviews (
 kind TEXT NOT NULL, ref INTEGER NOT NULL CHECK(ref>0), revision INTEGER NOT NULL CHECK(revision>0),
 state TEXT NOT NULL CHECK(state IN ('open','deferred','resolved')),
 PRIMARY KEY(kind,ref));
CREATE TABLE recovery_history (
 id INTEGER PRIMARY KEY, kind TEXT NOT NULL, ref INTEGER NOT NULL, revision INTEGER NOT NULL,
 actor INTEGER NOT NULL, request_key TEXT NOT NULL, action TEXT NOT NULL, reason TEXT NOT NULL,
 before_state TEXT NOT NULL, after_state TEXT NOT NULL, native_state TEXT NOT NULL, at INTEGER NOT NULL,
 UNIQUE(actor,request_key), UNIQUE(kind,ref,revision));
CREATE INDEX recovery_history_time ON recovery_history(at,id);
PRAGMA user_version=24;`

func migrateRecovery(ctx context.Context, db *sql.DB) error {
	if err := migrateHealth(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		v, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || v.version == 24 {
			return err
		}
		if v.version != 23 {
			return errConflict
		}
		if _, err = c.ExecContext(ctx, recoverySchemaSQL); err != nil {
			return err
		}
		if _, err = identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}
