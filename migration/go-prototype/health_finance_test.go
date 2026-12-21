package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func imposeStop(t *testing.T, db *sql.DB, id int64, on bool) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO emergency_events(scope,active,actor,username,reason,at) VALUES(?,?,1,'fixture','test',?)", id, on, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
}
func TestEmergencyCrossFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	db, adminPath := capacityFixture(t)
	if err := migrateHealth(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	exec := func(conn *sql.DB, query string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	num := func(query string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := db.QueryRow(query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec(admin, "UPDATE admin_accounts SET telegram_id=901 WHERE id=1")
	panel := num("SELECT id FROM panels WHERE name='Capacity fixture'")
	group := num("SELECT id FROM server_groups WHERE stable_id='sg'")
	exec(db, "INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group)
	exec(db, "UPDATE capacity_defaults SET max_panel_clients=2,max_inbound_clients=2")
	reached := make(chan struct{}, 4)
	release := make(chan struct{})
	at := time.Now()
	capacity := &capacityService{shop: db, read: func(ctx context.Context, id int64) (remotePanelCapacity, error) {
		reached <- struct{}{}
		select {
		case <-ctx.Done():
			return remotePanelCapacity{}, ctx.Err()
		case <-release:
			return remotePanelCapacity{PanelID: id, ReadAt: at, ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
		}
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	security := securityStore{db: admin}
	store := financeStore{shop: db, security: security, capacity: capacity}
	bot := goTelegramBot{shop: db, admin: security, capacity: capacity, api: api, now: time.Now}
	codes, err := bot.createRedeemBatchTarget(ctx, 901, "sg", 30, 0, 0, group)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(ops string, user, amount int64) int64 {
		t.Helper()
		q := manualIssueQuote{Nonce: ops, GroupID: group, UserID: user, Name: "Fixture Customer", Plan: "Custom", QuotaGB: "1", Days: 30, Devices: 1, Price: 1000, Amount: amount}
		id, err := store.previewManualIssue(ctx, "", q, time.Now(), 901)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	freeID, paidID := issue("cross-free", 99001, 0), issue("cross-paid", 41, 1000)
	mock := &redeemProvisionMock{}
	results := make(chan struct {
		name string
		err  error
	}, 4)
	run := func(name string, fn func() error) {
		go func() {
			results <- struct {
				name string
				err  error
			}{name, fn()}
		}()
	}
	run("checkout", func() error {
		_, err := store.checkoutGroup(ctx, 41, 9, 3000, group, "cross-checkout", time.Now())
		return err
	})
	run("free", func() error { _, _, _, err := store.reserveManualIssue(ctx, "", freeID, time.Now(), 901); return err })
	run("paid", func() error { _, _, _, err := store.reserveManualIssue(ctx, "", paidID, time.Now(), 901); return err })
	run("redeem", func() error { return bot.redeemCode(ctx, 41, codes[0], false, mock) })
	for range 4 {
		select {
		case <-reached:
		case <-ctx.Done():
			t.Fatal("not all flows reached the shared capacity read", ctx.Err())
		}
	}
	imposeStop(t, db, 0, true)
	close(release)
	for range 4 {
		select {
		case result := <-results:
			if result.err == nil && result.name != "redeem" {
				t.Fatal("unexpected success", result.name)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if num("SELECT count(*) FROM capacity_reservations") != 0 || num("SELECT count(*) FROM allocation_decisions") != 0 || num("SELECT balance FROM users WHERE id=41") != 6000 || num("SELECT use_count FROM redeem_codes WHERE code=?", codes[0]) != 0 || mock.calls.Load() != 0 || num("SELECT count(*) FROM go_provisioning_operations") != 0 {
		t.Fatal("stop lost transaction race")
	}
	imposeStop(t, db, 0, false)
	exec(db, "INSERT INTO panel_group_assignments VALUES(7,?,1,'fixture')", group)
	imposeStop(t, db, 7, true)
	panels, e := capacity.allocationPanels(ctx, group)
	if e != nil || len(panels) != 1 || panels[0] != panel {
		t.Fatal(panels, e)
	}
	imposeStop(t, db, panel, true)
	panels, e = capacity.allocationPanels(ctx, group)
	if e != nil || len(panels) != 0 {
		t.Fatal(panels, e)
	}
}
func TestEmergencyAutomationPause(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if err := migrateHealth(ctx, shop); err != nil {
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
	imposeStop(t, shop, 7, true)
	if err := worker.poll(ctx, now); err != nil {
		t.Fatal(err)
	}
	var active int
	if err := shop.QueryRow("SELECT count(*) FROM go_automation_mandates WHERE state='active' AND NOT EXISTS(SELECT 1 FROM go_automation_executions)").Scan(&active); err != nil || active != 1 || remote.updates != 0 {
		t.Fatal(active, err)
	}
	imposeStop(t, shop, 7, false)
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
}

type stopDuringRead struct {
	*mockRenewal
	stop func()
}

func (m stopDuringRead) Read(context.Context, renewalOperation) (renewalEvidence, error) {
	m.stop()
	return m.before, nil
}
func TestEmergencyRenewalAndTopup(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx := context.Background()
	now := time.Now()
	if err := migrateHealth(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := financeStore{shop: db, security: securityStore{admin, ""}}
	token, err := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err = db.QueryRow("SELECT id FROM key_renewals WHERE key_id=11").Scan(&id); err != nil {
		t.Fatal(err)
	}
	before := transferBusinessSnapshot(t, db)
	remote := stopDuringRead{&mockRenewal{before: renewalEvidence{"client", renewalSnapshot{Quota: 1 << 30, Expiry: now.UnixMilli() + dayMS}}}, func() { imposeStop(t, db, 0, true) }}
	if err = s.processRenewal(ctx, token, id, "add", "keep", false, remote, now); err != errStopped || remote.writes != 0 || before != transferBusinessSnapshot(t, db) {
		t.Fatal(err)
	}
	if _, e := s.checkout(ctx, 41, 9, 3000, "stop-test", now); e != errStopped {
		t.Fatal(e)
	}
	topup, e := s.recordPaymentProof(ctx, 41, 1, 250, "proof-stop", "fixture-proof", now)
	if e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if e = s.decideTopup(ctx, token, topup, true, now); e != nil {
			t.Fatal(e)
		}
	}
	if balance, e := walletBalance(ctx, db, 41); e != nil || balance != 6250 {
		t.Fatal(balance, e)
	}
}
