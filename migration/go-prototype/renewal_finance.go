package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

type renewalOperation struct {
	unlimitedTerms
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
	if err != nil {
		return op, err
	}
	op.unlimitedTerms, err = readUnlimitedTerms(ctx, db, "key_renewals", id)
	if op.UnlimitedData {
		op.Bytes = 0
	}
	if op.UnlimitedValidity {
		op.Days = 0
	}
	return op, err
}

func (s financeStore) processRenewal(ctx context.Context, token string, id int64, dataPolicy, timePolicy string, reconcile bool, remote renewalRemote, now time.Time) error {
	return s.processRenewalInternal(ctx, token, id, dataPolicy, timePolicy, reconcile, remote, now, nil)
}

// processAutomatedRenewal is restricted to the scheduler after the customer's
// mandate and the target key have been claimed and revalidated.
func (s financeStore) processAutomatedRenewal(ctx context.Context, m automationClaim, id int64, remote renewalRemote, now time.Time) error {
	return s.processRenewalInternal(ctx, "", id, m.DataPolicy, m.TimePolicy, false, remote, now, &m)
}

// Suppress concurrent recovery requests in this process. SQLite still owns
// the durable dispatch and settlement transitions across processes.
var activeRecovery sync.Map

func claimRecovery(db *sql.DB, kind string, id int64) (func(), bool) {
	key := struct {
		db   *sql.DB
		kind string
		id   int64
	}{db, kind, id}
	if _, busy := activeRecovery.LoadOrStore(key, struct{}{}); busy {
		return nil, false
	}
	return func() { activeRecovery.Delete(key) }, true
}

func (s financeStore) processRenewalInternal(ctx context.Context, token string, id int64, dataPolicy, timePolicy string, reconcile bool, remote renewalRemote, now time.Time, automation *automationClaim, reviews ...consoleRenewalReview) error {
	if reconcile {
		release, ok := claimRecovery(s.shop, "renewal", id)
		if !ok {
			return errConflict
		}
		defer release()
	}
	if id < 1 || remote == nil || len(reviews) > 1 {
		return errInvalid
	}
	if automation == nil {
		if _, _, err := s.financialActor(ctx, token, "renewals", now); err != nil {
			return err
		}
		if verified, err := s.security.recentVerification(ctx, token, now); err != nil || !verified {
			return errInvalid
		}
	}
	op, err := findRenewal(ctx, s.shop, id)
	if err != nil {
		return err
	}
	if op.Price == 0 && !reconcile {
		if len(reviews) != 1 || automation != nil {
			return errConflict
		}
		a, e := s.security.session(ctx, token, now)
		if e != nil || !a.allows("keys") {
			return errInvalid
		}
	}
	if op.State == "complete" || op.State == "refunded" {
		return nil
	}
	var decision renewalDecision
	if !reconcile {
		if op.State != "pending" {
			return errConflict
		}
		if err := emergencyGuard(ctx, s.shop, op.Panel); err != nil {
			return err
		}
		before, err := remote.Read(ctx, op)
		if err != nil {
			return err
		}
		if automation != nil && !automationRenewalTrigger(*automation, before.Snapshot, now) {
			return errAutomationTriggerNotReached
		}
		if before.Identity == "" || len(before.Identity) > 256 {
			return errInvalid
		}
		reviewTime := now.UnixMilli()
		if len(reviews) == 1 {
			v := reviews[0]
			if v.ID != id || v.Price != op.Price || v.Bytes != op.Bytes || v.Days != op.Days ||
				v.DataPolicy != dataPolicy || v.TimePolicy != timePolicy || v.At > reviewTime || reviewTime-v.At > 60000 ||
				v.IdentityHash != hashText(before.Identity) || v.Before.Quota != before.Snapshot.Quota ||
				v.Before.Expiry != before.Snapshot.Expiry || before.Snapshot.Up < v.Before.Up ||
				before.Snapshot.Down < v.Before.Down {
				return errConflict
			}
			reviewTime = v.At
		}
		limits, err := calculateRenewalTerms(before.Snapshot, op.Bytes, op.Days, reviewTime, dataPolicy, timePolicy, op.unlimitedTerms)
		if err != nil {
			return err
		}
		if len(reviews) == 1 && limits != reviews[0].Target {
			return errConflict
		}
		decision = renewalDecision{before, limits, dataPolicy, timePolicy}
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	var actor, telegram int64
	err = financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		if !reconcile {
			if err := emergencyGuard(ctx, c, op.Panel); err != nil {
				return err
			}
		}
		var err error
		if automation != nil {
			actor, telegram = 0, 0
			var state, kind string
			var revision, price, group, plan int64
			var enabled, renewalEnabled, claim int
			if err := c.QueryRowContext(ctx, `SELECT state,kind,revision,approved_price_mmk,group_id,group_plan_id FROM go_automation_mandates WHERE id=? AND customer_id=?`, automation.MandateID, op.Customer).Scan(&state, &kind, &revision, &price, &group, &plan); err != nil {
				return err
			}
			if state != "active" || kind != "renewal" || revision != automation.MandateRevision || price != op.Price {
				return errConflict
			}
			if err := c.QueryRowContext(ctx, `SELECT enabled,renewal_enabled FROM go_automation_policy WHERE id=1`).Scan(&enabled, &renewalEnabled); err != nil || enabled != 1 || renewalEnabled != 1 {
				return errConflict
			}
			if err := c.QueryRowContext(ctx, `SELECT count(*) FROM go_automation_executions WHERE id=? AND mandate_id=? AND renewal_id=? AND state='claimed'`, automation.ID, automation.MandateID, id).Scan(&claim); err != nil || claim != 1 {
				return errConflict
			}
			if err := c.QueryRowContext(ctx, `SELECT count(*) FROM key_renewals WHERE id=? AND user_id=? AND automation_execution_id=? AND key_kind=? AND key_id=? AND group_plan_id=? AND server_group_id=?`, id, op.Customer, automation.ID, op.KeyKind, op.KeyID, plan, group).Scan(&claim); err != nil || claim != 1 {
				return errConflict
			}
			if err := c.QueryRowContext(ctx, `SELECT count(*) FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id WHERE gp.id=? AND gp.group_id=? AND gp.active=1 AND g.status='active' AND gp.price_mmk=? AND gp.quota_gb=? AND gp.validity_days=? AND gp.device_limit=? AND (SELECT max(revision) FROM group_plan_price_revisions WHERE group_plan_id=gp.id)=?`, plan, group, automation.Price, automation.Quota, automation.Days, automation.Devices, automation.PlanRevision).Scan(&claim); err != nil || claim != 1 {
				return errConflict
			}
		} else {
			actor, telegram, err = s.financialActor(ctx, token, "renewals", now)
			if err != nil {
				return err
			}
			if verified, err := s.security.recentVerification(ctx, token, now); err != nil || !verified {
				return errInvalid
			}
		}
		live, err := findRenewal(ctx, c, id)
		if err != nil {
			return err
		}
		if live != op {
			return errConflict
		}
		if op.Price == 0 {
			var authorized int
			if err := c.QueryRowContext(ctx, `SELECT count(*) FROM go_financial_actions WHERE kind='free-renewal-authorization' AND target_id=? AND amount_mmk=0 AND ledger_id IS NULL AND length(trim(reason))>=3 AND (? OR admin_id=?)`, id, reconcile, actor).Scan(&authorized); err != nil || authorized != 1 {
				return errConflict
			}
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
				if err := verifyRefundDebit(finish, c, fmt.Sprintf("renewal:%d", id), id, op.Customer, op.Price, true); err != nil {
					return err
				}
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
