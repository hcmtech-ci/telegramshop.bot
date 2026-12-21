package main

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const serverGroupsDDL = `CREATE TABLE IF NOT EXISTS server_groups (
    id INTEGER PRIMARY KEY,
    stable_id TEXT NOT NULL UNIQUE CHECK(length(stable_id) BETWEEN 2 AND 40),
    display_name TEXT NOT NULL CHECK(length(display_name) BETWEEN 1 AND 120),
    country_code TEXT NOT NULL CHECK(length(country_code)=2 AND country_code NOT GLOB '*[^A-Z]*'),
    priority INTEGER NOT NULL CHECK(priority BETWEEN 0 AND 1000000),
    status TEXT NOT NULL CHECK(status IN ('active','paused')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS panel_group_assignments (
    panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
    group_id INTEGER NOT NULL REFERENCES server_groups(id) ON DELETE RESTRICT,
    assigned_by INTEGER NOT NULL CHECK(assigned_by>0),
    assigned_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_panel_group_assignments_group ON panel_group_assignments(group_id,panel_id);
CREATE TABLE IF NOT EXISTS server_group_audit (
    id INTEGER PRIMARY KEY,
    group_id INTEGER NOT NULL,
    stable_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    actor_account_id INTEGER NOT NULL,
    actor_username TEXT NOT NULL,
    actor_role TEXT NOT NULL CHECK(actor_role IN ('owner','admin')),
    action TEXT NOT NULL,
    details TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_server_group_audit_group ON server_group_audit(group_id,id);`

// migrateServerGroups advances supported shop databases through the existing
// additive chain before installing the version 11 group tables. Legacy panels
// are intentionally left unassigned; their location is never inferred.
func migrateServerGroups(ctx context.Context, shop *sql.DB) error {
	if err := migrateTelegram(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version >= 11 {
			return nil
		}
		if version.version != 10 {
			return errors.New("server-group migration requires shop schema 10")
		}
		if _, err := c.ExecContext(ctx, serverGroupsDDL+` PRAGMA user_version=11`); err != nil {
			return err
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		for _, seed := range []struct {
			id, name, country string
			priority          int
		}{{"sg", "Singapore Servers", "SG", 10}, {"us", "United States Servers", "US", 20}} {
			if _, err := c.ExecContext(ctx, `INSERT INTO server_groups(stable_id,display_name,country_code,priority,status,created_at,updated_at)
				VALUES(?,?,?,?,'active',?,?) ON CONFLICT(stable_id) DO NOTHING`, seed.id, seed.name, seed.country, seed.priority, now, now); err != nil {
				return err
			}
		}
		var current int
		if err := c.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil || current != 11 {
			return errors.New("server-group migration did not advance schema")
		}
		return integrity(ctx, c, "main")
	})
}

type serverGroup struct {
	ID          int64          `json:"id"`
	StableID    string         `json:"stable_id"`
	DisplayName string         `json:"display_name"`
	CountryCode string         `json:"country_code"`
	Priority    int            `json:"priority"`
	Status      string         `json:"status"`
	CreatedAt   string         `json:"created_at"`
	UpdatedAt   string         `json:"updated_at"`
	Panels      []panelSummary `json:"panels"`
}

type serverGroupInput struct {
	StableID    string
	DisplayName string
	CountryCode string
	Priority    int
	Status      string
}
