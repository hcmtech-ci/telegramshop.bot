package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Every scheduled request performs reads only. Final settlement still goes
// through the existing operation service and obtains its own fresh evidence.
func (w monitoringWorker) runRecoveryEvidence(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		_ = w.recoveryEvidenceTick(ctx)
		_ = w.recoveryNotifications(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w monitoringWorker) recoveryEvidenceTick(ctx context.Context) error {
	var kind, native string
	var ref, rev int64
	now := w.now().Unix()
	err := financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		// The review revision acts as a durable compare-and-swap. The retry
		// deadline includes deterministic jitter and survives process death.
		err := c.QueryRowContext(ctx, `SELECT r.kind,r.ref,r.revision,h.native_state FROM recovery_history h
  JOIN recovery_reviews r ON r.kind=h.kind AND r.ref=h.ref AND r.revision=h.revision
  WHERE r.state='open' AND h.action IN ('request_evidence','evidence_claim','evidence_unavailable')
  AND (h.action='request_evidence' OR h.at + (30 << min(h.revision,6)) + h.id%29 <= ?)
  AND (SELECT count(*) FROM recovery_history p WHERE p.kind=r.kind AND p.ref=r.ref AND p.action='evidence_claim')<5
  ORDER BY h.at,h.id LIMIT 1`, now).Scan(&kind, &ref, &rev, &native)
		if err != nil {
			return err
		}
		return evidenceEvent(ctx, c, kind, ref, rev, native, "evidence_claim", now)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	check, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	action := "evidence_unavailable"
	if w.matchesRecoveryTarget(check, kind, ref) {
		action = "evidence_matched"
	}
	return financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		return evidenceEvent(ctx, c, kind, ref, rev+1, native, action, w.now().Unix())
	})
}

func evidenceEvent(ctx context.Context, c *sql.Conn, kind string, ref, rev int64, native, action string, at int64) error {
	var current string
	if err := c.QueryRowContext(ctx, recoveryListSQL+" SELECT state FROM operations WHERE kind=? AND id=?", kind, ref).Scan(&current); err != nil {
		return err
	}
	if current != native {
		action = "evidence_obsolete"
	}
	result, err := c.ExecContext(ctx, "UPDATE recovery_reviews SET revision=revision+1 WHERE kind=? AND ref=? AND revision=? AND state='open'", kind, ref, rev)
	if err != nil {
		return err
	}
	if n, e := result.RowsAffected(); e != nil || n != 1 {
		return errConflict
	}
	_, err = c.ExecContext(ctx, `INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at) VALUES(?,?,?,0,?,?,?,'open','open',?,?)`, kind, ref, rev+1, fmt.Sprintf("worker:%s:%d:%d", kind, ref, rev+1), action, "scheduled_observation", current, at)
	return err
}

func (w monitoringWorker) matchesRecoveryTarget(ctx context.Context, kind string, ref int64) bool {
	if w.panelCache == nil {
		return false
	}
	if kind == "renewal" {
		op, e := findRenewal(ctx, w.shop, ref)
		if e != nil || op.State != "recovery" {
			return false
		}
		var raw string
		var decision renewalDecision
		if w.shop.QueryRowContext(ctx, "SELECT target_json FROM key_renewals WHERE id=?", ref).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &decision) != nil {
			return false
		}
		result, _ := (xuiRenewal{w.panels, w.panelCache}).Compare(ctx, op, decision)
		return result == remoteSucceeded
	}
	var op provisionOperation
	if kind == "free_key" {
		if w.shop.QueryRowContext(ctx, `SELECT p.client_id,p.client_email,p.subscription_id,p.panel_id,p.inbound_id,p.expiry_ms,f.devices FROM go_free_key_operations p JOIN free_keys f ON f.id=p.free_key_id WHERE p.free_key_id=? AND p.state='unknown' AND f.user_id=p.customer_id`, ref).Scan(&op.ClientID, &op.Email, &op.SubID, &op.PanelID, &op.InboundID, &op.ExpiryMS, &op.DeviceLimit) != nil {
			return false
		}
	} else {
		var quota string
		if w.shop.QueryRowContext(ctx, `SELECT p.client_id,p.client_email,p.subscription_id,p.panel_id,p.inbound_id,p.target_expiry_ms,o.device_limit,o.quota_gb FROM go_provisioning_operations p JOIN orders o ON o.id=p.order_id WHERE p.order_id=? AND p.state='unknown'`, ref).Scan(&op.ClientID, &op.Email, &op.SubID, &op.PanelID, &op.InboundID, &op.ExpiryMS, &op.DeviceLimit, &quota) != nil {
			return false
		}
		m, e := readUnlimitedTerms(ctx, w.shop, "orders", ref)
		if e != nil {
			return false
		}
		op.unlimitedTerms = m
		size, _, e := termValues(quota, 1, m)
		if e != nil {
			return false
		}
		op.QuotaBytes = size
	}
	_, exists, result := (xuiProvision{w.panels, w.panelCache}).readBack(ctx, op)
	return exists && result == remoteSucceeded
}
