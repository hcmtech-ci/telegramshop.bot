package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const provisioningDDL = `CREATE TABLE go_provisioning_operations (
    operation_id TEXT PRIMARY KEY, order_id INTEGER UNIQUE NOT NULL REFERENCES orders(id),
    client_id TEXT NOT NULL UNIQUE, panel_id INTEGER REFERENCES panels(id), inbound_id INTEGER,
    state TEXT NOT NULL CHECK(state IN ('reserved','working','unknown','completed','refunded')),
    updated_at TEXT NOT NULL);`

// Stable remote payload identity and expiry survive a process restart between
// reservation, the 3x-UI request, and local settlement.
const provisioningTargetDDL = `ALTER TABLE go_provisioning_operations ADD COLUMN client_email TEXT NOT NULL DEFAULT '';
ALTER TABLE go_provisioning_operations ADD COLUMN subscription_id TEXT NOT NULL DEFAULT '';
ALTER TABLE go_provisioning_operations ADD COLUMN target_expiry_ms INTEGER NOT NULL DEFAULT 0;`

func migrateProvisioning(ctx context.Context, shop *sql.DB) error {
	if err := migrateFinance(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version >= 3 {
			return nil
		}
		if _, err := c.ExecContext(ctx, provisioningDDL+" PRAGMA user_version=3"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

func migrateProvisioningTargets(ctx context.Context, shop *sql.DB) error {
	if err := migratePanelAuth(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version >= 5 {
			return nil
		}
		if version.version != 4 {
			return errors.New("provisioning target migration requires shop schema 4")
		}
		if _, err := c.ExecContext(ctx, provisioningTargetDDL+" PRAGMA user_version=5"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

type provisionOperation struct {
	unlimitedTerms
	ID, ClientID, State                   string
	Customer                              int64
	CustomerName                          string
	Email, SubID                          string
	OrderID, PanelID, InboundID           int64
	QuotaBytes, ValidityDays, DeviceLimit int64
	ExpiryMS                              int64
}

type provisionResult string

const (
	remoteUnknown   provisionResult = "unknown"
	remoteSucceeded provisionResult = "succeeded"
	remoteFailed    provisionResult = "failed"
)

// Implementations must treat Failed as authoritative proof that funds may be
// returned, not simply an error or an absent result from an eventually consistent read.
type provisionRemote interface {
	Create(context.Context, provisionOperation) (provisionResult, issuedClient)
	Reconcile(context.Context, provisionOperation) (provisionResult, issuedClient)
}

type targetValidator interface {
	ValidateTarget(context.Context, int64, int64) error
}

type targetValidatorFunc func(context.Context, int64, int64) error

func (f targetValidatorFunc) ValidateTarget(ctx context.Context, panel, inbound int64) error {
	return f(ctx, panel, inbound)
}

type issuedClient struct {
	ID              string `json:"uuid"`
	Email           string `json:"email"`
	SubID           string `json:"sub_id,omitempty"`
	SubscriptionURL string `json:"subscription_url,omitempty"`
	URI             string `json:"uri,omitempty"`
	QuotaBytes      int64  `json:"quota_bytes,omitempty"`
	ExpiryMS        int64  `json:"expiry_ms,omitempty"`
	DeviceLimit     int64  `json:"device_limit,omitempty"`
}

func (i issuedClient) validFor(op provisionOperation) bool {
	return i.ID == op.ClientID && i.Email == op.Email && i.SubID == op.SubID && i.QuotaBytes == op.QuotaBytes && i.ExpiryMS == op.ExpiryMS && i.DeviceLimit == op.DeviceLimit && (i.URI != "" || i.SubscriptionURL != "") && len(i.URI) <= 8192 && len(i.SubscriptionURL) <= 8192
}

func operationUUID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	s := hex.EncodeToString(raw[:])
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:], nil
}

func (s financeStore) checkout(ctx context.Context, customer, plan, quotedMMK int64, key string, now time.Time) (int64, error) {
	return s.checkoutWithTarget(ctx, customer, plan, quotedMMK, key, 0, 0, now)
}

func (s financeStore) checkoutTargeted(ctx context.Context, customer, plan, quotedMMK int64, key string, panel, inbound int64, now time.Time) (int64, error) {
	if panel < 1 || inbound < 1 {
		return 0, errInvalid
	}
	return s.checkoutWithTarget(ctx, customer, plan, quotedMMK, key, panel, inbound, now)
}

func (s financeStore) checkoutWithTarget(ctx context.Context, customer, plan, quotedMMK int64, key string, panel, inbound int64, now time.Time) (int64, error) {
	if customer < 1 || plan < 1 || quotedMMK < 1 || strings.TrimSpace(key) != key || len(key) < 1 || len(key) > 128 {
		return 0, errInvalid
	}
	if (panel == 0) != (inbound == 0) || panel < 0 || inbound < 0 {
		return 0, errInvalid
	}
	id := fmt.Sprintf("checkout:%d:%s", customer, key)
	var capacityRemote *remotePanelCapacity
	if panel > 0 && s.capacity != nil {
		var priorPlan, priorAmount, priorPanel, priorInbound int64
		var priorOrder int64
		err := s.shop.QueryRowContext(ctx, `SELECT o.id,o.plan_id,o.amount,coalesce(p.panel_id,0),coalesce(p.inbound_id,0)
			FROM orders o JOIN go_provisioning_operations p ON p.order_id=o.id WHERE o.checkout_token=? AND o.user_id=?`, id, customer).
			Scan(&priorOrder, &priorPlan, &priorAmount, &priorPanel, &priorInbound)
		if err == nil {
			if priorPlan != plan || priorAmount != quotedMMK || priorPanel != panel || priorInbound != inbound {
				return 0, errConflict
			}
			return priorOrder, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		remote, err := s.capacity.remote(ctx, panel)
		if err != nil || now.Before(remote.ReadAt) || now.Sub(remote.ReadAt) > capacityFreshness {
			return 0, errCapacityUnavailable
		}
		if _, err := s.capacity.buildView(ctx, remote); err != nil {
			return 0, errCapacityUnavailable
		}
		capacityRemote = &remote
	}
	var order int64
	var panelValue, inboundValue any
	if panel > 0 {
		panelValue, inboundValue = panel, inbound
	}
	err := financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var existingPlan, existingAmount int64
		var existingPanel, existingInbound int64
		err := c.QueryRowContext(ctx, `SELECT o.id,o.plan_id,o.amount,coalesce(p.panel_id,0),coalesce(p.inbound_id,0)
 FROM orders o JOIN go_provisioning_operations p ON p.order_id=o.id WHERE o.checkout_token=? AND o.user_id=?`, id, customer).
			Scan(&order, &existingPlan, &existingAmount, &existingPanel, &existingInbound)
		if err == nil {
			if existingPlan != plan || existingAmount != quotedMMK || existingPanel != panel || existingInbound != inbound {
				return errConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		client, err := operationUUID()
		if err != nil {
			return err
		}
		var customerName string
		_ = c.QueryRowContext(ctx, `SELECT coalesce(name,'') FROM users WHERE id=?`, customer).Scan(&customerName)
		email := assignedClientEmail(customerName, customer, hashText(id))
		subID := "s" + hashText(id)[:31]
		if stopErr := emergencyGuard(ctx, c, panel); stopErr != nil {
			return stopErr
		}
		order, err = writeCheckoutOrder(ctx, c, customer, plan, quotedMMK, id, stamp)
		if err != nil {
			return err
		}
		if capacityRemote != nil {
			if _, err = c.ExecContext(ctx, `INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id) VALUES(?,?,?,?,?,'reserved',?,?,?)`, id, order, client, panelValue, inboundValue, stamp, email, subID); err != nil {
				return err
			}
			return reserveCapacityTx(ctx, c, *capacityRemote, id, inbound, client, email, now)
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at) VALUES(?,?,?,?,?,'reserved',?)`, id, order, client, panelValue, inboundValue, stamp)
		if err != nil {
			return fmt.Errorf("reserve provisioning operation: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return order, nil
}

func writeCheckoutOrder(ctx context.Context, c *sql.Conn, customer, plan, quotedMMK int64, id, stamp string) (int64, error) {
	var name, quota string
	var price, days, devices int64
	if err := c.QueryRowContext(ctx, "SELECT name,quota_gb,price_mmk,validity_days,device_limit FROM shop_plans WHERE id=? AND active=1", plan).Scan(&name, &quota, &price, &days, &devices); err != nil {
		return 0, err
	}
	if price != quotedMMK || days <= 0 || days > 3652059 || devices <= 0 {
		return 0, errConflict
	}
	modes, err := readUnlimitedTerms(ctx, c, "shop_plans", plan)
	if err != nil {
		return 0, err
	}
	if _, _, err = termValues(quota, days, modes); err != nil {
		return 0, err
	}
	row, err := c.ExecContext(ctx, `INSERT INTO orders(user_id,plan,months,devices,amount,status,created,plan_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token)
	 VALUES(?,?,0,?,?,'awaiting_admin',?,?,?,?,?,?,?)`, customer, name, devices, price, stamp, plan, quota, days, price, devices, id)
	if err != nil {
		return 0, err
	}
	order, err := row.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err = setUnlimitedTerms(ctx, c, "orders", order, modes); err != nil {
		return 0, err
	}
	ledger, err := changeWallet(ctx, c, customer, -price, 0, "Order funds reserved", stamp)
	if err != nil {
		return 0, err
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, id, "reservation", order, 0, -price, "Order funds reserved", stamp, ledger); err != nil {
		return 0, err
	}
	return order, nil
}

func (s financeStore) processProvision(ctx context.Context, token string, order, panel, inbound int64, reconcile bool, remote provisionRemote, now time.Time, telegramActor ...int64) error {
	return s.processProvisionInternal(ctx, token, order, panel, inbound, reconcile, remote, now, telegramActor...)
}

func (s financeStore) processProvisionInternal(ctx context.Context, token string, order, panel, inbound int64, reconcile bool, remote provisionRemote, now time.Time, telegramActor ...int64) error {
	if reconcile {
		release, ok := claimRecovery(s.shop, "provision", order)
		if !ok {
			return errConflict
		}
		defer release()
	}
	var release releaseCheck
	if order < 1 || remote == nil || (!reconcile && (panel < 1 || inbound < 1)) {
		return errInvalid
	}
	var capacityRemote *remotePanelCapacity
	if s.capacity != nil && !reconcile {
		var operationID, clientID, state string
		var targetPanel, targetInbound int64
		if err := s.shop.QueryRowContext(ctx, `SELECT operation_id,client_id,state,coalesce(panel_id,0),coalesce(inbound_id,0) FROM go_provisioning_operations WHERE order_id=?`, order).
			Scan(&operationID, &clientID, &state, &targetPanel, &targetInbound); err != nil {
			return err
		}
		if state == "completed" || state == "refunded" {
			return nil
		}
		if targetPanel == 0 {
			targetPanel, targetInbound = panel, inbound
		}
		var heldPanel, heldInbound int64
		var heldClient, heldState string
		err := s.shop.QueryRowContext(ctx, `SELECT panel_id,inbound_id,client_id,state FROM capacity_reservations WHERE operation_id=?`, operationID).
			Scan(&heldPanel, &heldInbound, &heldClient, &heldState)
		if err == nil {
			if heldPanel != targetPanel || heldInbound != targetInbound || heldClient != clientID || heldState == "released" {
				return errConflict
			}
			retry, _ := ctx.Value(recoveryRetryContextKey{}).(bool)
			release, err = s.capacity.afterRelease(ctx, targetPanel, retry)
			if err != nil {
				return err
			}
		} else if errors.Is(err, sql.ErrNoRows) {
			remote, readErr := s.capacity.remote(ctx, targetPanel)
			if retry, _ := ctx.Value(recoveryRetryContextKey{}).(bool); retry {
				now = time.Now()
			}
			if readErr != nil || now.Before(remote.ReadAt) || now.Sub(remote.ReadAt) > capacityFreshness {
				return errCapacityUnavailable
			}
			if target, ok := remote.ByInbound[targetInbound]; !ok || !target.Eligible {
				return errCapacityUnavailable
			}
			if _, err := s.capacity.buildView(ctx, remote); err != nil {
				return errCapacityUnavailable
			}
			capacityRemote = &remote
		} else {
			return err
		}
	}
	var op provisionOperation
	var actor, telegram int64

	stamp := now.UTC().Format(time.RFC3339Nano)
	err := financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var err error
		if len(telegramActor) > 0 {
			if len(telegramActor) != 1 {
				return errInvalid
			}
			telegram = telegramActor[0]
			account, authErr := s.security.authorizeTelegram(ctx, telegram, "keys")
			if authErr != nil {
				return errInvalid
			}
			actor = account.ID
		} else {
			actor, telegram, err = s.financialActor(ctx, token, "keys", now)
			if err != nil {
				return err
			}
			verified, verifyErr := s.security.recentVerification(ctx, token, now)
			if verifyErr != nil || !verified {
				return errInvalid
			}
		}
		op.OrderID = order
		if err := c.QueryRowContext(ctx, `SELECT p.operation_id,p.client_id,p.state,coalesce(p.panel_id,0),coalesce(p.inbound_id,0),
 p.client_email,p.subscription_id,p.target_expiry_ms,o.user_id,coalesce(u.name,'')
 FROM go_provisioning_operations p JOIN orders o ON o.id=p.order_id LEFT JOIN users u ON u.id=o.user_id WHERE p.order_id=?`, order).
			Scan(&op.ID, &op.ClientID, &op.State, &op.PanelID, &op.InboundID, &op.Email, &op.SubID, &op.ExpiryMS, &op.Customer, &op.CustomerName); err != nil {
			return err
		}
		if op.State == "completed" || op.State == "refunded" {
			return nil
		}
		if retry, _ := ctx.Value(recoveryRetryContextKey{}).(bool); retry {
			account, e := s.security.session(ctx, token, now)
			if e != nil || !account.allows("keys") || !account.allows("customers") || !account.allows("renewals") {
				return errPanelAuth
			}
			var eligible bool
			if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND (coalesce(blocked_until,'')='' OR julianday(blocked_until)<=julianday(?)))`, op.Customer, stamp).Scan(&eligible); err != nil {
				return err
			}
			if !eligible {
				return errConflict
			}
		}
		var quota string
		if err := c.QueryRowContext(ctx, `SELECT quota_gb,validity_days,device_limit FROM orders WHERE id=?`, order).Scan(&quota, &op.ValidityDays, &op.DeviceLimit); err != nil {
			return err
		}
		op.unlimitedTerms, err = readUnlimitedTerms(ctx, c, "orders", order)
		if err != nil {
			return err
		}
		op.QuotaBytes, op.ValidityDays, err = termValues(quota, op.ValidityDays, op.unlimitedTerms)
		if err != nil || op.DeviceLimit < 1 {
			return errInvalid
		}
		stable := hashText(op.ID)
		if op.Email == "" {
			op.Email = assignedClientEmail(op.CustomerName, op.Customer, stable)
		}
		if op.SubID == "" {
			op.SubID = "s" + stable[:31]
		}
		if op.ExpiryMS == 0 && !op.UnlimitedValidity {
			start := now.UnixMilli()
			if start < 1 {
				return errInvalid
			}
			op.ExpiryMS = start + op.ValidityDays*dayMS
		}
		if reconcile {
			if op.State != "unknown" {
				return errConflict
			}
		} else {
			if op.State != "reserved" {
				return errConflict
			}
			if op.PanelID != 0 && (op.PanelID != panel || op.InboundID != inbound) {
				return errConflict
			}
			var enabled int
			if err := c.QueryRowContext(ctx, `SELECT enabled FROM panels WHERE id=?`, panel).Scan(&enabled); err != nil || enabled != 1 {
				return errInvalid
			}
			if stopErr := emergencyGuard(ctx, c, panel); stopErr != nil {
				return stopErr
			}
			op.PanelID, op.InboundID = panel, inbound
		}
		if s.capacity != nil && !reconcile {
			if capacityRemote != nil {
				if err := reserveCapacityTx(ctx, c, *capacityRemote, op.ID, op.InboundID, op.ClientID, op.Email, now); err != nil {
					return err
				}
			} else {
				heldPanel, heldInbound, heldClient, heldState, err := capacityReservationState(ctx, c, op.ID)
				if err != nil || heldPanel != op.PanelID || heldInbound != op.InboundID || heldClient != op.ClientID || heldState == "released" {
					return errCapacityUnavailable
				}
				if err := release.verify(ctx, c, op); err != nil {
					return err
				}
			}
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state='working',panel_id=?,inbound_id=?,client_email=?,subscription_id=?,target_expiry_ms=?,updated_at=? WHERE order_id=?`, op.PanelID, op.InboundID, op.Email, op.SubID, op.ExpiryMS, stamp, order); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `UPDATE orders SET status='provisioning' WHERE id=?`, order)
		return err
	})
	if err != nil || op.State == "completed" || op.State == "refunded" {
		return err
	}
	var result provisionResult
	var issued issuedClient
	if reconcile {
		result, issued = remote.Reconcile(ctx, op)
	} else {
		result, issued = remote.Create(ctx, op)
	}
	if result == remoteSucceeded && !issued.validFor(op) {
		result = remoteUnknown
	}
	finalize, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.finalizeProvision(finalize, op, result, issued, actor, telegram, stamp)
}

func (s financeStore) finalizeProvision(ctx context.Context, op provisionOperation, outcome provisionResult, issued issuedClient, actor, telegram int64, stamp string) error {
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var customer, amount int64
		var state string
		if err := c.QueryRowContext(ctx, `SELECT o.user_id,o.amount,p.state FROM orders o JOIN go_provisioning_operations p ON p.order_id=o.id WHERE o.id=?`, op.OrderID).Scan(&customer, &amount, &state); err != nil {
			return err
		}
		if state != "working" {
			return errConflict
		}
		var ledger any
		var clientInfo any
		target, orderStatus := "unknown", "reconciliation_required"
		switch outcome {
		case remoteSucceeded:
			target, orderStatus = "completed", "completed"
			encoded, err := json.Marshal(issued)
			if err != nil {
				return err
			}
			clientInfo = string(encoded)
		case remoteFailed:
			target, orderStatus = "refunded", "refunded"
			if amount > 0 {
				if err := verifyRefundDebit(ctx, c, op.ID, op.OrderID, customer, amount, false); err != nil {
					return err
				}
				entry, err := changeWallet(ctx, c, customer, amount, telegram, "Confirmed provisioning failure refund", stamp)
				if err != nil {
					return err
				}
				ledger = entry
			}
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state=?,updated_at=? WHERE order_id=?`, target, stamp, op.OrderID); err != nil {
			return err
		}
		capacityState := "uncertain"
		if target == "completed" {
			capacityState = "confirmed"
		} else if target == "refunded" {
			capacityState = "released"
		}
		if err := setReservationState(ctx, c, op.ID, capacityState, stamp); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE orders SET status=?,panel_id=?,inbound_id=?,client_info=coalesce(?,client_info) WHERE id=?`, orderStatus, op.PanelID, op.InboundID, clientInfo, op.OrderID); err != nil {
			return err
		}
		if target == "unknown" {
			return nil
		}
		id := "finish:" + op.ID
		if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, id, target, op.OrderID, actor, amount, orderStatus, stamp, ledger); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, `INSERT INTO go_financial_notifications(action_id,customer_id,kind,created_at) VALUES(?,?,?,?)`, id, customer, target, stamp)
		return err
	})
}

// Only call at exclusive runtime startup, when no worker can still own a lease.
func recoverInterruptedProvisioning(ctx context.Context, shop *sql.DB, now time.Time) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, `UPDATE orders SET status='reconciliation_required' WHERE id IN (SELECT order_id FROM go_provisioning_operations WHERE state='working')`); err != nil {
			return err
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state='unknown',updated_at=? WHERE state='working'`, stamp); err != nil {
			return err
		}
		present, err := capacityReservationsExist(ctx, c)
		if err != nil || !present {
			return err
		}
		_, err = c.ExecContext(ctx, `UPDATE capacity_reservations SET state='uncertain',updated_at=? WHERE state='reserved' AND operation_id IN (SELECT operation_id FROM go_provisioning_operations WHERE state='unknown')`, stamp)
		return err
	})
}

func (s financeStore) cancelReservedOrder(ctx context.Context, token string, order int64, now time.Time, telegramActor ...int64) error {
	if order < 1 {
		return errInvalid
	}
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var actor, telegram int64
		if len(telegramActor) > 0 {
			if len(telegramActor) != 1 {
				return errInvalid
			}
			telegram = telegramActor[0]
			account, err := s.security.authorizeTelegram(ctx, telegram, "keys")
			if err != nil {
				return errInvalid
			}
			actor = account.ID
		} else {
			var err error
			actor, telegram, err = s.financialActor(ctx, token, "keys", now)
			if err != nil {
				return err
			}
			if allowed, err := s.security.recentVerification(ctx, token, now); err != nil || !allowed {
				return errInvalid
			}
		}
		var operation, state string
		var customer, amount int64
		if err := c.QueryRowContext(ctx, `SELECT p.operation_id,p.state,o.user_id,o.amount FROM go_provisioning_operations p JOIN orders o ON o.id=p.order_id WHERE o.id=?`, order).Scan(&operation, &state, &customer, &amount); err != nil {
			return err
		}
		if state == "refunded" {
			return nil
		}
		if state != "reserved" || amount <= 0 {
			return errConflict
		}
		// Historical imports may lack a linked debit. Keep those reservations
		// intact until the original financial evidence can be reconciled.
		if err := verifyRefundDebit(ctx, c, operation, order, customer, amount, false); err != nil {
			return err
		}
		var hasHolds bool
		if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='capacity_reservations' AND type='table')").Scan(&hasHolds); err != nil {
			return err
		}
		if hasHolds {
			var conflict bool
			if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM capacity_reservations WHERE operation_id=? AND state!='reserved')", operation).Scan(&conflict); err != nil {
				return err
			}
			if conflict {
				return errConflict
			}
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		ledger, err := changeWallet(ctx, c, customer, amount, telegram, "Cancelled before provisioning", stamp)
		if err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state='refunded',updated_at=? WHERE order_id=?`, stamp, order); err != nil {
			return err
		}
		if err := setReservationState(ctx, c, operation, "released", stamp); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE orders SET status='cancelled' WHERE id=?`, order); err != nil {
			return err
		}
		id := "finish:" + operation
		if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, id, "refunded", order, actor, amount, "Cancelled before provisioning", stamp, ledger); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_financial_notifications(action_id,customer_id,kind,created_at) VALUES(?,?,?,?)`, id, customer, "cancelled", stamp)
		return err
	})
}

func (s financeStore) checkoutGroup(ctx context.Context, customer, plan, mmk, group int64, key string, now time.Time) (int64, error) {
	if customer < 1 || plan < 1 || mmk < 1 || group < 1 || strings.TrimSpace(key) != key || len(key) < 1 || len(key) > 128 {
		return 0, errInvalid
	}
	schema, err := identifySchema(ctx, s.shop, "shop.sqlite3")
	if err != nil {
		return 0, err
	}
	if schema.version < 18 {
		return s.checkoutGroupPreV18(ctx, customer, plan, mmk, group, key, now)
	}
	var groupPlan int64
	if err := s.shop.QueryRowContext(ctx, `SELECT id FROM group_plans WHERE group_id=? AND source_plan_id=? AND active=1`, group, plan).Scan(&groupPlan); err != nil {
		return 0, errConflict
	}
	return s.checkoutGroupPlan(ctx, customer, groupPlan, group, mmk, key, now)
}

// checkoutGroupPreV18 keeps the legacy test/restore compatibility path for a
// database that has not yet run the v18 group-offer migration. Production
// startup migrates before mounting customer routes; v18 requests cannot reach
// this global-catalog fallback.
func (s financeStore) checkoutGroupPreV18(ctx context.Context, customer, plan, mmk, group int64, key string, now time.Time) (int64, error) {
	if s.capacity == nil {
		return 0, errCapacityUnavailable
	}
	id := fmt.Sprintf("checkout:%d:%s", customer, key)
	replay := func() (int64, error) {
		var order, oldPlan, oldPrice, oldGroup int64
		err := s.shop.QueryRowContext(ctx, `SELECT o.id,o.plan_id,o.amount,coalesce(d.group_id,0)
			FROM orders o LEFT JOIN allocation_decisions d ON d.operation_id=o.checkout_token WHERE o.checkout_token=? AND o.user_id=?`, id, customer).
			Scan(&order, &oldPlan, &oldPrice, &oldGroup)
		if err != nil {
			return 0, err
		}
		if oldPlan != plan || oldPrice != mmk || oldGroup != group {
			return 0, errConflict
		}
		return order, nil
	}
	if order, err := replay(); !errors.Is(err, sql.ErrNoRows) {
		return order, err
	}
	client, err := operationUUID()
	if err != nil {
		return 0, err
	}
	var name string
	if err := s.shop.QueryRowContext(ctx, "SELECT coalesce(name,'') FROM users WHERE id=?", customer).Scan(&name); err != nil {
		return 0, err
	}
	stable := hashText(id)
	email := assignedClientEmail(name, customer, stable)
	stamp := now.UTC().Format(time.RFC3339Nano)
	var order int64
	err = s.capacity.allocateInGroup(ctx, group, id, client, email, func(c *sql.Conn, panel, inbound int64) error {
		var err error
		order, err = writeCheckoutOrder(ctx, c, customer, plan, mmk, id, stamp)
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_provisioning_operations
			(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id)
			VALUES(?,?,?,?,?,'reserved',?,?,?)`, id, order, client, panel, inbound, stamp, email, "s"+stable[:31])
		return err
	})
	if errors.Is(err, errAllocationExists) {
		return replay()
	}
	if err != nil {
		if order, replayErr := replay(); !errors.Is(replayErr, sql.ErrNoRows) {
			return order, replayErr
		}
		return 0, err
	}
	return order, nil
}

// checkoutGroupPlan charges and snapshots the server-authoritative group offer.
// quotedMMK is optional; when supplied it is only a stale-quote check and never
// the source of the charged amount.
func (s financeStore) checkoutGroupPlan(ctx context.Context, customer, groupPlan, group, quotedMMK int64, key string, now time.Time) (int64, error) {
	return s.checkoutGroupPlanInternal(ctx, customer, groupPlan, group, quotedMMK, key, now)
}

func (s financeStore) checkoutGroupPlanInternal(ctx context.Context, customer, groupPlan, group, quotedMMK int64, key string, now time.Time) (int64, error) {
	if customer < 1 || groupPlan < 1 || group < 1 || quotedMMK < 1 || strings.TrimSpace(key) != key || len(key) < 1 || len(key) > 128 {
		return 0, errInvalid
	}
	if s.capacity == nil {
		return 0, errCapacityUnavailable
	}
	id := fmt.Sprintf("checkout:%d:%s", customer, key)
	replay := func() (int64, error) {
		var order, oldGroupPlan, oldPrice, oldGroup int64
		err := s.shop.QueryRowContext(ctx, `SELECT o.id,coalesce(o.group_plan_id,0),o.amount,coalesce(o.server_group_id,0)
			FROM orders o WHERE o.checkout_token=? AND o.user_id=?`, id, customer).Scan(&order, &oldGroupPlan, &oldPrice, &oldGroup)
		if err != nil {
			return 0, err
		}
		if oldGroupPlan != groupPlan || oldGroup != group || (quotedMMK > 0 && oldPrice != quotedMMK) {
			return 0, errConflict
		}
		return order, nil
	}
	if order, err := replay(); !errors.Is(err, sql.ErrNoRows) {
		return order, err
	}
	var offerGroup int64
	if err := s.shop.QueryRowContext(ctx, `SELECT group_id FROM group_plans WHERE id=? AND active=1`, groupPlan).Scan(&offerGroup); err != nil {
		return 0, errConflict
	}
	if offerGroup != group {
		return 0, errConflict
	}
	client, err := operationUUID()
	if err != nil {
		return 0, err
	}
	var name string
	if err := s.shop.QueryRowContext(ctx, "SELECT coalesce(name,'') FROM users WHERE id=?", customer).Scan(&name); err != nil {
		return 0, err
	}
	stable := hashText(id)
	email := assignedClientEmail(name, customer, stable)
	stamp := now.UTC().Format(time.RFC3339Nano)
	var order int64
	err = s.capacity.allocateInGroup(ctx, group, id, client, email, func(c *sql.Conn, panel, inbound int64) error {
		var err error
		order, err = writeGroupPlanOrder(ctx, c, customer, groupPlan, group, quotedMMK, id, stamp)
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_provisioning_operations
			(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id)
			VALUES(?,?,?,?,?,'reserved',?,?,?)`, id, order, client, panel, inbound, stamp, email, "s"+stable[:31])
		return err
	})
	if errors.Is(err, errAllocationExists) {
		return replay()
	}
	if err != nil {
		if order, replayErr := replay(); !errors.Is(replayErr, sql.ErrNoRows) {
			return order, replayErr
		}
		return 0, err
	}
	return order, nil
}

func writeGroupPlanOrder(ctx context.Context, c *sql.Conn, customer, groupPlan, group, quotedMMK int64, id, stamp string) (int64, error) {
	var name, quota string
	var price, days, devices int64
	var source sql.NullInt64
	var active bool
	var groupStatus string
	if err := c.QueryRowContext(ctx, `SELECT gp.name,gp.quota_gb,gp.price_mmk,gp.validity_days,gp.device_limit,gp.source_plan_id,gp.active,g.status
		FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id WHERE gp.id=? AND gp.group_id=?`, groupPlan, group).
		Scan(&name, &quota, &price, &days, &devices, &source, &active, &groupStatus); err != nil {
		return 0, err
	}
	if !active || groupStatus != "active" || (quotedMMK > 0 && quotedMMK != price) || days <= 0 || days > 3650 || devices <= 0 {
		return 0, errConflict
	}
	modes, err := readUnlimitedTerms(ctx, c, "group_plans", groupPlan)
	if err != nil {
		return 0, err
	}
	if _, _, err = termValues(quota, days, modes); err != nil {
		return 0, errInvalid
	}
	var planID any
	if source.Valid {
		planID = source.Int64
	}
	row, err := c.ExecContext(ctx, `INSERT INTO orders(user_id,plan,months,devices,amount,status,created,plan_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token,server_group_id,group_plan_id)
		VALUES(?,?,0,?,?,'awaiting_admin',?,?,?,?,?,?,?,?,?)`, customer, name, devices, price, stamp, planID, quota, days, price, devices, id, group, groupPlan)
	if err != nil {
		return 0, err
	}
	order, err := row.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err = setUnlimitedTerms(ctx, c, "orders", order, modes); err != nil {
		return 0, err
	}
	ledger, err := changeWallet(ctx, c, customer, -price, 0, "Order funds reserved", stamp)
	if err != nil {
		return 0, err
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, id, "reservation", order, 0, -price, "Order funds reserved", stamp, ledger); err != nil {
		return 0, err
	}
	return order, nil
}
