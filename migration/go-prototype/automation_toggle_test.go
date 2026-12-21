package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestAutomationToggleInsufficientWalletDoesNotChargeOrRenew(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	now := nowForAutomationTest()
	var groupID, planID, price int64
	if err := shop.QueryRow(`SELECT gp.group_id,gp.id,gp.price_mmk FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id WHERE g.stable_id='sg' AND gp.active=1 ORDER BY gp.id LIMIT 1`).Scan(&groupID, &planID, &price); err != nil {
		t.Fatal(err)
	}
	key := issuedClient{ID: "synthetic-toggle-uuid", Email: "toggle@example.test", SubID: "synthetic-toggle-sub", URI: "vless://synthetic", QuotaBytes: 30 << 30, ExpiryMS: now.Add(24 * time.Hour).UnixMilli(), DeviceLimit: 2}
	raw, _ := json.Marshal(key)
	result, err := shop.Exec(`INSERT INTO orders(user_id,plan,months,devices,amount,status,created,client_info,panel_id,inbound_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token,server_group_id,group_plan_id)
 VALUES(41,'Synthetic toggle',0,2,?,'completed',?,?,?,?,?,?,?,2,'synthetic-toggle-order',?,?)`, price, automationNow(now), string(raw), 7, 13, "10", 30, price, groupID, planID)
	if err != nil {
		t.Fatal(err)
	}
	keyID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = shop.Exec(`UPDATE users SET balance=0 WHERE id=41; UPDATE go_automation_policy SET enabled=1,renewal_enabled=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	input := automationMandateInput{IdempotencyKey: "toggle-insufficient-balance-0001", Kind: "renewal", KeyKind: "o", KeyID: keyID, GroupID: groupID, GroupPlanID: planID, TriggerKind: "expiry", TriggerValue: 7, FrequencyMinutes: 1440, DataPolicy: "add", TimePolicy: "add", MaxPerExecutionMMK: price, SpendingLimitMMK: price, MaxExecutions: 1, Consent: true, ConsentRevision: automationConsentRevision}
	mandate, _, err := createCustomerAutomation(ctx, shop, 41, input, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = shop.Exec(`UPDATE go_automation_mandates SET next_eligible_at=? WHERE id=?`, automationNow(now.Add(-time.Second)), mandate); err != nil {
		t.Fatal(err)
	}
	var ledgerBefore int
	if err = shop.QueryRow(`SELECT count(*) FROM ledger WHERE user_id=41`).Scan(&ledgerBefore); err != nil {
		t.Fatal(err)
	}
	remote := &automationRenewalMock{before: renewalEvidence{Identity: key.ID, Snapshot: renewalSnapshot{Quota: 30 << 30, Expiry: now.Add(24 * time.Hour).UnixMilli()}}, outcome: remoteSucceeded}
	worker := automationWorker{shop: shop, finance: financeStore{shop: shop}, renewal: remote, botToken: "synthetic", now: func() time.Time { return now }}
	if err = worker.poll(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err = worker.poll(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var balance int64
	var ledgerAfter, completed int
	var reason string
	if err = shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if err = shop.QueryRow(`SELECT count(*) FROM ledger WHERE user_id=41`).Scan(&ledgerAfter); err != nil {
		t.Fatal(err)
	}
	if err = shop.QueryRow(`SELECT count(*) FROM key_renewals WHERE user_id=41 AND status='complete'`).Scan(&completed); err != nil {
		t.Fatal(err)
	}
	if err = shop.QueryRow(`SELECT last_error_code FROM go_automation_executions WHERE mandate_id=?`, mandate).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if balance != 0 || ledgerAfter != ledgerBefore || completed != 0 || remote.updates != 0 || reason != "insufficient_wallet" {
		t.Fatalf("unexpected insufficient-wallet outcome: balance=%d ledger=%d/%d completed=%d updates=%d reason=%s", balance, ledgerBefore, ledgerAfter, completed, remote.updates, reason)
	}
}
