package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestAutomationWorkerNeverExecutesLegacyPurchaseMandates(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	var planID int64
	if err := shop.QueryRow(`SELECT id FROM group_plans WHERE active=1 ORDER BY id LIMIT 1`).Scan(&planID); err != nil {
		t.Fatal(err)
	}
	now := nowForAutomationTest()
	mandate := insertLegacyPurchaseMandate(t, shop, 41, "legacy-purchase-worker-test", planID, now.Add(-24*time.Hour))
	if _, err := shop.Exec(`UPDATE go_automation_policy SET enabled=1,renewal_enabled=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	worker := automationWorker{shop: shop, finance: financeStore{shop: shop}, renewal: &automationRenewalMock{}, botToken: "synthetic", now: func() time.Time { return now }}
	if err := worker.poll(ctx, now); err != nil {
		t.Fatal("poll legacy recurring purchase", err)
	}
	var executions int
	if err := shop.QueryRow(`SELECT count(*) FROM go_automation_executions WHERE mandate_id=?`, mandate).Scan(&executions); err != nil || executions != 0 {
		t.Fatal("worker executed historical purchase mandate", executions, err)
	}
}

type automationRenewalMock struct {
	before    renewalEvidence
	afterRead *renewalEvidence
	reads     int
	updates   int
	outcome   provisionResult
}

func (m *automationRenewalMock) Read(context.Context, renewalOperation) (renewalEvidence, error) {
	m.reads++
	if m.reads > 1 && m.afterRead != nil {
		return *m.afterRead, nil
	}
	return m.before, nil
}

func (m *automationRenewalMock) Update(_ context.Context, _ renewalOperation, decision renewalDecision) (provisionResult, renewalEvidence) {
	m.updates++
	after := decision.Before.Snapshot
	after.Quota = decision.Target.Quota
	after.Expiry = decision.Target.Expiry
	return m.outcome, renewalEvidence{Identity: decision.Before.Identity, Snapshot: after}
}

func (m *automationRenewalMock) Compare(_ context.Context, _ renewalOperation, decision renewalDecision) (provisionResult, renewalEvidence) {
	after := decision.Before.Snapshot
	after.Quota = decision.Target.Quota
	after.Expiry = decision.Target.Expiry
	return m.outcome, renewalEvidence{Identity: decision.Before.Identity, Snapshot: after}
}

func TestAutomationRenewalPreservesClientIdentityAndChargeAndBlocksManualPending(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	now := nowForAutomationTest()
	var groupID, planID, price int64
	if err := shop.QueryRow(`SELECT id FROM server_groups WHERE stable_id='sg'`).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT id,price_mmk FROM group_plans WHERE group_id=? AND active=1 ORDER BY id LIMIT 1`, groupID).Scan(&planID, &price); err != nil {
		t.Fatal(err)
	}
	stored := issuedClient{ID: "synthetic-renewal-uuid", Email: "renewal-owner@example.test", SubID: "synthetic-renewal-sub", URI: "vless://synthetic", QuotaBytes: 30 << 30, ExpiryMS: now.Add(24 * time.Hour).UnixMilli(), DeviceLimit: 2}
	originalBytes, _ := json.Marshal(stored)
	inserted, err := shop.Exec(`INSERT INTO orders(user_id,plan,months,devices,amount,status,created,client_info,panel_id,inbound_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token,server_group_id,group_plan_id)
		VALUES(41,'Synthetic renewal plan',0,2,?,'completed',?,?,?,?,?,?,?,2,'synthetic-e07-renewal',?,?)`, price, automationNow(now), string(originalBytes), 7, 13, "10", 30, price, groupID, planID)
	if err != nil {
		t.Fatal("insert isolated synthetic managed key", err)
	}
	keyID, err := inserted.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	originalClient := string(originalBytes)
	if _, err := shop.Exec(`UPDATE go_automation_policy SET enabled=1,renewal_enabled=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	input := automationMandateInput{IdempotencyKey: "worker-renewal-operation-0001", Kind: "renewal", KeyKind: "o", KeyID: keyID, GroupID: groupID,
		GroupPlanID: planID, TriggerKind: "expiry", TriggerValue: 7, FrequencyMinutes: 1440, DataPolicy: "add", TimePolicy: "add",
		MaxPerExecutionMMK: price, SpendingLimitMMK: price * 2, MaxExecutions: 3, Consent: true, ConsentRevision: automationConsentRevision}
	mandate, _, err := createCustomerAutomation(ctx, shop, 41, input, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal("create key renewal consent", err)
	}
	if _, err := shop.Exec(`UPDATE go_automation_mandates SET next_eligible_at=? WHERE id=?`, automationNow(now.Add(-time.Second)), mandate); err != nil {
		t.Fatal(err)
	}
	beforeBalance, err := walletBalance(ctx, shop, 41)
	if err != nil {
		t.Fatal(err)
	}
	remote := &automationRenewalMock{before: renewalEvidence{Identity: stored.ID, Snapshot: renewalSnapshot{Quota: 30 << 30, Expiry: now.Add(24 * time.Hour).UnixMilli(), Up: 1234, Down: 5678}}, outcome: remoteSucceeded}
	worker := automationWorker{shop: shop, finance: financeStore{shop: shop}, renewal: remote, botToken: "synthetic", now: func() time.Time { return now }}
	if err := worker.poll(ctx, now); err != nil {
		t.Fatal("automated renewal poll failed", err)
	}
	var renewalID int64
	var state, targetRaw string
	if err := shop.QueryRow(`SELECT id,status,target_json FROM key_renewals WHERE automation_execution_id=(SELECT id FROM go_automation_executions WHERE mandate_id=?)`, mandate).Scan(&renewalID, &state, &targetRaw); err != nil || renewalID < 1 || state != "complete" {
		t.Fatal("automated renewal did not complete", renewalID, state, err)
	}
	afterBalance, err := walletBalance(ctx, shop, 41)
	if err != nil || beforeBalance-afterBalance != price || remote.reads != 2 || remote.updates != 1 {
		t.Fatal("renewal wallet or remote operation was not exactly once", beforeBalance, afterBalance, price, remote.reads, remote.updates, err)
	}
	var clientAfter string
	if err := shop.QueryRow(`SELECT client_info FROM orders WHERE id=?`, keyID).Scan(&clientAfter); err != nil || clientAfter != originalClient {
		t.Fatal("renewal replaced or edited existing key identity", err)
	}
	var target renewalDecision
	if err := json.Unmarshal([]byte(targetRaw), &target); err != nil || target.Before.Identity != stored.ID || target.Target.Expiry <= remote.before.Snapshot.Expiry || target.Target.Quota <= remote.before.Snapshot.Quota || target.Before.Snapshot.Up != remote.before.Snapshot.Up || target.Before.Snapshot.Down != remote.before.Snapshot.Down {
		t.Fatal("renewal snapshot did not preserve identity, counters, or additive limits", target, err)
	}
	if err := worker.poll(ctx, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var executions int
	if err := shop.QueryRow(`SELECT count(*) FROM go_automation_executions WHERE mandate_id=?`, mandate).Scan(&executions); err != nil || executions != 1 {
		t.Fatal("repeated scheduler poll duplicated renewal", executions, err)
	}

	// A pending manual renewal prevents a new automatic mandate for that key.
	if _, _, err := requestGroupPlanRenewalRecord(ctx, shop, 41, "order", keyID, planID, price, now); err != nil {
		t.Fatal("could not create synthetic manual renewal request", err)
	}
	_, _, err = createCustomerAutomation(ctx, shop, 41, automationMandateInput{IdempotencyKey: "manual-conflict-automation-0001", Kind: "renewal", KeyKind: "o", KeyID: keyID, GroupID: groupID, GroupPlanID: planID, TriggerKind: "expiry", TriggerValue: 7, FrequencyMinutes: 1440, DataPolicy: "add", TimePolicy: "add", MaxPerExecutionMMK: price, SpendingLimitMMK: price * 2, MaxExecutions: 1, Consent: true, ConsentRevision: automationConsentRevision}, now)
	if !errors.Is(err, errConflict) {
		t.Fatal("automation consent was accepted while a manual renewal was pending", err)
	}

	// A second remote read immediately before the wallet reservation must still
	// satisfy the configured trigger; otherwise cancel the local pending request.
	secondKey := issuedClient{ID: "synthetic-renewal-uuid-2", Email: "renewal-owner-2@example.test", SubID: "synthetic-renewal-sub-2", URI: "vless://synthetic", QuotaBytes: 30 << 30, ExpiryMS: now.Add(24 * time.Hour).UnixMilli(), DeviceLimit: 2}
	secondJSON, _ := json.Marshal(secondKey)
	secondOrder, err := shop.Exec(`INSERT INTO orders(user_id,plan,months,devices,amount,status,created,client_info,panel_id,inbound_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token,server_group_id,group_plan_id)
		VALUES(41,'Synthetic renewal plan',0,2,?,'completed',?,?,?,?,?,?,?,2,'synthetic-e07-renewal-2',?,?)`, price, automationNow(now), string(secondJSON), 7, 13, "10", 30, price, groupID, planID)
	if err != nil {
		t.Fatal(err)
	}
	secondKeyID, err := secondOrder.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	secondInput := input
	secondInput.IdempotencyKey = "worker-renewal-trigger-change-0001"
	secondInput.KeyID = secondKeyID
	secondMandate, _, err := createCustomerAutomation(ctx, shop, 41, secondInput, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal("create second synthetic mandate", err)
	}
	if _, err := shop.Exec(`UPDATE go_automation_mandates SET next_eligible_at=? WHERE id=?`, automationNow(now.Add(-time.Second)), secondMandate); err != nil {
		t.Fatal(err)
	}
	secondBalance, err := walletBalance(ctx, shop, 41)
	if err != nil {
		t.Fatal(err)
	}
	changedEvidence := renewalEvidence{Identity: secondKey.ID, Snapshot: renewalSnapshot{Quota: 30 << 30, Expiry: now.Add(30 * 24 * time.Hour).UnixMilli(), Up: 1234, Down: 5678}}
	changedRemote := &automationRenewalMock{before: renewalEvidence{Identity: secondKey.ID, Snapshot: renewalSnapshot{Quota: 30 << 30, Expiry: now.Add(24 * time.Hour).UnixMilli(), Up: 1234, Down: 5678}}, afterRead: &changedEvidence, outcome: remoteSucceeded}
	worker.renewal = changedRemote
	if err := worker.poll(ctx, now); err != nil {
		t.Fatal(err)
	}
	var executionState, reason, renewalState string
	if err := shop.QueryRow(`SELECT e.state,e.last_error_code,r.status FROM go_automation_executions e JOIN key_renewals r ON r.automation_execution_id=e.id WHERE e.mandate_id=?`, secondMandate).Scan(&executionState, &reason, &renewalState); err != nil || executionState != "failed" || reason != "trigger_not_reached" || renewalState != "declined" {
		t.Fatal("changed remote expiry did not cancel before charging", executionState, reason, renewalState, err)
	}
	finalBalance, err := walletBalance(ctx, shop, 41)
	if err != nil || finalBalance != secondBalance || changedRemote.updates != 0 {
		t.Fatal("changed remote trigger caused a charge or renewal write", secondBalance, finalBalance, changedRemote.updates, err)
	}
}
