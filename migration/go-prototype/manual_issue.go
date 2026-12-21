package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type manualIssueQuote struct {
	unlimitedTerms
	Nonce       string `json:"nonce"`
	UserID      int64  `json:"user_id"`
	Name        string `json:"name"`
	Username    string `json:"username"`
	PlanID      int64  `json:"plan_id"`
	GroupPlanID int64  `json:"group_plan_id,omitempty"`
	Plan        string `json:"plan"`
	QuotaGB     string `json:"quota_gb"`
	Days        int64  `json:"days"`
	Devices     int64  `json:"devices"`
	Price       int64  `json:"price_mmk"`
	Amount      int64  `json:"amount_mmk"`
	GroupID     int64  `json:"group_id,omitempty"`
	PanelID     int64  `json:"panel_id"`
	Inbound     int64  `json:"inbound_id"`
}

func (q manualIssueQuote) validate() error {
	if q.Nonce == "" || len(q.Nonce) > 96 || strings.TrimSpace(q.Nonce) != q.Nonce || q.UserID < 1 || !cleanPanelText(q.Name, 160) || q.Plan == "" || !cleanPanelText(q.Plan, 160) || q.Days < 1 || q.Days > 3652059 || q.Devices < 1 || q.Devices > 10000 || q.Price < 0 || q.Amount < 0 || q.Amount != 0 && q.Amount != q.Price || q.GroupID < 0 || q.GroupID == 0 && (q.PanelID < 1 || q.Inbound < 1) || q.GroupID > 0 && (q.PanelID != 0 || q.Inbound != 0) {
		return errInvalid
	}
	if _, _, err := termValues(q.QuotaGB, q.Days, q.unlimitedTerms); err != nil {
		return errInvalid
	}
	if q.GroupPlanID < 0 || q.GroupPlanID > 0 && (q.GroupID < 1 || q.PlanID != 0) || q.PlanID < 0 || q.Username != "" && (len(q.Username) > 64 || strings.TrimSpace(q.Username) != q.Username || strings.ContainsAny(q.Username, "\x00\r\n")) {
		return errInvalid
	}
	return nil
}

func (s financeStore) previewManualIssue(ctx context.Context, token string, quote manualIssueQuote, now time.Time, telegramActor ...int64) (int64, error) {
	if len(telegramActor) > 0 && (quote.PlanID > 0 || quote.GroupPlanID > 0) {
		table, id := "shop_plans", quote.PlanID
		if quote.GroupPlanID > 0 {
			table, id = "group_plans", quote.GroupPlanID
		}
		m, e := readUnlimitedTerms(ctx, s.shop, table, id)
		if e != nil {
			return 0, e
		}
		quote.unlimitedTerms = m
	}
	if quote.PlanID == 0 && quote.GroupPlanID == 0 && (quote.UnlimitedData || quote.UnlimitedValidity) {
		return 0, errInvalid
	}
	if err := quote.validate(); err != nil {
		return 0, err
	}
	var issueID int64
	err := financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var actor int64
		if len(telegramActor) > 0 {
			if len(telegramActor) != 1 {
				return errInvalid
			}
			account, err := s.security.authorizeTelegram(ctx, telegramActor[0], "keys")
			if err != nil {
				return errInvalid
			}
			actor = account.ID
		} else {
			var err error
			actor, _, err = s.financialActor(ctx, token, "keys", now)
			if err != nil {
				return err
			}
		}
		encoded, err := json.Marshal(quote)
		if err != nil {
			return err
		}
		var priorActor int64
		var priorQuote string
		err = c.QueryRowContext(ctx, `SELECT id,actor_id,quote FROM manual_key_issues WHERE nonce=?`, quote.Nonce).Scan(&issueID, &priorActor, &priorQuote)
		if err == nil {
			if priorActor != actor || priorQuote != string(encoded) {
				return errConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		at := now.UTC().Format(time.RFC3339Nano)
		result, err := c.ExecContext(ctx, `INSERT INTO manual_key_issues(nonce,actor_id,quote,status,created_at) VALUES(?,?,?,'draft',?)`, quote.Nonce, actor, string(encoded), at)
		if err != nil {
			return err
		}
		issueID, err = result.LastInsertId()
		if err != nil {
			return err
		}
		return addManualIssueAudit(ctx, c, s.security, issueID, actor, "previewed", at)
	})
	return issueID, err
}

func addManualIssueAudit(ctx context.Context, c *sql.Conn, security securityStore, issueID, actor int64, action, at string) error {
	var role, username string
	if err := security.db.QueryRowContext(ctx, `SELECT role,username FROM admin_accounts WHERE id=?`, actor).Scan(&role, &username); err != nil {
		return errPanelAuth
	}
	_, err := c.ExecContext(ctx, `INSERT INTO manual_key_issue_audit(issue_id,actor_id,actor_role,actor_username,action,created_at) VALUES(?,?,?,?,?,?)`, issueID, actor, role, username, action, at)
	return err
}

func (s financeStore) reserveManualIssue(ctx context.Context, token string, issueID int64, now time.Time, telegramActor ...int64) (manualIssueQuote, int64, string, error) {
	var quote manualIssueQuote
	var orderID int64
	var state string
	var capacityRemote *remotePanelCapacity
	var groupQuote manualIssueQuote
	var groupClient string
	var selectedPanel, selectedInbound int64
	if s.capacity != nil {
		var encoded string
		var existingOrder int64
		if err := s.shop.QueryRowContext(ctx, `SELECT quote,status,coalesce(order_id,0) FROM manual_key_issues WHERE id=?`, issueID).Scan(&encoded, &state, &existingOrder); err != nil {
			return quote, 0, "", err
		}
		if state == "draft" {
			if json.Unmarshal([]byte(encoded), &quote) != nil || quote.validate() != nil {
				return quote, 0, "", errInvalid
			}
			if quote.GroupID > 0 {
				groupQuote = quote
				if len(telegramActor) == 1 {
					if _, err := s.security.authorizeTelegram(ctx, telegramActor[0], "keys"); err != nil {
						return quote, 0, state, errInvalid
					}
				} else {
					actor, _, err := s.financialActor(ctx, token, "keys", now)
					verified, verifyErr := s.security.recentVerification(ctx, token, now)
					var owned bool
					if err != nil || verifyErr != nil || !verified || s.shop.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM manual_key_issues WHERE id=? AND actor_id=?)", issueID, actor).Scan(&owned) != nil || !owned {
						return quote, 0, state, errInvalid
					}
				}
				var err error
				groupClient, err = operationUUID()
				if err != nil {
					return quote, 0, state, err
				}
			} else {
				remote, err := s.capacity.remote(ctx, quote.PanelID)
				if err != nil || now.Before(remote.ReadAt) || now.Sub(remote.ReadAt) > capacityFreshness {
					return quote, 0, state, errCapacityUnavailable
				}
				if _, err := s.capacity.buildView(ctx, remote); err != nil {
					return quote, 0, state, errCapacityUnavailable
				}
				capacityRemote = &remote
			}
		}
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	claim := func(c *sql.Conn) error {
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
			verified, verifyErr := s.security.recentVerification(ctx, token, now)
			if verifyErr != nil || !verified {
				return errInvalid
			}
		}
		var quoteJSON string
		if err := c.QueryRowContext(ctx, `SELECT quote,status,coalesce(order_id,0) FROM manual_key_issues WHERE id=? AND actor_id=?`, issueID, actor).Scan(&quoteJSON, &state, &orderID); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(quoteJSON), &quote); err != nil || quote.validate() != nil {
			return errInvalid
		}
		if state != "draft" {
			if orderID > 0 {
				if quote.GroupID > 0 {
					return c.QueryRowContext(ctx, "SELECT panel_id,inbound_id FROM go_provisioning_operations WHERE order_id=?", orderID).Scan(&quote.PanelID, &quote.Inbound)
				}
				return nil
			}
			return errConflict
		}
		if quote.GroupPlanID > 0 {
			var name, quota string
			var days, price, devices int64
			if err := c.QueryRowContext(ctx, `SELECT name,quota_gb,validity_days,price_mmk,device_limit FROM group_plans WHERE id=? AND group_id=? AND active=1`, quote.GroupPlanID, quote.GroupID).Scan(&name, &quota, &days, &price, &devices); err != nil || name != quote.Plan || quota != quote.QuotaGB || days != quote.Days || devices != quote.Devices || quote.Price != price || quote.Amount != 0 && quote.Amount != price {
				return errConflict
			}
		}
		if quote.PlanID > 0 {
			var name, quota string
			var days, price, devices int64
			if err := c.QueryRowContext(ctx, `SELECT name,quota_gb,validity_days,price_mmk,device_limit FROM shop_plans WHERE id=? AND active=1`, quote.PlanID).Scan(&name, &quota, &days, &price, &devices); err != nil || name != quote.Plan || quota != quote.QuotaGB || days != quote.Days || devices != quote.Devices || quote.Price != price || quote.Amount != 0 && quote.Amount != price {
				return errConflict
			}
		}
		if quote.GroupPlanID > 0 || quote.PlanID > 0 {
			table, id := "shop_plans", quote.PlanID
			if quote.GroupPlanID > 0 {
				table, id = "group_plans", quote.GroupPlanID
			}
			m, e := readUnlimitedTerms(ctx, c, table, id)
			if e != nil || m != quote.unlimitedTerms {
				return errConflict
			}
		}
		if quote.GroupID > 0 {
			if quote != groupQuote || selectedPanel < 1 || selectedInbound < 1 {
				return errCapacityUnavailable
			}
			quote.PanelID, quote.Inbound = selectedPanel, selectedInbound
		}
		var enabled int
		if stopErr := emergencyGuard(ctx, c, quote.PanelID); stopErr != nil {
			return stopErr
		}
		if err := c.QueryRowContext(ctx, `SELECT enabled FROM panels WHERE id=?`, quote.PanelID).Scan(&enabled); err != nil || enabled != 1 {
			return errInvalid
		}
		clientID := groupClient
		var err error
		if clientID == "" {
			clientID, err = operationUUID()
		}
		if err != nil {
			return err
		}
		email := assignedClientEmail(quote.Name, quote.UserID, hashText("manual:"+quote.Nonce))
		subscriptionID := "s" + hashText("manual:" + quote.Nonce)[:31]
		if capacityRemote != nil {
			if err := reserveCapacityTx(ctx, c, *capacityRemote, "manual:"+quote.Nonce, quote.Inbound, clientID, email, now); err != nil {
				return err
			}
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO users(id,name,username,created) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING`, quote.UserID, quote.Name, quote.Username, stamp); err != nil {
			return err
		}
		row, err := c.ExecContext(ctx, `INSERT INTO orders(user_id,plan,months,devices,amount,status,created,plan_id,quota_gb,validity_days,price_mmk,device_limit,panel_id,inbound_id,checkout_token) VALUES(?,?,0,?,?,'awaiting_admin',?,?,?,?,?,?,?,?,?)`, quote.UserID, quote.Plan, quote.Devices, quote.Amount, stamp, nullablePositive(quote.PlanID), quote.QuotaGB, quote.Days, quote.Price, quote.Devices, quote.PanelID, quote.Inbound, "manual:"+quote.Nonce)
		if err != nil {
			return err
		}
		orderID, err = row.LastInsertId()
		if err != nil {
			return err
		}
		if err := setUnlimitedTerms(ctx, c, "orders", orderID, quote.unlimitedTerms); err != nil {
			return err
		}
		if quote.GroupID > 0 {
			if _, err := c.ExecContext(ctx, "UPDATE orders SET server_group_id=?,group_plan_id=? WHERE id=?", quote.GroupID, nullablePositive(quote.GroupPlanID), orderID); err != nil {
				return err
			}
		}
		if quote.Amount > 0 {
			ledger, err := changeWallet(ctx, c, quote.UserID, -quote.Amount, telegram, fmt.Sprintf("Manual key #%d reserved", issueID), stamp)
			if err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, "manual:"+quote.Nonce, "manual_reservation", orderID, actor, quote.Amount, "Admin manual key issuance", stamp, ledger); err != nil {
				return err
			}
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id) VALUES(?,?,?,?,?,'reserved',?,?,?)`, "manual:"+quote.Nonce, orderID, clientID, quote.PanelID, quote.Inbound, stamp, email, subscriptionID); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE manual_key_issues SET status='reserved',order_id=? WHERE id=? AND status='draft'`, orderID, issueID); err != nil {
			return err
		}
		return addManualIssueAudit(ctx, c, s.security, issueID, actor, "reserved", stamp)
	}
	var err error
	if groupQuote.GroupID == 0 {
		err = financeTransaction(ctx, s.shop, claim)
	} else {
		op := "manual:" + groupQuote.Nonce
		email := assignedClientEmail(groupQuote.Name, groupQuote.UserID, hashText(op))
		err = s.capacity.allocateInGroup(ctx, groupQuote.GroupID, op, groupClient, email, func(c *sql.Conn, panel, inbound int64) error {
			selectedPanel, selectedInbound = panel, inbound
			return claim(c)
		})
		if errors.Is(err, errAllocationExists) {
			err = financeTransaction(ctx, s.shop, claim)
		}
	}
	return quote, orderID, state, err
}

func nullablePositive(value int64) any {
	if value <= 0 {
		return nil
	}
	return value
}

func (s financeStore) syncManualIssue(ctx context.Context, orderID int64, now time.Time) error {
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var issueID, actor int64
		var status string
		err := c.QueryRowContext(ctx, `SELECT id,actor_id,status FROM manual_key_issues WHERE order_id=?`, orderID).Scan(&issueID, &actor, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var operation string
		if err := c.QueryRowContext(ctx, `SELECT state FROM go_provisioning_operations WHERE order_id=?`, orderID).Scan(&operation); err != nil {
			return err
		}
		next, action := status, ""
		switch operation {
		case "completed":
			next, action = "issued", "issued"
		case "unknown", "working":
			next, action = "uncertain", "reconciliation_required"
		case "refunded":
			next, action = "cancelled", "refunded"
		}
		if next == status {
			return nil
		}
		at := now.UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `UPDATE manual_key_issues SET status=? WHERE id=?`, next, issueID); err != nil {
			return err
		}
		return addManualIssueAudit(ctx, c, s.security, issueID, actor, action, at)
	})
}
