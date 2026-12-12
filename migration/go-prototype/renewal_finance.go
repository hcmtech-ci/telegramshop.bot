package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

type renewalOperation struct {
	ID, Customer, Panel, Inbound, Price, Bytes, Days int64
	Email, State                                     string
	KeyKind                                          string
	KeyID                                            int64
}

type renewalEvidence struct {
	Identity string
	Snapshot renewalSnapshot
}

type renewalDecision struct {
	Before                 renewalEvidence
	Target                 renewalLimits
	DataPolicy, TimePolicy string
}

// Update modifies only limits. A definitive rejection can release funds; a
// timeout or an inconclusive observation must be represented as remoteUnknown.
type renewalRemote interface {
	Read(context.Context, renewalOperation) (renewalEvidence, error)
	Update(context.Context, renewalOperation, renewalDecision) (provisionResult, renewalEvidence)
	Compare(context.Context, renewalOperation, renewalDecision) (provisionResult, renewalEvidence)
}

func findRenewal(ctx context.Context, db schemaReader, id int64) (renewalOperation, error) {
	var op renewalOperation
	op.ID = id
	err := db.QueryRowContext(ctx, `SELECT user_id,panel_id,inbound_id,client_email,price_mmk,purchased_bytes,duration_days,status,key_kind,key_id FROM key_renewals WHERE id=?`, id).Scan(&op.Customer, &op.Panel, &op.Inbound, &op.Email, &op.Price, &op.Bytes, &op.Days, &op.State, &op.KeyKind, &op.KeyID)
	return op, err
}

func (s financeStore) processRenewal(ctx context.Context, token string, id int64, dataPolicy, timePolicy string, reconcile bool, remote renewalRemote, now time.Time) error {
	if id < 1 || remote == nil {
		return errInvalid
	}
	if _, _, err := s.financialActor(ctx, token, "renewals", now); err != nil {
		return err
	}
	if verified, err := s.security.recentVerification(ctx, token, now); err != nil || !verified {
		return errInvalid
	}
	op, err := findRenewal(ctx, s.shop, id)
	if err != nil {
		return err
	}
	if op.State == "complete" || op.State == "refunded" {
		return nil
	}
	var decision renewalDecision
	if !reconcile {
		if op.State != "pending" {
			return errConflict
		}
		before, err := remote.Read(ctx, op)
		if err != nil {
			return err
		}
		if before.Identity == "" || len(before.Identity) > 256 {
			return errInvalid
		}
		limits, err := calculateRenewal(before.Snapshot, op.Bytes, op.Days, now.UnixMilli(), dataPolicy, timePolicy)
		if err != nil {
			return err
		}
		decision = renewalDecision{before, limits, dataPolicy, timePolicy}
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	var actor, telegram int64
	err = financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var err error
		actor, telegram, err = s.financialActor(ctx, token, "renewals", now)
		if err != nil {
			return err
		}
		if verified, err := s.security.recentVerification(ctx, token, now); err != nil || !verified {
			return errInvalid
		}
		live, err := findRenewal(ctx, c, id)
		if err != nil {
			return err
		}
		if live != op {
			return errConflict
		}
		if err := guardKeyRenewal(ctx, c, op.KeyKind, op.KeyID, now); err != nil {
			return err
		}
		if reconcile {
			if op.State != "recovery" {
				return errConflict
			}
			var encoded string
			if err := c.QueryRowContext(ctx, `SELECT target_json FROM key_renewals WHERE id=?`, id).Scan(&encoded); err != nil {
				return err
			}
			if json.Unmarshal([]byte(encoded), &decision) != nil || decision.Before.Identity == "" {
				return errInvalid
			}
			var kind string
			if err := c.QueryRowContext(ctx, `SELECT kind FROM go_financial_actions WHERE id=?`, fmt.Sprintf("renewal:%d", id)).Scan(&kind); err != nil || kind != "renewal-reservation" {
				return errConflict
			}
			_, err = c.ExecContext(ctx, `UPDATE key_renewals SET status='reserved', attempts=attempts+1 WHERE id=?`, id)
			return err
		}
		encoded, err := json.Marshal(decision)
		if err != nil {
			return err
		}
		var ledger any
		if op.Price > 0 {
			entry, err := changeWallet(ctx, c, op.Customer, -op.Price, telegram, "Key renewal reserved", stamp)
			if err != nil {
				return err
			}
			ledger = entry
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, fmt.Sprintf("renewal:%d", id), "renewal-reservation", id, actor, -op.Price, "Key renewal reserved", stamp, ledger); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `UPDATE key_renewals SET status='reserved',approved_by=?,approved_at=?,attempts=1,target_json=? WHERE id=?`, actor, stamp, string(encoded), id)
		return err
	})
	if err != nil {
		return err
	}
	var result provisionResult
	var observed renewalEvidence
	if reconcile {
		result, observed = remote.Compare(ctx, op, decision)
	} else {
		result, observed = remote.Update(ctx, op, decision)
	}
	if result == remoteSucceeded && (observed.Identity != decision.Before.Identity || observed.Snapshot.Quota != decision.Target.Quota || observed.Snapshot.Expiry != decision.Target.Expiry || observed.Snapshot.Up < decision.Before.Snapshot.Up || observed.Snapshot.Down < decision.Before.Snapshot.Down) {
		result = remoteUnknown
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return financeTransaction(finish, s.shop, func(c *sql.Conn) error {
		live, err := findRenewal(finish, c, id)
		if err != nil {
			return err
		}
		if live.State != "reserved" {
			return errConflict
		}
		state := "recovery"
		var ledger any
		if result == remoteSucceeded {
			state = "complete"
		}
		if result == remoteFailed {
			state = "refunded"
			if op.Price > 0 {
				entry, err := changeWallet(finish, c, op.Customer, op.Price, telegram, "Confirmed renewal failure refund", stamp)
				if err != nil {
					return err
				}
				ledger = entry
			}
		}
		if _, err := c.ExecContext(finish, `UPDATE key_renewals SET status=?,completed_at=CASE WHEN ?='complete' THEN ? ELSE completed_at END,resolved_at=CASE WHEN ?='refunded' THEN ? ELSE resolved_at END WHERE id=?`, state, state, stamp, state, stamp, id); err != nil {
			return err
		}
		if state == "complete" {
			if op.KeyKind != "o" && op.KeyKind != "f" {
				return errInvalid
			}
			table := "orders"
			if op.KeyKind == "f" {
				table = "free_keys"
			}
			if _, err := c.ExecContext(finish, "UPDATE "+table+" SET expiry_reminder_sent=0,expiry_reminder_at=NULL WHERE id=?", op.KeyID); err != nil {
				return err
			}
			var hasReminderTable int
			if err := c.QueryRowContext(finish, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='go_telegram_reminder_state')").Scan(&hasReminderTable); err != nil {
				return err
			}
			if hasReminderTable == 1 {
				if _, err := c.ExecContext(finish, "UPDATE go_notification_outbox SET delivered_at=? WHERE delivered_at IS NULL AND id LIKE ?", stamp, fmt.Sprintf("tg-retention:%s:%d:%%", op.KeyKind, op.KeyID)); err != nil {
					return err
				}
				if _, err := c.ExecContext(finish, "DELETE FROM go_telegram_reminder_state WHERE key_kind=? AND key_id=?", op.KeyKind, op.KeyID); err != nil {
					return err
				}
			}
		}
		if state == "recovery" {
			return nil
		}
		action := fmt.Sprintf("renewal-result:%d", id)
		if _, err := c.ExecContext(finish, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, action, "renewal-"+state, id, actor, op.Price, state, stamp, ledger); err != nil {
			return err
		}
		_, err = c.ExecContext(finish, `INSERT INTO go_financial_notifications(action_id,customer_id,kind,created_at) VALUES(?,?,?,?)`, action, op.Customer, "renewal-"+state, stamp)
		return err
	})
}

func recoverInterruptedRenewals(ctx context.Context, shop *sql.DB) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `UPDATE key_renewals SET status='recovery' WHERE status='reserved' AND EXISTS(SELECT 1 FROM go_financial_actions WHERE kind='renewal-reservation' AND target_id=key_renewals.id)`)
		return err
	})
}
