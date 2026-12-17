package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

type managedCleanupKey struct {
	Kind                                     string
	KeyID, Customer, Panel, Inbound          int64
	Operation, ClientID, Email, Subscription string
}

func loadManagedCleanupKey(ctx context.Context, db schemaReader, kind string, id int64) (managedCleanupKey, error) {
	key := managedCleanupKey{Kind: kind, KeyID: id}
	var query string
	switch kind {
	case "order":
		query = `SELECT k.user_id,k.panel_id,k.inbound_id,p.operation_id,p.client_id,p.client_email,p.subscription_id,k.client_info
			FROM orders k JOIN go_provisioning_operations p ON p.order_id=k.id AND p.panel_id=k.panel_id AND p.inbound_id=k.inbound_id
			WHERE k.id=? AND k.deleted_at IS NULL AND k.status='completed' AND p.state='completed'`
	case "free":
		query = `SELECT k.user_id,k.panel_id,k.inbound_id,p.operation_id,p.client_id,p.client_email,p.subscription_id,k.client_info
			FROM free_keys k JOIN go_free_key_operations p ON p.free_key_id=k.id AND p.panel_id=k.panel_id AND p.inbound_id=k.inbound_id AND p.customer_id=k.user_id
			WHERE k.id=? AND k.deleted_at IS NULL AND p.state='completed'`
	default:
		return key, errInvalid
	}
	var raw string
	if err := db.QueryRowContext(ctx, query, id).Scan(&key.Customer, &key.Panel, &key.Inbound, &key.Operation, &key.ClientID, &key.Email, &key.Subscription, &raw); err != nil {
		return key, err
	}
	var issued issuedClient
	if key.Customer < 1 || key.Panel < 1 || key.Inbound < 1 || key.Operation == "" || key.ClientID == "" || !validXUIEmail(key.Email) || key.Subscription == "" ||
		json.Unmarshal([]byte(raw), &issued) != nil || issued.ID != key.ClientID || issued.Email != key.Email || issued.SubID != key.Subscription {
		return key, errConflict
	}
	var matches int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM go_provisioning_operations WHERE panel_id=? AND (client_id=? OR client_email=? COLLATE NOCASE OR subscription_id=?) AND state='completed')+
		(SELECT count(*) FROM go_free_key_operations WHERE panel_id=? AND (client_id=? OR client_email=? COLLATE NOCASE OR subscription_id=?) AND state='completed')`,
		key.Panel, key.ClientID, key.Email, key.Subscription, key.Panel, key.ClientID, key.Email, key.Subscription).Scan(&matches); err != nil {
		return key, err
	}
	if matches != 1 {
		return key, errConflict
	}
	return key, nil
}

// This runs inside the renewal write transaction. A scheduled operation has
// not touched the panel and can be cancelled; destructive or ambiguous work
// requires reconciliation before renewal is allowed.
func guardKeyRenewal(ctx context.Context, c *sql.Conn, kind string, keyID int64, now time.Time) error {
	if kind == "o" {
		kind = "order"
	}
	if kind == "f" {
		kind = "free"
	}
	if (kind != "order" && kind != "free") || keyID < 1 {
		return nil
	}
	var available bool
	if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='key_cleanup_operations' AND type='table')").Scan(&available); err != nil || !available {
		return err
	}
	var blocked bool
	if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM key_cleanup_operations WHERE key_kind=? AND key_id=?
		AND state IN ('processing','retry_pending','uncertain','review','deleted'))`, kind, keyID).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return errConflict
	}
	_, err := c.ExecContext(ctx, `UPDATE key_cleanup_operations SET state='cancelled',updated_at=? WHERE key_kind=? AND key_id=?
		AND state IN ('scheduled','eligible')`, now.UTC().Format(time.RFC3339Nano), kind, keyID)
	return err
}

type cleanupObservation struct {
	Panel, Inbound                int64
	ClientID, Email, Subscription string
	ExpiryMS                      int64
	ReadAt                        time.Time
}

// claimExpiredKey reserves local authority only. Remote calls must happen after
// it returns, and interrupted processing must be reconciled before any retry.
func claimExpiredKey(ctx context.Context, shop *sql.DB, key managedCleanupKey, evidence cleanupObservation, now time.Time) (string, error) {
	var operation string
	err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		current, err := loadManagedCleanupKey(ctx, c, key.Kind, key.KeyID)
		if err != nil {
			return err
		}
		if current != key {
			return errConflict
		}
		var enabled bool
		var days int
		if err := c.QueryRowContext(ctx, "SELECT cleanup_enabled,retention_days FROM key_retention_policy WHERE id=1").Scan(&enabled, &days); err != nil {
			return err
		}
		match := evidence.Panel == key.Panel && evidence.Inbound == key.Inbound && evidence.ClientID == key.ClientID && evidence.Email == key.Email && evidence.Subscription == key.Subscription
		fresh := !evidence.ReadAt.IsZero() && !now.Before(evidence.ReadAt) && now.Sub(evidence.ReadAt) <= capacityFreshness
		renewalKind := "o"
		if key.Kind == "free" {
			renewalKind = "f"
		}
		var pending bool
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM key_renewals WHERE status IN ('pending','reserved','recovery')
			AND ((key_kind=? AND key_id=?) OR (panel_id=? AND client_email=? COLLATE NOCASE)))`, renewalKind, key.KeyID, key.Panel, key.Email).Scan(&pending); err != nil {
			return err
		}
		due, ok := cleanupDue(now, evidence.ExpiryMS, days, enabled, true, match, fresh, pending)
		if !ok {
			return errConflict
		}
		operation = "cleanup:" + hashText(fmt.Sprintf("%s:%d:%s:%d", key.Kind, key.KeyID, key.Operation, evidence.ExpiryMS))
		res, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO key_cleanup_operations(operation_id,key_kind,key_id,panel_id,inbound_id,provisioning_id,expiry_ms,due_ms,state,attempt_count,updated_at)
			VALUES(?,?,?,?,?,?,?,?,'processing',1,?)`, operation, key.Kind, key.KeyID, key.Panel, key.Inbound, key.Operation, evidence.ExpiryMS, due.UnixMilli(), now.UTC().Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errConflict
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return operation, nil
}
