package main

import (
	"context"
	"database/sql"
)

const cleanupReviewDDL = `CREATE TABLE IF NOT EXISTS panel_cleanup_policy (
	panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
	mode TEXT NOT NULL CHECK(mode IN ('manual_review','disabled')),
	declared_version TEXT NOT NULL DEFAULT '' CHECK(declared_version IN ('','v2.8.11','v3.12.0')));
CREATE TABLE IF NOT EXISTS key_cleanup_reviews (
	key_kind TEXT NOT NULL CHECK(key_kind IN ('order','free')),
	key_id INTEGER NOT NULL CHECK(key_id>0),
	provisioning_id TEXT NOT NULL,
	state TEXT NOT NULL CHECK(state IN ('pending_review','reviewed','deferred','rejected','awaiting_external_verification','confirmed_deletion','manual_intervention')),
	actor_account_id INTEGER NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY(key_kind,key_id));
CREATE TABLE IF NOT EXISTS key_cleanup_review_events (
	id INTEGER PRIMARY KEY,
	key_kind TEXT NOT NULL,
	key_id INTEGER NOT NULL,
	prior_state TEXT NOT NULL,
	new_state TEXT NOT NULL,
	actor_account_id INTEGER NOT NULL,
	created_at TEXT NOT NULL);`

func migrateCleanupReview(ctx context.Context, db *sql.DB) error {
	if err := migrateKeyRetention(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || version.version >= 17 {
			return err
		}
		if _, err := c.ExecContext(ctx, cleanupReviewDDL+" PRAGMA user_version=17"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}
