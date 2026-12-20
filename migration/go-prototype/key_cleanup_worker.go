package main

import (
	"context"
	"database/sql"
	"time"
)

type cleanupProbe struct {
	Observation cleanupObservation
	// Absent is authoritative only if the verified panel can identify the
	// original UUID, even if its email changed.
	Absent bool
}

type cleanupRemote interface {
	CleanupCapability() cleanupCapability
	Probe(context.Context, managedCleanupKey) (cleanupProbe, error)
	// DeleteIfUnchanged must atomically check UUID, subscription, inbound and
	// expiry at the remote mutation boundary. Email-only deletion cannot implement it.
	DeleteIfUnchanged(context.Context, managedCleanupKey, cleanupObservation) error
}

type cleanupWorker struct {
	shop   *sql.DB
	remote cleanupRemote
	now    func() time.Time
}

func (w cleanupWorker) start(ctx context.Context, key managedCleanupKey) error {
	if w.remote == nil || w.remote.CleanupCapability() != cleanupVerifiedAutomatic {
		return errUnsafeCleanupAdapter
	}
	probe, err := w.remote.Probe(ctx, key)
	if err != nil {
		return err
	}
	if probe.Absent {
		return errConflict
	}
	id, err := claimExpiredKey(ctx, w.shop, key, probe.Observation, w.now())
	if err != nil {
		return err
	}
	return w.process(ctx, id, true)
}

// recoverCleanupProcessing requires exclusive runtime ownership and no live
// cleanup worker. Restored or interrupted processing is inspection-only.
func recoverCleanupProcessing(ctx context.Context, db *sql.DB, now time.Time) error {
	_, err := db.ExecContext(ctx, "UPDATE key_cleanup_operations SET state='uncertain',updated_at=? WHERE state='processing'", now.UTC().Format(time.RFC3339Nano))
	return err
}

func (w cleanupWorker) process(ctx context.Context, id string, first bool) error {
	if w.remote == nil || w.remote.CleanupCapability() != cleanupVerifiedAutomatic {
		return errUnsafeCleanupAdapter
	}
	var kind, owner, state string
	var keyID, panel, inbound, expiry int64
	if err := w.shop.QueryRowContext(ctx, `SELECT key_kind,key_id,panel_id,inbound_id,provisioning_id,expiry_ms,state
		FROM key_cleanup_operations WHERE operation_id=?`, id).Scan(&kind, &keyID, &panel, &inbound, &owner, &expiry, &state); err != nil {
		return err
	}
	if first && state != "processing" || !first && (state != "uncertain") {
		return errConflict
	}
	key, err := loadManagedCleanupKey(ctx, w.shop, kind, keyID)
	if err != nil {
		return err
	}
	if key.Operation != owner || key.Panel != panel || key.Inbound != inbound {
		return errConflict
	}
	probe, err := w.remote.Probe(ctx, key)
	if err != nil {
		return w.finish(ctx, id, state, "uncertain", key)
	}
	if !probe.Absent {
		e := probe.Observation
		now := w.now()
		match := e.Panel == panel && e.Inbound == inbound && e.ClientID == key.ClientID && e.Email == key.Email && e.Subscription == key.Subscription
		fresh := !e.ReadAt.IsZero() && !now.Before(e.ReadAt) && now.Sub(e.ReadAt) <= capacityFreshness
		if !fresh {
			return w.finish(ctx, id, state, "uncertain", key)
		}
		if !match || e.ExpiryMS != expiry {
			return w.finish(ctx, id, state, "review", key)
		}
		if !first {
			return w.finish(ctx, id, state, "uncertain", key)
		}
		var enabled bool
		var days int
		if err := w.shop.QueryRowContext(ctx, "SELECT cleanup_enabled,retention_days FROM key_retention_policy WHERE id=1").Scan(&enabled, &days); err != nil {
			return err
		}
		if _, ok := cleanupDue(now, expiry, days, enabled, true, true, true, false); !ok {
			return w.finish(ctx, id, state, "cancelled", key)
		}
		// The caller holds the durable processing claim. No write transaction
		// is open during either remote call.
		_ = w.remote.DeleteIfUnchanged(ctx, key, e)
		probe, err = w.remote.Probe(ctx, key)
		if err != nil || !probe.Absent {
			return w.finish(ctx, id, state, "uncertain", key)
		}
	}
	at := probe.Observation.ReadAt
	now := w.now()
	if at.IsZero() || now.Before(at) || now.Sub(at) > capacityFreshness || probe.Observation.Panel != panel || probe.Observation.Inbound != inbound || probe.Observation.ClientID != key.ClientID || probe.Observation.Email != key.Email || probe.Observation.Subscription != key.Subscription {
		return w.finish(ctx, id, state, "uncertain", key)
	}
	return w.finish(ctx, id, state, "deleted", key)
}

func (w cleanupWorker) finish(ctx context.Context, id, prior, next string, key managedCleanupKey) error {
	now := w.now().UTC()
	return financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, `UPDATE key_cleanup_operations SET state=?,updated_at=?,next_attempt_ms=? WHERE operation_id=? AND state=?`,
			next, now.Format(time.RFC3339Nano), now.Add(time.Minute).UnixMilli(), id, prior)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n != 1 {
			return errConflict
		}
		if next != "deleted" {
			return nil
		}
		live, err := loadManagedCleanupKey(ctx, c, key.Kind, key.KeyID)
		if err != nil {
			return err
		}
		if live != key {
			return errConflict
		}
		query := "UPDATE orders SET deleted_at=? WHERE id=? AND deleted_at IS NULL"
		if key.Kind == "free" {
			query = "UPDATE free_keys SET deleted_at=? WHERE id=? AND deleted_at IS NULL"
		}
		if _, err := c.ExecContext(ctx, query, now.Format(time.RFC3339Nano), key.KeyID); err != nil {
			return err
		}
		// Reject every snapshot taken before the verified retirement, including
		// snapshots already fetched by another allocator.
		_, err = c.ExecContext(ctx, `INSERT INTO panel_capacity_sync(panel_id,synced_at,inbound_counts_json) VALUES(?,?,'{}')
			ON CONFLICT(panel_id) DO UPDATE SET synced_at=excluded.synced_at,inbound_counts_json='{}'`, key.Panel, now.Format(time.RFC3339Nano))
		return err
	})
}

// reconcilePass is deliberately disconnected from startup. Network calls are
// bounded by per-item deadlines; uncertain operations are never resubmitted.
func (w cleanupWorker) reconcilePass(ctx context.Context, limit int) error {
	if w.remote == nil || w.now == nil || limit < 1 || limit > 100 {
		return errInvalid
	}
	rows, err := w.shop.QueryContext(ctx, `SELECT operation_id FROM key_cleanup_operations WHERE state='uncertain'
		AND (next_attempt_ms IS NULL OR next_attempt_ms<=?) ORDER BY coalesce(next_attempt_ms,0),operation_id LIMIT ?`, w.now().UnixMilli(), limit)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		call, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := w.process(call, id, false)
		cancel()
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}
