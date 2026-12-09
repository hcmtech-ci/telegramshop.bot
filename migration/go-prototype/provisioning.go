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

func migrateProvisioning(ctx context.Context, shop *sql.DB) error {
	if err := migrateFinance(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version == 3 {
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

type provisionOperation struct {
	ID, ClientID, State                   string
	OrderID, PanelID, InboundID           int64
	QuotaBytes, ValidityDays, DeviceLimit int64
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

type issuedClient struct {
	ID              string `json:"uuid"`
	Email           string `json:"email"`
	SubID           string `json:"sub_id,omitempty"`
	SubscriptionURL string `json:"subscription_url,omitempty"`
	URI             string `json:"uri,omitempty"`
}

func (i issuedClient) validFor(op provisionOperation) bool {
	return i.ID == op.ClientID && i.Email != "" && len(i.Email) <= 256 && (i.URI != "" || i.SubscriptionURL != "") && len(i.URI) <= 8192 && len(i.SubscriptionURL) <= 8192 && len(i.SubID) <= 256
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
	if customer < 1 || plan < 1 || quotedMMK < 1 || strings.TrimSpace(key) != key || len(key) < 1 || len(key) > 128 {
		return 0, errInvalid
	}
	id := fmt.Sprintf("checkout:%d:%s", customer, key)
	var order int64
	err := financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var existingPlan, existingAmount int64
		err := c.QueryRowContext(ctx, "SELECT id,plan_id,amount FROM orders WHERE checkout_token=? AND user_id=?", id, customer).Scan(&order, &existingPlan, &existingAmount)
		if err == nil {
			if existingPlan != plan || existingAmount != quotedMMK {
				return errConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var name, quota string
		var price, days, devices int64
		if err := c.QueryRowContext(ctx, "SELECT name,quota_gb,price_mmk,validity_days,device_limit FROM shop_plans WHERE id=? AND active=1", plan).Scan(&name, &quota, &price, &days, &devices); err != nil {
			return err
		}
		if price != quotedMMK || days <= 0 || days > 3652059 || devices <= 0 {
			return errConflict
		}
		if _, err := quotaFromGB(quota); err != nil {
			return err
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		client, err := operationUUID()
		if err != nil {
			return err
		}
		row, err := c.ExecContext(ctx, `INSERT INTO orders(user_id,plan,months,devices,amount,status,created,plan_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token)
		 VALUES(?,?,0,?,?,'awaiting_admin',?,?,?,?,?,?,?)`, customer, name, devices, price, stamp, plan, quota, days, price, devices, id)
		if err != nil {
			return err
		}
		order, err = row.LastInsertId()
		if err != nil {
			return err
		}
		ledger, err := changeWallet(ctx, c, customer, -price, 0, "Order funds reserved", stamp)
		if err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, id, "reservation", order, 0, -price, "Order funds reserved", stamp, ledger); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,state,updated_at) VALUES(?,?,?,'reserved',?)`, id, order, client, stamp)
		return err
	})
	if err != nil {
		return 0, err
	}
	return order, nil
}

func (s financeStore) processProvision(ctx context.Context, token string, order, panel, inbound int64, reconcile bool, remote provisionRemote, now time.Time) error {
	if order < 1 || remote == nil || (!reconcile && (panel < 1 || inbound < 1)) {
		return errInvalid
	}
	var op provisionOperation
	var actor, telegram int64
	stamp := now.UTC().Format(time.RFC3339Nano)
	err := financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var err error
		actor, telegram, err = s.financialActor(ctx, token, "keys", now)
		if err != nil {
			return err
		}
		verified, err := s.security.recentVerification(ctx, token, now)
		if err != nil || !verified {
			return errInvalid
		}
		op.OrderID = order
		if err := c.QueryRowContext(ctx, `SELECT operation_id,client_id,state,coalesce(panel_id,0),coalesce(inbound_id,0) FROM go_provisioning_operations WHERE order_id=?`, order).Scan(&op.ID, &op.ClientID, &op.State, &op.PanelID, &op.InboundID); err != nil {
			return err
		}
		if op.State == "completed" || op.State == "refunded" {
			return nil
		}
		var quota string
		if err := c.QueryRowContext(ctx, `SELECT quota_gb,validity_days,device_limit FROM orders WHERE id=?`, order).Scan(&quota, &op.ValidityDays, &op.DeviceLimit); err != nil {
			return err
		}
		op.QuotaBytes, err = quotaFromGB(quota)
		if err != nil || op.ValidityDays < 1 || op.DeviceLimit < 1 {
			return errInvalid
		}
		if reconcile {
			if op.State != "unknown" {
				return errConflict
			}
		} else {
			if op.State != "reserved" {
				return errConflict
			}
			var enabled int
			if err := c.QueryRowContext(ctx, `SELECT enabled FROM panels WHERE id=?`, panel).Scan(&enabled); err != nil || enabled != 1 {
				return errInvalid
			}
			op.PanelID, op.InboundID = panel, inbound
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state='working',panel_id=?,inbound_id=?,updated_at=? WHERE order_id=?`, op.PanelID, op.InboundID, stamp, order); err != nil {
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
			entry, err := changeWallet(ctx, c, customer, amount, telegram, "Confirmed provisioning failure refund", stamp)
			if err != nil {
				return err
			}
			ledger = entry
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state=?,updated_at=? WHERE order_id=?`, target, stamp, op.OrderID); err != nil {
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
		_, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state='unknown',updated_at=? WHERE state='working'`, now.UTC().Format(time.RFC3339Nano))
		return err
	})
}

func (s financeStore) cancelReservedOrder(ctx context.Context, token string, order int64, now time.Time) error {
	if order < 1 {
		return errInvalid
	}
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		actor, telegram, err := s.financialActor(ctx, token, "keys", now)
		if err != nil {
			return err
		}
		if allowed, err := s.security.recentVerification(ctx, token, now); err != nil || !allowed {
			return errInvalid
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
		stamp := now.UTC().Format(time.RFC3339Nano)
		ledger, err := changeWallet(ctx, c, customer, amount, telegram, "Cancelled before provisioning", stamp)
		if err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state='refunded',updated_at=? WHERE order_id=?`, stamp, order); err != nil {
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
