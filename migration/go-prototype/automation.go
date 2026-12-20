package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var errAutomationTriggerNotReached = errors.New("automation trigger is no longer satisfied")
var errAutomationAuthorizationRevoked = errors.New("automation authorization is no longer active")

// E+07 schema. No automation is active by default. Mandates preserve the exact
// customer-approved terms; execution rows are immutable snapshots plus a
// durable state machine. Plans keep append-only pricing revisions.
const automationDDL = `
CREATE TABLE IF NOT EXISTS go_automation_policy (
	id INTEGER PRIMARY KEY CHECK(id=1), enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
	purchase_enabled INTEGER NOT NULL DEFAULT 0 CHECK(purchase_enabled IN (0,1)),
	renewal_enabled INTEGER NOT NULL DEFAULT 0 CHECK(renewal_enabled IN (0,1)),
	max_retries INTEGER NOT NULL DEFAULT 2 CHECK(max_retries BETWEEN 0 AND 5),
	retry_cooldown_minutes INTEGER NOT NULL DEFAULT 60 CHECK(retry_cooldown_minutes BETWEEN 15 AND 10080),
	min_frequency_minutes INTEGER NOT NULL DEFAULT 1440 CHECK(min_frequency_minutes BETWEEN 1440 AND 525600),
	max_frequency_minutes INTEGER NOT NULL DEFAULT 525600 CHECK(max_frequency_minutes BETWEEN 1440 AND 525600),
	max_per_execution_mmk INTEGER NOT NULL DEFAULT 1000000000000 CHECK(max_per_execution_mmk BETWEEN 1 AND 1000000000000),
	max_spending_limit_mmk INTEGER NOT NULL DEFAULT 1000000000000 CHECK(max_spending_limit_mmk BETWEEN 1 AND 1000000000000),
	max_execution_count INTEGER NOT NULL DEFAULT 365 CHECK(max_execution_count BETWEEN 1 AND 365),
	missed_schedule_policy TEXT NOT NULL DEFAULT 'skip' CHECK(missed_schedule_policy='skip'), updated_at TEXT NOT NULL);
INSERT OR IGNORE INTO go_automation_policy(id,enabled,updated_at) VALUES(1,0,'');
ALTER TABLE key_renewals ADD COLUMN automation_execution_id TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_renewal_automation_execution ON key_renewals(automation_execution_id) WHERE automation_execution_id IS NOT NULL;
CREATE TABLE IF NOT EXISTS group_plan_price_revisions (
	id INTEGER PRIMARY KEY, group_plan_id INTEGER NOT NULL,
	revision INTEGER NOT NULL CHECK(revision>0), name TEXT NOT NULL, quota_gb TEXT NOT NULL,
	validity_days INTEGER NOT NULL, price_mmk INTEGER NOT NULL, device_limit INTEGER NOT NULL,
	created_at TEXT NOT NULL, UNIQUE(group_plan_id,revision));
INSERT OR IGNORE INTO group_plan_price_revisions(group_plan_id,revision,name,quota_gb,validity_days,price_mmk,device_limit,created_at)
SELECT id,1,name,quota_gb,validity_days,price_mmk,device_limit,updated_at FROM group_plans;
CREATE TABLE IF NOT EXISTS go_automation_mandates (
	id TEXT PRIMARY KEY CHECK(length(id) BETWEEN 16 AND 128), customer_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
	idempotency_key TEXT NOT NULL CHECK(length(idempotency_key) BETWEEN 16 AND 128), request_hash TEXT NOT NULL CHECK(length(request_hash)=64),
	kind TEXT NOT NULL CHECK(kind IN ('purchase','renewal')), key_kind TEXT NOT NULL DEFAULT '' CHECK(key_kind IN ('','o','f')),
	key_id INTEGER NOT NULL DEFAULT 0 CHECK(key_id>=0), group_id INTEGER NOT NULL REFERENCES server_groups(id) ON DELETE RESTRICT,
	group_plan_id INTEGER NOT NULL REFERENCES group_plans(id) ON DELETE RESTRICT, plan_revision INTEGER NOT NULL CHECK(plan_revision>0),
	approved_price_mmk INTEGER NOT NULL CHECK(approved_price_mmk>0), quota_gb TEXT NOT NULL, validity_days INTEGER NOT NULL,
	device_limit INTEGER NOT NULL, trigger_kind TEXT NOT NULL CHECK(trigger_kind IN ('schedule','expiry','quota','expiry_or_quota')),
	data_policy TEXT NOT NULL DEFAULT 'add' CHECK(data_policy IN ('add','replace')),
	time_policy TEXT NOT NULL DEFAULT 'add' CHECK(time_policy IN ('add','replace')),
	frequency_minutes INTEGER NOT NULL CHECK(frequency_minutes BETWEEN 1440 AND 525600), trigger_value INTEGER NOT NULL DEFAULT 0 CHECK(trigger_value BETWEEN 0 AND 100),
	max_per_execution_mmk INTEGER NOT NULL CHECK(max_per_execution_mmk>0), spending_limit_mmk INTEGER NOT NULL CHECK(spending_limit_mmk>0),
	max_executions INTEGER NOT NULL CHECK(max_executions BETWEEN 1 AND 365), notification_enabled INTEGER NOT NULL DEFAULT 1 CHECK(notification_enabled IN (0,1)),
	state TEXT NOT NULL CHECK(state IN ('active','disabled','suspended','revoked')), revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
	consent_text_hash TEXT NOT NULL, consented_at TEXT NOT NULL, revoked_at TEXT, next_eligible_at TEXT NOT NULL,
	last_result TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
	UNIQUE(customer_id,idempotency_key),
	CHECK((kind='purchase' AND key_kind='' AND key_id=0) OR (kind='renewal' AND key_kind IN ('o','f') AND key_id>0)));
CREATE INDEX IF NOT EXISTS idx_automation_due ON go_automation_mandates(state,next_eligible_at,kind);
CREATE INDEX IF NOT EXISTS idx_automation_customer ON go_automation_mandates(customer_id,state);
CREATE UNIQUE INDEX IF NOT EXISTS idx_automation_one_active_key ON go_automation_mandates(customer_id,key_kind,key_id)
	WHERE kind='renewal' AND state IN ('active','suspended');
CREATE TABLE IF NOT EXISTS go_automation_executions (
	id TEXT PRIMARY KEY, mandate_id TEXT NOT NULL REFERENCES go_automation_mandates(id) ON DELETE RESTRICT,
	mandate_revision INTEGER NOT NULL, customer_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
	kind TEXT NOT NULL CHECK(kind IN ('purchase','renewal')), operation_id TEXT NOT NULL UNIQUE,
	state TEXT NOT NULL CHECK(state IN ('claimed','completed','failed','suspended','uncertain')),
	amount_mmk INTEGER NOT NULL CHECK(amount_mmk>=0), snapshot_json TEXT NOT NULL, order_id INTEGER, renewal_id INTEGER,
	claimed_at TEXT NOT NULL, completed_at TEXT, next_attempt_at TEXT, attempt_count INTEGER NOT NULL DEFAULT 0 CHECK(attempt_count>=0),
	last_error_code TEXT NOT NULL DEFAULT '', UNIQUE(mandate_id,claimed_at));
CREATE INDEX IF NOT EXISTS idx_automation_execution_mandate ON go_automation_executions(mandate_id,claimed_at DESC);
CREATE TABLE IF NOT EXISTS go_automation_audit (
	id INTEGER PRIMARY KEY, mandate_id TEXT NOT NULL, customer_id INTEGER NOT NULL, actor_type TEXT NOT NULL CHECK(actor_type IN ('customer','admin','system')),
	actor_id INTEGER NOT NULL, action TEXT NOT NULL, details_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_automation_audit_customer ON go_automation_audit(customer_id,id);
`

func migrateAutomation(ctx context.Context, shop *sql.DB) error {
	if err := migrateGroupPlans(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		before, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if before.version == 18 {
			if _, err := c.ExecContext(ctx, automationDDL+" PRAGMA user_version=19"); err != nil {
				return err
			}
			before, err = identifySchema(ctx, c, "shop.sqlite3")
			if err != nil {
				return err
			}
		}
		if before.version != 19 && before.version != 20 {
			return fmt.Errorf("automation migration requires shop schema 18, found %d", before.version)
		}
		if err := disableLegacyRecurringPurchases(ctx, c, automationNow(time.Now().UTC())); err != nil {
			return err
		}
		// This catalog entry existed only to configure recurring purchase
		// mandate terms and is not part of the renewal UI.
		if _, err := c.ExecContext(ctx, `DELETE FROM bot_message_templates WHERE template_key='automation_terms_purchase'`); err != nil {
			return err
		}
		if before.version == 19 {
			if _, err := c.ExecContext(ctx, "PRAGMA user_version=20"); err != nil {
				return err
			}
		}
		after, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if after.version != 20 {
			return errors.New("automation migration did not advance schema")
		}
		return integrity(ctx, c, "main")
	})
}

// disableLegacyRecurringPurchases is an idempotent data migration and runtime
// guard. Historical mandate and execution rows remain available for audit.
// Reserved, not-yet-sent purchases are refunded atomically; any operation that
// may have reached 3x-UI remains uncertain and retains its reservation.
func disableLegacyRecurringPurchases(ctx context.Context, c *sql.Conn, stamp string) error {
	rows, err := c.QueryContext(ctx, `SELECT e.id,e.mandate_id,e.customer_id,e.operation_id,e.state,
		coalesce(e.order_id,o.id,0),coalesce(o.amount,0),coalesce(o.status,''),coalesce(p.state,'')
		FROM go_automation_executions e JOIN go_automation_mandates m ON m.id=e.mandate_id
		LEFT JOIN orders o ON o.checkout_token=e.operation_id AND o.user_id=e.customer_id
		LEFT JOIN go_provisioning_operations p ON p.order_id=coalesce(e.order_id,o.id)
		WHERE m.kind='purchase' AND e.state IN ('claimed','failed') ORDER BY e.claimed_at,e.id`)
	if err != nil {
		return err
	}
	type pending struct {
		id, mandate, operation, executionState, orderStatus, operationState string
		customer, order, amount                                             int64
	}
	items := []pending{}
	for rows.Next() {
		var item pending
		if err := rows.Scan(&item.id, &item.mandate, &item.customer, &item.operation, &item.executionState, &item.order, &item.amount, &item.orderStatus, &item.operationState); err != nil {
			_ = rows.Close()
			return err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, item := range items {
		state, reason := "suspended", "recurring_purchase_removed"
		switch {
		case item.order == 0:
			// Checkout creation and wallet reservation are one transaction, so
			// absence of its order means no debit or remote operation exists.
		case item.operationState == "reserved" && item.amount > 0 && (item.orderStatus == "awaiting_admin" || item.orderStatus == "provisioning"):
			var actionExists int
			actionID := "finish:" + item.operation
			if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM go_financial_actions WHERE id=?)`, actionID).Scan(&actionExists); err != nil {
				return err
			}
			if actionExists != 0 {
				return fmt.Errorf("legacy purchase refund state is ambiguous for execution %s", item.id)
			}
			ledgerID, err := changeWallet(ctx, c, item.customer, item.amount, 0, "Recurring purchase removed before provisioning", stamp)
			if err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `UPDATE go_provisioning_operations SET state='refunded',updated_at=? WHERE order_id=? AND state='reserved'`, stamp, item.order); err != nil {
				return err
			}
			if err := setReservationState(ctx, c, item.operation, "released", stamp); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `UPDATE orders SET status='cancelled' WHERE id=? AND status IN ('awaiting_admin','provisioning')`, item.order); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, actionID, "refunded", item.order, 0, item.amount, "Recurring purchase removed before provisioning", stamp, ledgerID); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_financial_notifications(action_id,customer_id,kind,created_at) VALUES(?,?,?,?)`, actionID, item.customer, "cancelled", stamp); err != nil {
				return err
			}
			reason = "recurring_purchase_removed_refunded"
		case item.operationState == "completed" && item.orderStatus == "completed":
			state, reason = "completed", "completed_before_recurring_purchase_removal"
		case item.operationState == "refunded":
			state, reason = "failed", "refunded_before_recurring_purchase_removal"
		default:
			state, reason = "uncertain", "recurring_purchase_removed_reconciliation_required"
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_automation_executions SET state=?,completed_at=CASE WHEN ?='completed' THEN coalesce(completed_at,?) ELSE completed_at END,
			next_attempt_at=NULL,last_error_code=? WHERE id=? AND state IN ('claimed','failed')`, state, state, stamp, reason, item.id); err != nil {
			return err
		}
		if err := appendAutomationAudit(ctx, c, item.mandate, item.customer, "system", 0, "legacy_purchase_"+state, `{"reason":"`+reason+`"}`, stamp); err != nil {
			return err
		}
	}
	if _, err := c.ExecContext(ctx, `UPDATE go_automation_policy SET purchase_enabled=0 WHERE purchase_enabled<>0`); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET state='suspended',revision=revision+1,last_result='recurring_purchase_removed',updated_at=?
		WHERE kind='purchase' AND state IN ('active','disabled')`, stamp); err != nil {
		return err
	}
	return nil
}

func appendAutomationAudit(ctx context.Context, c *sql.Conn, mandate string, customer int64, actorType string, actor int64, action, details, stamp string) error {
	if len(mandate) > 128 || customer < 0 || actor < 0 || (actorType != "customer" && actorType != "admin" && actorType != "system") || action == "" || len(details) > 4096 {
		return errInvalid
	}
	_, err := c.ExecContext(ctx, `INSERT INTO go_automation_audit(mandate_id,customer_id,actor_type,actor_id,action,details_json,created_at) VALUES(?,?,?,?,?,?,?)`, mandate, customer, actorType, actor, action, details, stamp)
	return err
}

// recordGroupPlanPriceRevision is called in the same shop transaction as every
// managed offer insert/update. Restore catalogs intentionally reject triggers,
// so revisions remain explicit application writes instead of DDL triggers.
func recordGroupPlanPriceRevision(ctx context.Context, c *sql.Conn, planID int64, stamp string) error {
	var name, quota string
	var days, price, devices int64
	if err := c.QueryRowContext(ctx, `SELECT name,quota_gb,validity_days,price_mmk,device_limit FROM group_plans WHERE id=?`, planID).
		Scan(&name, &quota, &days, &price, &devices); err != nil {
		return err
	}
	modes, err := readUnlimitedTerms(ctx, c, "group_plans", planID)
	if err != nil {
		return err
	}
	var oldModes unlimitedTerms
	var version int
	if err = c.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	var revision int64
	var oldName, oldQuota string
	var oldDays, oldPrice, oldDevices int64
	modeColumns := "0,0"
	if version >= 29 {
		modeColumns = "unlimited_data,unlimited_validity"
	}
	err = c.QueryRowContext(ctx, `SELECT revision,name,quota_gb,validity_days,price_mmk,device_limit,`+modeColumns+`
		FROM group_plan_price_revisions WHERE group_plan_id=? ORDER BY revision DESC LIMIT 1`, planID).
		Scan(&revision, &oldName, &oldQuota, &oldDays, &oldPrice, &oldDevices, &oldModes.UnlimitedData, &oldModes.UnlimitedValidity)
	if errors.Is(err, sql.ErrNoRows) {
		revision = 0
	} else if err != nil {
		return err
	} else if oldName == name && oldQuota == quota && oldDays == days && oldPrice == price && oldDevices == devices && oldModes == modes {
		return nil
	}
	_, err = c.ExecContext(ctx, `INSERT INTO group_plan_price_revisions(group_plan_id,revision,name,quota_gb,validity_days,price_mmk,device_limit,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, planID, revision+1, name, quota, days, price, devices, stamp)
	if err != nil {
		return err
	}
	if version < 29 {
		return nil
	}
	_, err = c.ExecContext(ctx, "UPDATE group_plan_price_revisions SET unlimited_data=?,unlimited_validity=? WHERE group_plan_id=? AND revision=?", modes.UnlimitedData, modes.UnlimitedValidity, planID, revision+1)
	return err
}

func automationNow(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
