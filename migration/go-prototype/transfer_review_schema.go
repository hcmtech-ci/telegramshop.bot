package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// E+09 persists only review metadata and redacted observation evidence. It
// deliberately has no execution switch, remote mutation state, or capacity
// reservation. Remote transfer execution remains unavailable in this phase.
const transferReviewDDL = `
CREATE TABLE IF NOT EXISTS go_transfer_reviews (
	review_id TEXT PRIMARY KEY CHECK(length(review_id)=36),
	idempotency_key TEXT NOT NULL UNIQUE CHECK(length(idempotency_key) BETWEEN 16 AND 128),
	key_kind TEXT NOT NULL CHECK(key_kind IN ('order','free')),
	key_id INTEGER NOT NULL CHECK(key_id>0),
	customer_id INTEGER NOT NULL CHECK(customer_id>0),
	source_panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE RESTRICT,
	source_inbound_id INTEGER NOT NULL CHECK(source_inbound_id>0),
	source_group_id INTEGER NOT NULL REFERENCES server_groups(id) ON DELETE RESTRICT,
	destination_panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE RESTRICT,
	destination_inbound_id INTEGER NOT NULL CHECK(destination_inbound_id>0),
	destination_group_id INTEGER NOT NULL REFERENCES server_groups(id) ON DELETE RESTRICT,
	client_fingerprint TEXT NOT NULL CHECK(length(client_fingerprint)=64),
	preview_revision TEXT NOT NULL CHECK(length(preview_revision)=64),
	status TEXT NOT NULL CHECK(status IN ('pending_review','reviewed','deferred','rejected','reconciliation_required')),
	revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
	created_by INTEGER NOT NULL CHECK(created_by>0),
	created_username TEXT NOT NULL,
	created_role TEXT NOT NULL CHECK(created_role IN ('owner','admin')),
	updated_by INTEGER NOT NULL CHECK(updated_by>0),
	updated_username TEXT NOT NULL,
	updated_role TEXT NOT NULL CHECK(updated_role IN ('owner','admin')),
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	last_note TEXT NOT NULL DEFAULT '' CHECK(length(last_note)<=500)
);
CREATE INDEX IF NOT EXISTS idx_transfer_reviews_key ON go_transfer_reviews(key_kind,key_id,created_at DESC);
CREATE INDEX IF NOT EXISTS idx_transfer_reviews_status ON go_transfer_reviews(status,updated_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_transfer_reviews_one_open_key ON go_transfer_reviews(key_kind,key_id)
	WHERE status IN ('pending_review','reviewed','deferred','reconciliation_required');
CREATE TABLE IF NOT EXISTS go_transfer_review_events (
	event_id INTEGER PRIMARY KEY,
	review_id TEXT NOT NULL REFERENCES go_transfer_reviews(review_id) ON DELETE RESTRICT,
	actor_account_id INTEGER NOT NULL CHECK(actor_account_id>0),
	actor_username TEXT NOT NULL,
	actor_role TEXT NOT NULL CHECK(actor_role IN ('owner','admin')),
	action TEXT NOT NULL CHECK(action IN ('created','reviewed','deferred','rejected','reconciliation_observed')),
	prior_status TEXT NOT NULL DEFAULT '',
	new_status TEXT NOT NULL,
	evidence_json TEXT NOT NULL DEFAULT '{}' CHECK(length(evidence_json)<=4096),
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_transfer_review_events_review ON go_transfer_review_events(review_id,event_id);`

func migrateTransferReviews(ctx context.Context, shop *sql.DB) error {
	if err := migratePanelSync(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		before, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if before.version >= 22 {
			return nil
		}
		if before.version != 21 {
			return fmt.Errorf("transfer review migration requires shop schema 21, found %d", before.version)
		}
		if _, err := c.ExecContext(ctx, transferReviewDDL+" PRAGMA user_version=22"); err != nil {
			return err
		}
		var after int
		if err := c.QueryRowContext(ctx, "PRAGMA user_version").Scan(&after); err != nil {
			return err
		}
		if after != 22 {
			return errors.New("transfer review migration did not advance schema")
		}
		return integrity(ctx, c, "main")
	})
}
