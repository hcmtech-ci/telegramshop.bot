package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

type automationWorker struct {
	shop      *sql.DB
	finance   financeStore
	provision provisionRemote
	renewal   renewalRemote
	botToken  string
	now       func() time.Time
}

var automationPollMu sync.Mutex

type automationClaim struct {
	ID, MandateID, OperationID, Kind, KeyKind                                            string
	Customer, MandateRevision, KeyID                                                     int64
	OrderID, RenewalID                                                                   int64
	AttemptCount                                                                         int
	GroupID, GroupPlanID, PlanRevision, Price, Days, Devices, Frequency, MaxPerExecution int64
	Quota, TriggerKind, DataPolicy, TimePolicy                                           string
	TriggerValue, SpendingLimit, MaxExecutions                                           int64
	NotificationEnabled                                                                  bool
	ConsentHash, ConsentedAt                                                             string
	NextEligible                                                                         string
}

type automationExecutionSnapshot struct {
	MandateID           string `json:"mandate_id"`
	MandateRevision     int64  `json:"mandate_revision"`
	OperationID         string `json:"operation_id"`
	Kind                string `json:"kind"`
	Customer            int64  `json:"customer_id"`
	KeyKind             string `json:"key_kind"`
	KeyID               int64  `json:"key_id"`
	GroupID             int64  `json:"group_id"`
	GroupPlanID         int64  `json:"group_plan_id"`
	PlanRevision        int64  `json:"plan_revision"`
	Price               int64  `json:"approved_price_mmk"`
	Quota               string `json:"quota_gb"`
	Days                int64  `json:"validity_days"`
	Devices             int64  `json:"device_limit"`
	TriggerKind         string `json:"trigger_kind"`
	TriggerValue        int64  `json:"trigger_value"`
	DataPolicy          string `json:"data_policy"`
	TimePolicy          string `json:"time_policy"`
	Frequency           int64  `json:"frequency_minutes"`
	MaxPerExecution     int64  `json:"max_per_execution_mmk"`
	SpendingLimit       int64  `json:"spending_limit_mmk"`
	MaxExecutions       int64  `json:"max_executions"`
	NotificationEnabled bool   `json:"notification_enabled"`
	ConsentHash         string `json:"consent_text_hash"`
	ConsentedAt         string `json:"consented_at"`
}

func (w automationWorker) run(ctx context.Context) {
	if w.shop == nil || w.botToken == "" || w.renewal == nil {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		_ = w.poll(ctx, w.clock())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w automationWorker) clock() time.Time {
	if w.now != nil {
		return w.now().UTC()
	}
	return time.Now().UTC()
}

func (w automationWorker) poll(ctx context.Context, now time.Time) error {
	automationPollMu.Lock()
	defer automationPollMu.Unlock()
	var enabled, renewals int
	if err := w.resumeClaims(ctx, now); err != nil {
		return err
	}
	if err := w.shop.QueryRowContext(ctx, `SELECT enabled,renewal_enabled FROM go_automation_policy WHERE id=1`).Scan(&enabled, &renewals); err != nil || enabled != 1 {
		return err
	}
	filter, err := w.eligibleAutomation(ctx)
	if err != nil {
		return err
	}
	rows, err := w.shop.QueryContext(ctx, `SELECT m.id FROM go_automation_mandates m JOIN go_automation_policy p ON p.id=1
		WHERE p.enabled=1 AND p.renewal_enabled=1 AND m.kind='renewal'
		AND m.state='active' AND m.next_eligible_at<=? `+filter+` ORDER BY m.next_eligible_at,m.id LIMIT 20`, automationNow(now))
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, id := range ids {
		claim, state, err := w.claim(ctx, id, now)
		if err != nil {
			continue
		}
		if state == "missed" {
			continue
		}
		if state == "suspended" {
			continue
		}
		if claim.Kind == "renewal" {
			w.executeRenewal(ctx, claim, now)
		}
	}
	return nil
}

// Filter before LIMIT to avoid paused mandates starving unaffected panels.
// The transaction guard remains authoritative.
func (w automationWorker) eligibleAutomation(ctx context.Context) (string, error) {
	var version int
	if err := w.shop.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version < 23 {
		return "", err
	}
	return ` AND coalesce((SELECT active FROM emergency_events WHERE scope=0 ORDER BY id DESC LIMIT 1),0)=0
 AND coalesce((SELECT active FROM emergency_events WHERE scope=CASE WHEN m.key_kind='f'
 THEN (SELECT panel_id FROM free_keys WHERE id=m.key_id) ELSE (SELECT panel_id FROM orders WHERE id=m.key_id) END ORDER BY id DESC LIMIT 1),0)=0`, nil
}

func (w automationWorker) resumeClaims(ctx context.Context, now time.Time) error {
	filter, err := w.eligibleAutomation(ctx)
	if err != nil {
		return err
	}
	rows, err := w.shop.QueryContext(ctx, `SELECT e.id,e.state FROM go_automation_executions e JOIN go_automation_mandates m ON m.id=e.mandate_id
		WHERE e.kind='renewal' AND (e.state='claimed' OR (e.state='failed' AND e.next_attempt_at IS NOT NULL AND e.next_attempt_at<=?))
		`+filter+` ORDER BY e.claimed_at,e.id LIMIT 20`, automationNow(now))
	if err != nil {
		return err
	}
	type candidate struct{ id, state string }
	items := []candidate{}
	for rows.Next() {
		var item candidate
		if err := rows.Scan(&item.id, &item.state); err != nil {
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
		if item.state == "failed" {
			if err := w.claimRetry(ctx, item.id, now); err != nil {
				continue
			}
		}
		m, err := w.loadClaim(ctx, item.id)
		if err != nil {
			continue
		}
		if m.Kind == "renewal" {
			w.executeRenewal(ctx, m, now)
		}
	}
	return nil
}

func (w automationWorker) loadClaim(ctx context.Context, id string) (automationClaim, error) {
	var m automationClaim
	var raw string
	var snapshot automationExecutionSnapshot
	err := w.shop.QueryRowContext(ctx, `SELECT id,mandate_id,operation_id,kind,customer_id,mandate_revision,
		coalesce(order_id,0),coalesce(renewal_id,0),attempt_count,snapshot_json FROM go_automation_executions WHERE id=? AND state='claimed'`, id).
		Scan(&m.ID, &m.MandateID, &m.OperationID, &m.Kind, &m.Customer, &m.MandateRevision, &m.OrderID, &m.RenewalID, &m.AttemptCount, &raw)
	if err != nil {
		return m, err
	}
	if json.Unmarshal([]byte(raw), &snapshot) != nil || snapshot.MandateID != m.MandateID || snapshot.OperationID != m.OperationID || snapshot.Kind != m.Kind || snapshot.Customer != m.Customer || snapshot.MandateRevision != m.MandateRevision {
		return automationClaim{}, errInvalid
	}
	m.KeyKind = snapshot.KeyKind
	m.KeyID = snapshot.KeyID
	m.GroupID = snapshot.GroupID
	m.GroupPlanID = snapshot.GroupPlanID
	m.PlanRevision = snapshot.PlanRevision
	m.Price = snapshot.Price
	m.Quota = snapshot.Quota
	m.Days = snapshot.Days
	m.Devices = snapshot.Devices
	m.TriggerKind = snapshot.TriggerKind
	m.TriggerValue = snapshot.TriggerValue
	m.DataPolicy = snapshot.DataPolicy
	m.TimePolicy = snapshot.TimePolicy
	m.Frequency = snapshot.Frequency
	m.MaxPerExecution = snapshot.MaxPerExecution
	m.SpendingLimit = snapshot.SpendingLimit
	m.MaxExecutions = snapshot.MaxExecutions
	m.NotificationEnabled = snapshot.NotificationEnabled
	m.ConsentHash = snapshot.ConsentHash
	m.ConsentedAt = snapshot.ConsentedAt
	return m, nil
}

func (w automationWorker) claimRetry(ctx context.Context, id string, now time.Time) error {
	stamp := automationNow(now)
	return financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		var mandate, kind, mandateState string
		var customer, executionRevision, currentRevision int64
		var attempts, maxRetries, enabled, renewalEnabled int
		var orderID, renewalID sql.NullInt64
		var next sql.NullString
		if err := c.QueryRowContext(ctx, `SELECT e.mandate_id,e.kind,e.customer_id,e.mandate_revision,e.attempt_count,e.order_id,e.renewal_id,e.next_attempt_at,
			m.revision,m.state,p.enabled,p.renewal_enabled,p.max_retries
			FROM go_automation_executions e JOIN go_automation_mandates m ON m.id=e.mandate_id JOIN go_automation_policy p ON p.id=1
			WHERE e.id=? AND e.state='failed'`, id).Scan(&mandate, &kind, &customer, &executionRevision, &attempts, &orderID, &renewalID, &next, &currentRevision, &mandateState, &enabled, &renewalEnabled, &maxRetries); err != nil {
			return err
		}
		if !next.Valid || next.String > stamp || orderID.Valid || renewalID.Valid || attempts < 1 || attempts > maxRetries ||
			mandateState != "active" || executionRevision != currentRevision || enabled != 1 ||
			kind != "renewal" || renewalEnabled != 1 {
			return errConflict
		}
		retry := automationClaim{Customer: customer}
		if err := c.QueryRowContext(ctx, "SELECT key_kind,key_id FROM go_automation_mandates WHERE id=?", mandate).Scan(&retry.KeyKind, &retry.KeyID); err != nil {
			return err
		}
		if err := automationGuard(ctx, c, retry); err != nil {
			return err
		}
		var currentPlanRevision, price, days, devices, group int64
		var quota, groupState string
		var active int
		if err := c.QueryRowContext(ctx, `SELECT gp.group_id,(SELECT max(revision) FROM group_plan_price_revisions WHERE group_plan_id=gp.id),gp.price_mmk,gp.quota_gb,gp.validity_days,gp.device_limit,gp.active,g.status
			FROM go_automation_mandates m JOIN group_plans gp ON gp.id=m.group_plan_id JOIN server_groups g ON g.id=gp.group_id WHERE m.id=?`, mandate).
			Scan(&group, &currentPlanRevision, &price, &quota, &days, &devices, &active, &groupState); err != nil {
			return err
		}
		var approvedRevision, approvedGroup, approvedPlan, approvedPrice, approvedDays, approvedDevices int64
		var approvedQuota string
		if err := c.QueryRowContext(ctx, `SELECT plan_revision,group_id,group_plan_id,approved_price_mmk,quota_gb,validity_days,device_limit FROM go_automation_mandates WHERE id=?`, mandate).
			Scan(&approvedRevision, &approvedGroup, &approvedPlan, &approvedPrice, &approvedQuota, &approvedDays, &approvedDevices); err != nil {
			return err
		}
		if active != 1 || groupState != "active" || group != approvedGroup || approvedRevision != currentPlanRevision ||
			price != approvedPrice || quota != approvedQuota || days != approvedDays || devices != approvedDevices {
			return errConflict
		}
		res, err := c.ExecContext(ctx, `UPDATE go_automation_executions SET state='claimed',attempt_count=attempt_count+1,next_attempt_at=NULL,last_error_code=''
			WHERE id=? AND state='failed' AND next_attempt_at<=? AND order_id IS NULL AND renewal_id IS NULL`, id, stamp)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errConflict
		}
		return appendAutomationAudit(ctx, c, mandate, customer, "system", 0, "execution_retry_claimed", `{"attempt":`+fmt.Sprint(attempts+1)+`}`, stamp)
	})
}

func (w automationWorker) claim(ctx context.Context, id string, now time.Time) (automationClaim, string, error) {
	var result automationClaim
	status := "claimed"
	stamp := automationNow(now)
	err := financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		var globallyEnabled int
		if err := c.QueryRowContext(ctx, `SELECT enabled FROM go_automation_policy WHERE id=1`).Scan(&globallyEnabled); err != nil {
			return err
		}
		if globallyEnabled != 1 {
			return errConflict
		}
		var notificationEnabled int
		err := c.QueryRowContext(ctx, `SELECT id,customer_id,kind,key_kind,key_id,group_id,group_plan_id,plan_revision,approved_price_mmk,quota_gb,validity_days,device_limit,trigger_kind,data_policy,time_policy,frequency_minutes,trigger_value,max_per_execution_mmk,spending_limit_mmk,max_executions,notification_enabled,consent_text_hash,consented_at,next_eligible_at,revision FROM go_automation_mandates WHERE id=? AND kind='renewal' AND state='active' AND next_eligible_at<=?`, id, stamp).
			Scan(&result.MandateID, &result.Customer, &result.Kind, &result.KeyKind, &result.KeyID, &result.GroupID, &result.GroupPlanID, &result.PlanRevision, &result.Price, &result.Quota, &result.Days, &result.Devices, &result.TriggerKind, &result.DataPolicy, &result.TimePolicy, &result.Frequency, &result.TriggerValue, &result.MaxPerExecution, &result.SpendingLimit, &result.MaxExecutions, &notificationEnabled, &result.ConsentHash, &result.ConsentedAt, &result.NextEligible, &result.MandateRevision)
		if err != nil {
			return err
		}
		if err := automationGuard(ctx, c, result); err != nil {
			return err
		}
		result.NotificationEnabled = notificationEnabled == 1
		var planGroup, planRevision, price, days, devices int64
		var quota, groupStatus string
		var active int
		if err := c.QueryRowContext(ctx, `SELECT gp.group_id,(SELECT max(revision) FROM group_plan_price_revisions WHERE group_plan_id=gp.id),gp.price_mmk,gp.quota_gb,gp.validity_days,gp.device_limit,g.status,gp.active FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id WHERE gp.id=?`, result.GroupPlanID).Scan(&planGroup, &planRevision, &price, &quota, &days, &devices, &groupStatus, &active); err != nil {
			status = "suspended"
			return w.suspendTx(ctx, c, result, "plan_unavailable", stamp)
		}
		if planGroup != result.GroupID || groupStatus != "active" || active != 1 || planRevision != result.PlanRevision || price != result.Price || quota != result.Quota || days != result.Days || devices != result.Devices {
			status = "suspended"
			return w.suspendTx(ctx, c, result, "approved_terms_changed", stamp)
		}
		if now.Sub(parseAutomationTime(result.NextEligible)) > time.Duration(result.Frequency)*time.Minute {
			next := now.Add(time.Duration(result.Frequency) * time.Minute).UTC().Format(time.RFC3339Nano)
			if _, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET next_eligible_at=?,last_result='missed_schedule_skipped',updated_at=? WHERE id=? AND state='active'`, next, stamp, result.MandateID); err != nil {
				return err
			}
			if err := appendAutomationAudit(ctx, c, result.MandateID, result.Customer, "system", 0, "missed_schedule_skipped", `{"policy":"skip"}`, stamp); err != nil {
				return err
			}
			status = "missed"
			return nil
		}
		var count int
		var spent int64
		if err := c.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(amount_mmk),0) FROM go_automation_executions WHERE mandate_id=? AND state IN ('claimed','completed','uncertain')`, result.MandateID).Scan(&count, &spent); err != nil {
			return err
		}
		if count >= int(result.MaxExecutions) || spent > result.SpendingLimit-result.Price {
			status = "suspended"
			return w.suspendTx(ctx, c, result, "spending_limit_reached", stamp)
		}
		stable := hashText(result.MandateID + ":" + fmt.Sprint(result.MandateRevision) + ":" + result.NextEligible)
		result.ID = "auto-" + stable
		checkoutKey := "auto-" + stable
		result.OperationID = fmt.Sprintf("checkout:%d:%s", result.Customer, checkoutKey)
		snapshot, _ := json.Marshal(automationExecutionSnapshot{MandateID: result.MandateID, MandateRevision: result.MandateRevision, OperationID: result.OperationID, Kind: result.Kind, Customer: result.Customer, KeyKind: result.KeyKind, KeyID: result.KeyID, GroupID: result.GroupID, GroupPlanID: result.GroupPlanID, PlanRevision: result.PlanRevision, Price: result.Price, Quota: result.Quota, Days: result.Days, Devices: result.Devices, TriggerKind: result.TriggerKind, TriggerValue: result.TriggerValue, DataPolicy: result.DataPolicy, TimePolicy: result.TimePolicy, Frequency: result.Frequency, MaxPerExecution: result.MaxPerExecution, SpendingLimit: result.SpendingLimit, MaxExecutions: result.MaxExecutions, NotificationEnabled: result.NotificationEnabled, ConsentHash: result.ConsentHash, ConsentedAt: result.ConsentedAt})
		if _, err := c.ExecContext(ctx, `INSERT INTO go_automation_executions(id,mandate_id,mandate_revision,customer_id,kind,operation_id,state,amount_mmk,snapshot_json,claimed_at,attempt_count) VALUES(?,?,?,?,?,?,'claimed',?,?,?,1)`, result.ID, result.MandateID, result.MandateRevision, result.Customer, result.Kind, result.OperationID, result.Price, string(snapshot), stamp); err != nil {
			return err
		}
		next := now.Add(time.Duration(result.Frequency) * time.Minute).UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET next_eligible_at=?,last_result='execution_claimed',updated_at=? WHERE id=? AND state='active'`, next, stamp, result.MandateID); err != nil {
			return err
		}
		return appendAutomationAudit(ctx, c, result.MandateID, result.Customer, "system", 0, "execution_claimed", string(snapshot), stamp)
	})
	if status == "claimed" && errors.Is(err, errConflict) {
		return result, "", nil
	}
	return result, status, err
}

func parseAutomationTime(value string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, value)
	return t
}

func (w automationWorker) suspendTx(ctx context.Context, c *sql.Conn, m automationClaim, reason, stamp string) error {
	if _, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET state='suspended',last_result=?,revision=revision+1,updated_at=? WHERE id=? AND state='active'`, reason, stamp, m.MandateID); err != nil {
		return err
	}
	if err := appendAutomationAudit(ctx, c, m.MandateID, m.Customer, "system", 0, "suspended", `{"reason":"`+reason+`"}`, stamp); err != nil {
		return err
	}
	return automationNoticeTx(ctx, c, m.MandateID, "automation_suspended", fmt.Sprintf("auto-state:%s:%s", m.MandateID, reason), m.Customer, map[string]string{"reason": reason}, stamp, m.NotificationEnabled)
}

func automationNoticeTx(ctx context.Context, c *sql.Conn, mandateID, key, id string, customer int64, values map[string]string, stamp string, enabled bool) error {
	if !enabled {
		return nil
	}
	fallbacks := map[string]string{"automation_suspended": "အလိုအလျောက်လုပ်ဆောင်မှုကို ခေတ္တရပ်ထားသည်။ အကြောင်းရင်း: {reason}", "automation_renewal_success": "Key သက်တမ်း အလိုအလျောက်တိုးပြီးပါပြီ။ Renewal #{renewal_id}", "automation_renewal_failed": "အလိုအလျောက်သက်တမ်းတိုးမှု မပြီးမြောက်ပါ။ {reason}", "automation_action_required": "လုပ်ဆောင်မှု၏ အခြေအနေကို အတည်ပြုရန် Admin ထံ ဆက်သွယ်ပါ။ {reason}"}
	body := fallbacks[key]
	if body == "" {
		return errInvalid
	}
	var custom string
	if err := c.QueryRowContext(ctx, `SELECT body FROM bot_message_templates WHERE template_key=?`, key).Scan(&custom); err == nil && custom != "" {
		body = custom
	}
	if reason, ok := values["reason"]; ok {
		values["reason"] = automationReasonLabel(reason)
	}
	body = renderTelegramTemplate(key, body, fallbacks[key], values)
	_, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at) VALUES(?,?,'telegram_customer:automation',?,?,'')`, id, customer, body, stamp)
	return err
}

func automationReasonLabel(code string) string {
	switch code {
	case "authorization_revoked_or_paused":
		return "ထပ်တလဲလဲလုပ်ဆောင်မှုခွင့်ပြုချက်ကို ပိတ်ထားသဖြင့် စတင်မလုပ်ရသေးသော အော်ဒါကို ပြန်အမ်းလိုက်ပါသည်။"
	case "insufficient_wallet":
		return "Wallet လက်ကျန်မလုံလောက်ပါ။ ငွေဖြည့်ပြီးနောက် ပြန်စတင်ပါ။"
	case "capacity_full", "capacity_unavailable":
		return "ရွေးချယ်ထားသော Server Group တွင် လက်ရှိ capacity မရရှိပါ။"
	case "plan_or_group_changed", "approved_terms_changed", "plan_unavailable":
		return "အတည်ပြုထားသော Plan၊ ဈေးနှုန်း သို့မဟုတ် Group ပြောင်းလဲသွားပါပြီ။ ပြန်လည်အတည်ပြုပါ။"
	case "renewal_remote_verification_required", "remote_evidence_unavailable":
		return "Key အခြေအနေကို လုံခြုံစွာ မစစ်ဆေးနိုင်သေးပါ။ ခဏအကြာ ပြန်စစ်ပါ။"
	case "trigger_not_reached":
		return "သတ်မှတ်ထားသော Renewal အခြေအနေ မရောက်သေးပါ။"
	case "manual_renewal_conflict":
		return "ဤ Key အတွက် အခြား Renewal တစ်ခု ဆောင်ရွက်နေပါသည်။"
	default:
		return "လုပ်ဆောင်မှုကို အတည်မပြုနိုင်ပါ။ Admin အကူအညီကို ဆက်သွယ်ပါ."
	}
}

func (w automationWorker) executeRenewal(ctx context.Context, m automationClaim, now time.Time) {
	if automationGuard(ctx, w.shop, m) != nil {
		return
	}
	if w.financeRenewal() == nil {
		_ = w.finishFailure(ctx, m, "renewal_service_unavailable", false, now)
		return
	}
	if m.RenewalID > 0 {
		var state string
		if err := w.shop.QueryRowContext(ctx, `SELECT status FROM key_renewals WHERE id=? AND user_id=? AND automation_execution_id=?`, m.RenewalID, m.Customer, m.ID).Scan(&state); err != nil {
			_ = w.markUncertain(ctx, m, 0, "renewal_state_unavailable", now)
			return
		}
		switch state {
		case "complete":
			_ = w.finishRenewalSuccess(ctx, m, m.RenewalID, now)
			return
		case "refunded":
			_ = w.finishFailure(ctx, m, "confirmed_renewal_failure", false, now)
			return
		case "declined":
			_ = w.finishFailure(ctx, m, "trigger_not_reached", false, now)
			return
		case "reserved", "recovery":
			_ = w.markUncertain(ctx, m, 0, "renewal_outcome_unknown", now)
			return
		}
		var mandateState string
		var globalEnabled, renewalEnabled int
		if err := w.shop.QueryRowContext(ctx, `SELECT state FROM go_automation_mandates WHERE id=?`, m.MandateID).Scan(&mandateState); err != nil {
			_ = w.markUncertain(ctx, m, 0, "mandate_state_unavailable", now)
			return
		}
		if err := w.shop.QueryRowContext(ctx, `SELECT enabled,renewal_enabled FROM go_automation_policy WHERE id=1`).Scan(&globalEnabled, &renewalEnabled); err != nil {
			_ = w.markUncertain(ctx, m, 0, "policy_state_unavailable", now)
			return
		}
		if state == "pending" && (mandateState != "active" || globalEnabled != 1 || renewalEnabled != 1) {
			_ = w.cancelAutomatedPendingRenewal(ctx, m, now)
			_ = w.finishFailure(ctx, m, "authorization_revoked_or_paused", false, now)
			return
		}
	}
	op, err := w.loadAutomationRenewalKey(ctx, m)
	if err != nil {
		_ = w.finishFailure(ctx, m, "key_unavailable", true, now)
		return
	}
	evidence, err := w.financeRenewal().Read(ctx, op)
	if err != nil || evidence.Identity == "" {
		_ = w.finishFailure(ctx, m, "remote_evidence_unavailable", false, now)
		return
	}
	if !automationRenewalTrigger(m, evidence.Snapshot, now) {
		_ = w.finishFailure(ctx, m, "trigger_not_reached", false, now)
		return
	}
	kind := map[string]string{"o": "order", "f": "free"}[m.KeyKind]
	renewalID := m.RenewalID
	if renewalID == 0 {
		renewalID, _, err = requestGroupPlanRenewalRecord(ctx, w.shop, m.Customer, kind, m.KeyID, m.GroupPlanID, m.Price, now, m)
	}
	if err != nil {
		_ = w.finishFailure(ctx, m, automationErrorCode(err), false, now)
		return
	}
	m.RenewalID = renewalID
	err = w.finance.processAutomatedRenewal(ctx, m, renewalID, w.financeRenewal(), now)
	if errors.Is(err, errStopped) {
		return
	}
	var state string
	stateErr := w.shop.QueryRowContext(ctx, `SELECT status FROM key_renewals WHERE id=? AND user_id=?`, renewalID, m.Customer).Scan(&state)
	if stateErr != nil {
		_ = w.markUncertain(ctx, m, 0, "renewal_state_unavailable", now)
		return
	}
	switch state {
	case "complete":
		_ = w.finishRenewalSuccess(ctx, m, renewalID, now)
	case "refunded":
		_ = w.finishFailure(ctx, m, "confirmed_renewal_failure", false, now)
	case "pending":
		if cancelErr := w.cancelAutomatedPendingRenewal(ctx, m, now); cancelErr != nil {
			_ = w.markUncertain(ctx, m, 0, "pending_renewal_cancellation_unverified", now)
			return
		}
		reason := automationErrorCode(err)
		if errors.Is(err, errFunds) {
			reason = "insufficient_wallet"
		}
		_ = w.finishFailure(ctx, m, reason, false, now)
	case "reserved", "recovery":
		_ = w.markUncertain(ctx, m, 0, "renewal_outcome_unknown", now)
	default:
		_ = w.finishFailure(ctx, m, "renewal_not_completed", false, now)
	}
}

func (w automationWorker) financeRenewal() renewalRemote {
	return w.renewal
}

func (w automationWorker) cancelAutomatedPendingRenewal(ctx context.Context, m automationClaim, now time.Time) error {
	stamp := automationNow(now)
	return financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, `UPDATE key_renewals SET status='declined',resolved_at=? WHERE id=? AND user_id=? AND automation_execution_id=? AND status='pending'`, stamp, m.RenewalID, m.Customer, m.ID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 1 {
			_, err = c.ExecContext(ctx, `INSERT INTO key_renewal_events(renewal_id,action,created_at) VALUES(?,'automation_cancelled_before_charge',?)`, m.RenewalID, stamp)
			return err
		}
		var status string
		if err := c.QueryRowContext(ctx, `SELECT status FROM key_renewals WHERE id=? AND user_id=? AND automation_execution_id=?`, m.RenewalID, m.Customer, m.ID).Scan(&status); err != nil {
			return err
		}
		if status != "declined" {
			return errConflict
		}
		return nil
	})
}

func (w automationWorker) loadAutomationRenewalKey(ctx context.Context, m automationClaim) (renewalOperation, error) {
	if m.KeyID < 1 || (m.KeyKind != "o" && m.KeyKind != "f") {
		return renewalOperation{}, errInvalid
	}
	var op renewalOperation
	op.Customer = m.Customer
	op.KeyKind = m.KeyKind
	op.KeyID = m.KeyID
	var quotaErr error
	op.unlimitedTerms, quotaErr = readUnlimitedTerms(ctx, w.shop, "group_plans", m.GroupPlanID)
	if quotaErr != nil {
		return op, quotaErr
	}
	op.Bytes, _, quotaErr = termValues(m.Quota, m.Days, op.unlimitedTerms)
	if quotaErr != nil {
		return op, errInvalid
	}
	op.Days = m.Days
	op.Price = m.Price
	var raw string
	if m.KeyKind == "o" {
		err := w.shop.QueryRowContext(ctx, `SELECT panel_id,inbound_id,client_info FROM orders WHERE id=? AND user_id=? AND status='completed' AND deleted_at IS NULL`, m.KeyID, m.Customer).Scan(&op.Panel, &op.Inbound, &raw)
		if err != nil {
			return op, err
		}
	}
	if m.KeyKind == "f" {
		err := w.shop.QueryRowContext(ctx, `SELECT panel_id,inbound_id,client_info FROM free_keys WHERE id=? AND user_id=? AND deleted_at IS NULL`, m.KeyID, m.Customer).Scan(&op.Panel, &op.Inbound, &raw)
		if err != nil {
			return op, err
		}
	}
	var saved issuedClient
	if json.Unmarshal([]byte(raw), &saved) != nil || saved.Email == "" || saved.ID == "" || saved.SubID == "" || op.Panel < 1 || op.Inbound < 1 {
		return op, errInvalid
	}
	op.Email = saved.Email
	if op.Bytes <= 0 && !op.UnlimitedData {
		return op, errInvalid
	}
	return op, nil
}

func automationRenewalTrigger(m automationClaim, s renewalSnapshot, now time.Time) bool {
	if s.Expiry < 0 || s.Up < 0 || s.Down < 0 || s.Up > int64(^uint64(0)>>1)-s.Down {
		return false
	}
	expiry := s.Expiry > 0 && s.Expiry <= now.UnixMilli()+m.TriggerValue*dayMS
	quota := false
	if s.Quota > 0 {
		used := s.Up + s.Down
		if used > s.Quota {
			used = s.Quota
		}
		remaining := s.Quota - used
		quota = float64(remaining)*100/float64(s.Quota) <= float64(m.TriggerValue)
	}
	switch m.TriggerKind {
	case "expiry":
		return expiry
	case "quota":
		return quota
	case "expiry_or_quota":
		return expiry || quota
	default:
		return false
	}
}

func (w automationWorker) finishRenewalSuccess(ctx context.Context, m automationClaim, renewalID int64, now time.Time) error {
	return w.finish(ctx, m, "completed", "", renewalID, false, now)
}

func stringsCutPrefix(s, prefix string) string {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):]
	}
	return ""
}

func automationErrorCode(err error) string {
	switch {
	case errors.Is(err, errAutomationAuthorizationRevoked):
		return "authorization_revoked_or_paused"
	case errors.Is(err, errAutomationTriggerNotReached):
		return "trigger_not_reached"
	case errors.Is(err, errFunds):
		return "insufficient_wallet"
	case errors.Is(err, errCapacityFull):
		return "capacity_full"
	case errors.Is(err, errCapacityUnavailable):
		return "capacity_unavailable"
	case errors.Is(err, errConflict):
		return "plan_or_group_changed"
	default:
		return "execution_unavailable"
	}
}

func automationRetryable(reason string) bool {
	switch reason {
	case "insufficient_wallet", "capacity_full", "capacity_unavailable", "renewal_remote_verification_required", "remote_evidence_unavailable":
		return true
	default:
		return false
	}
}

func (w automationWorker) finishSuccess(ctx context.Context, m automationClaim, order int64, now time.Time) error {
	return w.finish(ctx, m, "completed", "", order, false, now)
}
func (w automationWorker) finishFailure(ctx context.Context, m automationClaim, reason string, uncertain bool, now time.Time) error {
	state := "failed"
	if uncertain {
		state = "uncertain"
	}
	return w.finish(ctx, m, state, reason, 0, uncertain, now)
}
func (w automationWorker) markUncertain(ctx context.Context, m automationClaim, order int64, reason string, now time.Time) error {
	return w.finish(ctx, m, "uncertain", reason, order, true, now)
}
func (w automationWorker) finish(ctx context.Context, m automationClaim, state, reason string, order int64, suspend bool, now time.Time) error {
	stamp := automationNow(now)
	return financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		var completed any
		if state == "completed" {
			completed = stamp
		}
		var nextAttempt any
		if state == "failed" && automationRetryable(reason) {
			var attempts, maxRetries, cooldown int
			var orderID, renewalID sql.NullInt64
			if err := c.QueryRowContext(ctx, `SELECT e.attempt_count,e.order_id,e.renewal_id,p.max_retries,p.retry_cooldown_minutes FROM go_automation_executions e JOIN go_automation_policy p ON p.id=1 WHERE e.id=? AND e.state='claimed'`, m.ID).Scan(&attempts, &orderID, &renewalID, &maxRetries, &cooldown); err != nil {
				return err
			}
			if !orderID.Valid && !renewalID.Valid && attempts <= maxRetries {
				nextAttempt = automationNow(now.Add(time.Duration(cooldown) * time.Minute))
			}
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_automation_executions SET state=?,completed_at=?,last_error_code=?,next_attempt_at=? WHERE id=? AND state='claimed'`, state, completed, reason, nextAttempt, m.ID); err != nil {
			return err
		}
		if suspend {
			if _, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET state='suspended',last_result=?,revision=revision+1,updated_at=? WHERE id=? AND state='active'`, reason, stamp, m.MandateID); err != nil {
				return err
			}
		}
		if reason != "" && reason != "trigger_not_reached" {
			key := "automation_renewal_failed"
			if m.Kind == "renewal" {
				key = "automation_renewal_failed"
			}
			if state == "uncertain" {
				key = "automation_action_required"
			}
			dedupe := fmt.Sprintf("auto-result:%s:%s:%d", m.ID, state, m.AttemptCount)
			if err := automationNoticeTx(ctx, c, m.MandateID, key, dedupe, m.Customer, map[string]string{"reason": reason}, stamp, m.NotificationEnabled); err != nil {
				return err
			}
		}
		if state == "completed" && m.Kind == "renewal" {
			if err := automationNoticeTx(ctx, c, m.MandateID, "automation_renewal_success", "auto-result:"+m.ID+":completed", m.Customer, map[string]string{"renewal_id": fmt.Sprint(order)}, stamp, m.NotificationEnabled); err != nil {
				return err
			}
		}
		if err := appendAutomationAudit(ctx, c, m.MandateID, m.Customer, "system", 0, "execution_"+state, `{"reason":"`+reason+`","order_id":`+fmt.Sprint(order)+`}`, stamp); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET last_result=?,updated_at=? WHERE id=?`, state, stamp, m.MandateID)
		return err
	})
}
