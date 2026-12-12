package main

import (
	"context"
	"database/sql"
	"time"
)

const keyRetentionDDL = `CREATE TABLE IF NOT EXISTS key_retention_policy (
	id INTEGER PRIMARY KEY CHECK(id=1),
	cleanup_enabled INTEGER NOT NULL DEFAULT 1 CHECK(cleanup_enabled IN (0,1)),
	retention_days INTEGER NOT NULL DEFAULT 10 CHECK(retention_days BETWEEN 1 AND 3650),
	expiry_lead_days TEXT NOT NULL DEFAULT '[3,1,0]',
	cleanup_lead_days TEXT NOT NULL DEFAULT '[3,1]',
	notify_deleted INTEGER NOT NULL DEFAULT 1 CHECK(notify_deleted IN (0,1)));
CREATE TABLE IF NOT EXISTS key_cleanup_operations (
	operation_id TEXT PRIMARY KEY,
	key_kind TEXT NOT NULL CHECK(key_kind IN ('order','free')),
	key_id INTEGER NOT NULL CHECK(key_id>0),
	panel_id INTEGER NOT NULL CHECK(panel_id>0),
	inbound_id INTEGER NOT NULL CHECK(inbound_id>0),
	provisioning_id TEXT NOT NULL,
	expiry_ms INTEGER NOT NULL CHECK(expiry_ms>0),
	due_ms INTEGER NOT NULL CHECK(due_ms>=expiry_ms),
	state TEXT NOT NULL CHECK(state IN ('scheduled','eligible','processing','retry_pending','uncertain','deleted','cancelled','review')),
	attempt_count INTEGER NOT NULL DEFAULT 0 CHECK(attempt_count>=0),
	next_attempt_ms INTEGER,
	updated_at TEXT NOT NULL,
	UNIQUE(key_kind,key_id,expiry_ms));
CREATE UNIQUE INDEX IF NOT EXISTS key_cleanup_active_key ON key_cleanup_operations(key_kind,key_id)
	WHERE state IN ('scheduled','eligible','processing','retry_pending','uncertain','review');`

func migrateKeyRetention(ctx context.Context, db *sql.DB) error {
	if err := migrateCapacityAlerts(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || version.version >= 16 {
			return err
		}
		if _, err := c.ExecContext(ctx, keyRetentionDDL+" INSERT OR IGNORE INTO key_retention_policy(id) VALUES(1); PRAGMA user_version=16"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

// cleanupDue requires verified date expiry and matching ownership evidence.
// Disabled status and depleted traffic quota are not expiration signals.
func cleanupDue(now time.Time, expiryMS int64, retentionDays int, enabled, managed, identityMatches, fresh, conflicting bool) (time.Time, bool) {
	if expiryMS <= 0 || retentionDays < 1 || retentionDays > 3650 || !enabled || !managed || !identityMatches || !fresh || conflicting {
		return time.Time{}, false
	}
	due := time.UnixMilli(expiryMS).UTC().AddDate(0, 0, retentionDays)
	return due, !now.Before(due)
}

type retentionReminder struct {
	Kind string
	At   time.Time
}

// retentionReminderSchedule plans notices only. Cleanup warnings must be
// suppressed by callers while automatic deletion is unavailable.
func retentionReminderSchedule(expiryMS int64, retentionDays int, expiryLeads, cleanupLeads []int) ([]retentionReminder, error) {
	if expiryMS <= 0 || retentionDays < 1 || retentionDays > 3650 {
		return nil, errInvalid
	}
	expiry := time.UnixMilli(expiryMS).UTC()
	due := expiry.AddDate(0, 0, retentionDays)
	var result []retentionReminder
	for _, scope := range []struct {
		kind     string
		base     time.Time
		leads    []int
		min, max int
	}{
		{"expiry", expiry, expiryLeads, 0, 3650}, {"cleanup", due, cleanupLeads, 1, retentionDays},
	} {
		seen := map[int]bool{}
		for _, lead := range scope.leads {
			if lead < scope.min || lead > scope.max {
				return nil, errInvalid
			}
			if seen[lead] {
				continue
			}
			seen[lead] = true
			result = append(result, retentionReminder{scope.kind, scope.base.AddDate(0, 0, -lead)})
		}
	}
	return result, nil
}
