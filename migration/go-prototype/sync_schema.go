package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// E+08 persists synchronization policy separately from observed remote state.
// Synchronization is opt-in and observation rows are never treated as proof of
// deletion or as authority to change financial or provisioning records.
const panelSyncDDL = `
CREATE TABLE IF NOT EXISTS go_sync_global_settings (
	id INTEGER PRIMARY KEY CHECK(id=1), automatic_enabled INTEGER NOT NULL DEFAULT 0 CHECK(automatic_enabled IN (0,1)),
	interval_seconds INTEGER NOT NULL DEFAULT 900 CHECK(interval_seconds BETWEEN 60 AND 86400),
	timeout_seconds INTEGER NOT NULL DEFAULT 8 CHECK(timeout_seconds BETWEEN 2 AND 30),
	retry_limit INTEGER NOT NULL DEFAULT 3 CHECK(retry_limit BETWEEN 0 AND 8),
	retry_cooldown_seconds INTEGER NOT NULL DEFAULT 60 CHECK(retry_cooldown_seconds BETWEEN 15 AND 3600),
	max_concurrency INTEGER NOT NULL DEFAULT 1 CHECK(max_concurrency BETWEEN 1 AND 2), updated_at TEXT NOT NULL);
INSERT OR IGNORE INTO go_sync_global_settings(id,updated_at) VALUES(1,'');
CREATE TABLE IF NOT EXISTS go_panel_sync_settings (
	panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
	automatic_enabled INTEGER NOT NULL DEFAULT 0 CHECK(automatic_enabled IN (0,1)),
	interval_seconds INTEGER NOT NULL DEFAULT 900 CHECK(interval_seconds BETWEEN 60 AND 86400),
	timeout_seconds INTEGER NOT NULL DEFAULT 8 CHECK(timeout_seconds BETWEEN 2 AND 30),
	retry_limit INTEGER NOT NULL DEFAULT 3 CHECK(retry_limit BETWEEN 0 AND 8),
	retry_cooldown_seconds INTEGER NOT NULL DEFAULT 60 CHECK(retry_cooldown_seconds BETWEEN 15 AND 3600),
	next_sync_at TEXT, last_attempt_at TEXT, last_success_at TEXT,
	failure_count INTEGER NOT NULL DEFAULT 0 CHECK(failure_count BETWEEN 0 AND 32),
	status TEXT NOT NULL DEFAULT 'disabled' CHECK(status IN ('disabled','idle','running','succeeded','partial','failed')),
	last_error_code TEXT NOT NULL DEFAULT '' CHECK(last_error_code IN ('','panel_unavailable','authentication_failed','timeout','rate_limited','incomplete_response','unsupported_response','storage_error','cancelled')),
	evidence_fresh_until TEXT, revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0), updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS go_panel_sync_observations (
	panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
	observed_at TEXT NOT NULL, complete INTEGER NOT NULL CHECK(complete IN (0,1)),
	api_version TEXT NOT NULL DEFAULT '', capabilities_json TEXT NOT NULL,
	inbounds_json TEXT NOT NULL, client_count INTEGER NOT NULL CHECK(client_count>=0),
	managed_client_count INTEGER NOT NULL CHECK(managed_client_count>=0));
CREATE TABLE IF NOT EXISTS go_panel_client_observations (
	panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE CASCADE,
	client_uuid TEXT NOT NULL, inbound_id INTEGER NOT NULL CHECK(inbound_id>0), email TEXT NOT NULL DEFAULT '',
	subscription_id TEXT NOT NULL DEFAULT '', upload_bytes INTEGER CHECK(upload_bytes IS NULL OR upload_bytes>=0),
	download_bytes INTEGER CHECK(download_bytes IS NULL OR download_bytes>=0), total_used_bytes INTEGER CHECK(total_used_bytes IS NULL OR total_used_bytes>=0),
	quota_bytes INTEGER CHECK(quota_bytes IS NULL OR quota_bytes>=0), expiry_ms INTEGER CHECK(expiry_ms IS NULL OR expiry_ms>=0),
	enabled INTEGER CHECK(enabled IS NULL OR enabled IN (0,1)), online_state TEXT NOT NULL CHECK(online_state IN ('online','offline','unavailable')),
	identity_fingerprint TEXT NOT NULL CHECK(length(identity_fingerprint)=64), observed_at TEXT NOT NULL,
	PRIMARY KEY(panel_id,client_uuid,inbound_id));
CREATE INDEX IF NOT EXISTS idx_panel_client_observation_email ON go_panel_client_observations(panel_id,email);
CREATE TABLE IF NOT EXISTS go_sync_conflicts (
	id INTEGER PRIMARY KEY, panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE CASCADE,
	identity_fingerprint TEXT NOT NULL CHECK(length(identity_fingerprint)=64), inbound_id INTEGER NOT NULL DEFAULT 0,
	kind TEXT NOT NULL CHECK(kind IN ('managed_client_missing','identity_changed','expiry_changed','quota_changed','traffic_reset','traffic_anomaly','enabled_changed','inbound_missing','capacity_changed','unmanaged_client','incomplete_observation')),
	severity TEXT NOT NULL CHECK(severity IN ('info','warning','critical')),
	state TEXT NOT NULL DEFAULT 'open' CHECK(state IN ('open','acknowledged','resolved')),
	details_json TEXT NOT NULL DEFAULT '{}', first_seen TEXT NOT NULL, last_seen TEXT NOT NULL,
	occurrences INTEGER NOT NULL DEFAULT 1 CHECK(occurrences>0), resolved_at TEXT,
	UNIQUE(panel_id,identity_fingerprint,inbound_id,kind,state));
CREATE INDEX IF NOT EXISTS idx_go_sync_conflicts_open ON go_sync_conflicts(state,severity,last_seen DESC);
CREATE TABLE IF NOT EXISTS go_sync_history (
	id INTEGER PRIMARY KEY, panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE CASCADE,
	trigger TEXT NOT NULL CHECK(trigger IN ('manual','scheduled')),
	status TEXT NOT NULL CHECK(status IN ('running','succeeded','partial','failed','cancelled')),
	started_at TEXT NOT NULL, completed_at TEXT, inbound_count INTEGER NOT NULL DEFAULT 0 CHECK(inbound_count>=0),
	client_count INTEGER NOT NULL DEFAULT 0 CHECK(client_count>=0), conflict_count INTEGER NOT NULL DEFAULT 0 CHECK(conflict_count>=0),
	error_code TEXT NOT NULL DEFAULT '' CHECK(error_code IN ('','panel_unavailable','authentication_failed','timeout','rate_limited','incomplete_response','unsupported_response','storage_error','cancelled')));
CREATE INDEX IF NOT EXISTS idx_go_sync_history_panel ON go_sync_history(panel_id,started_at DESC);`

func migratePanelSync(ctx context.Context, shop *sql.DB) error {
	version, err := identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil {
		return err
	}
	if version.version < 20 {
		if err := migrateAutomation(ctx, shop); err != nil {
			return err
		}
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		before, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if before.version >= 21 {
			return nil
		}
		if before.version != 20 {
			return fmt.Errorf("panel synchronization migration requires shop schema 20, found %d", before.version)
		}
		if _, err := c.ExecContext(ctx, panelSyncDDL+" PRAGMA user_version=21"); err != nil {
			return err
		}
		stamp := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_panel_sync_settings(panel_id,updated_at) SELECT id,'' FROM panels`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "UPDATE go_sync_global_settings SET updated_at=? WHERE id=1 AND updated_at=''", stamp); err != nil {
			return err
		}
		after, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if after.version != 21 {
			return errors.New("panel synchronization migration did not advance schema")
		}
		return integrity(ctx, c, "main")
	})
}
