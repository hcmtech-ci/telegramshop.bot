package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

var errStopped = errors.New("emergency stop: temporarily unavailable")

const healthDDL = `
CREATE TABLE health_policy(scope INTEGER PRIMARY KEY CHECK(scope>=0),revision INTEGER NOT NULL,settings TEXT NOT NULL);
CREATE TABLE emergency_events(id INTEGER PRIMARY KEY,scope INTEGER NOT NULL CHECK(scope>=0),active INTEGER NOT NULL CHECK(active IN(0,1)),actor INTEGER NOT NULL,username TEXT NOT NULL,reason TEXT NOT NULL,at INTEGER NOT NULL);
CREATE INDEX emergency_scope ON emergency_events(scope,id DESC);
CREATE TABLE health_audit(id INTEGER PRIMARY KEY,scope INTEGER NOT NULL,actor INTEGER NOT NULL,at INTEGER NOT NULL,settings TEXT NOT NULL);
CREATE TABLE health_latest(panel INTEGER PRIMARY KEY,sampled INTEGER NOT NULL,valid INTEGER NOT NULL,data TEXT NOT NULL);
CREATE TABLE health_samples(panel INTEGER NOT NULL,sampled INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(panel,sampled));
CREATE TABLE health_hours(panel INTEGER NOT NULL,hour INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(panel,hour));
CREATE TABLE health_events(id INTEGER PRIMARY KEY,panel INTEGER NOT NULL,at INTEGER NOT NULL,event TEXT NOT NULL,notified INTEGER NOT NULL);
CREATE INDEX health_events_panel ON health_events(panel,event,at DESC);
PRAGMA user_version=23;`

func migrateHealth(ctx context.Context, db *sql.DB) error {
	if err := migrateTransferReviews(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		v, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || v.version >= 23 {
			return err
		}
		if v.version != 22 {
			return errConflict
		}
		if _, err = c.ExecContext(ctx, healthDDL); err != nil {
			return err
		}
		if err = importMonitoring(ctx, c); err != nil {
			return err
		}
		if _, err = identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

// Carry forward explicitly configured agents once. New panels remain opt-in.
func importMonitoring(ctx context.Context, c *sql.Conn) error {
	rows, e := c.QueryContext(ctx, "SELECT panel_id,poll_interval_sec,failure_threshold,cooldown_minutes,cpu_limit,memory_limit,disk_limit,alerts_enabled FROM panel_monitoring")
	if e != nil {
		return e
	}
	defer rows.Close()
	policies := map[int64]healthPolicy{}
	for rows.Next() {
		var id int64
		var alerts bool
		var limits [3]float64
		p := defaultHealth()
		if e = rows.Scan(&id, &p.Interval, &p.Failures, &p.Cooldown, &limits[0], &limits[1], &limits[2], &alerts); e != nil {
			return e
		}
		p.Enabled = true
		p.Failures = max(2, p.Failures)
		if !alerts {
			p.Recipients = "off"
		}
		for i, n := range limits {
			p.Warning[i] = min(99, max(6, int(n)))
			p.Critical[i] = max(p.Warning[i]+1, p.Critical[i])
		}
		if p.valid() && id > 0 {
			policies[id] = p
		}
	}
	if e = rows.Err(); e != nil || len(policies) == 0 {
		return e
	}
	g := defaultHealth()
	g.Enabled = true
	policies[0] = g
	for id, p := range policies {
		p.Revision = 1
		b, _ := json.Marshal(p)
		if _, e = c.ExecContext(ctx, "INSERT INTO health_policy VALUES(?,1,?)", id, string(b)); e != nil {
			return e
		}
	}
	return nil
}

func emergencyGuard(ctx context.Context, db schemaReader, panel int64) error {
	var v int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < 23 {
		return nil
	}
	var stopped bool
	err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT active FROM emergency_events WHERE scope=0 ORDER BY id DESC LIMIT 1),0)
 OR coalesce((SELECT active FROM emergency_events WHERE scope=? ORDER BY id DESC LIMIT 1),0)`, panel).Scan(&stopped)
	if err != nil {
		return err
	}
	if stopped {
		return errStopped
	}
	return nil
}

func automationGuard(ctx context.Context, db schemaReader, m automationClaim) error {
	var panel int64
	query := "SELECT panel_id FROM orders WHERE id=? AND user_id=?"
	if m.KeyKind == "f" {
		query = "SELECT panel_id FROM free_keys WHERE id=? AND user_id=?"
	}
	if err := db.QueryRowContext(ctx, query, m.KeyID, m.Customer).Scan(&panel); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return emergencyGuard(ctx, db, panel)
}
