package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFreeRenewalAuthorizedAndReconciled(t *testing.T) {
	shop, adminPath := capacityFixture(t)
	ctx, now := context.Background(), time.Now().UTC()
	if e := migrateUnlimitedTerms(ctx, shop); e != nil {
		t.Fatal(e)
	}
	admin, e := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	sec := securityStore{admin, ""}
	token, e := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if e != nil {
		t.Fatal(e)
	}
	store := financeStore{shop: shop, security: sec}
	if _, e = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) VALUES(1,?,?)", financeReauthEvent(token), now.Unix()); e != nil {
		t.Fatal(e)
	}
	var group, plan int64
	if e = shop.QueryRow("SELECT group_id,id FROM group_plans WHERE source_plan_id=9 LIMIT 1").Scan(&group, &plan); e != nil {
		t.Fatal(e)
	}
	client := issuedClient{ID: "synthetic-free-renewal", Email: "free-renewal@example.test", SubID: "synthetic-sub", QuotaBytes: 10 << 30, ExpiryMS: now.Add(time.Hour).UnixMilli(), DeviceLimit: 2}
	raw, _ := json.Marshal(client)
	res, e := shop.Exec("INSERT INTO orders(user_id,plan,months,devices,amount,status,created,client_info,panel_id,inbound_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token,server_group_id,group_plan_id) VALUES(41,'Synthetic',0,2,3000,'completed',?,?,7,13,'10',30,3000,2,'free-renewal-fixture',?,?)", automationNow(now), string(raw), group, plan)
	if e != nil {
		t.Fatal(e)
	}
	key, _ := res.LastInsertId()
	remote := &automationRenewalMock{before: renewalEvidence{Identity: "synthetic-identity", Snapshot: renewalSnapshot{Quota: 10 << 30, Expiry: client.ExpiryMS, Up: 123, Down: 456}}, outcome: remoteUnknown}
	mux := http.NewServeMux()
	const origin = "https://fixture.example.test"
	mountFreeRenewal(mux, store, func() time.Time { return now }, origin, remote)
	call := func(path, site, tok string, v url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", origin+path, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", site)
		if tok != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	form := url.Values{"kind": {"o"}, "key_id": {strconv.FormatInt(key, 10)}, "quota_gb": {"2"}, "days": {"3"}, "reason": {"Synthetic goodwill"}, "data_policy": {"add"}, "time_policy": {"replace"}, "csrf": {csrfValue(token)}}
	if w := call("/api/console/free-renewals/preview", origin, "", form); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("/api/console/free-renewals/preview", "https://evil.invalid", token, form); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := call("/api/console/free-renewals/preview", origin, token, form)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var preview struct {
		Token string `json:"review_token"`
	}
	if json.Unmarshal(w.Body.Bytes(), &preview) != nil || preview.Token == "" {
		t.Fatal("preview")
	}
	count := func(q string) int {
		var n int
		if e := shop.QueryRow(q).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return n
	}
	ledger, reservations, orders := count("SELECT count(*) FROM ledger"), count("SELECT count(*) FROM capacity_reservations"), count("SELECT count(*) FROM orders")
	balance, e := walletBalance(ctx, shop, 41)
	if e != nil {
		t.Fatal(e)
	}
	confirm := url.Values{"csrf": {csrfValue(token)}, "review_token": {preview.Token}}
	bad := url.Values{"csrf": {csrfValue(token)}, "review_token": {preview.Token + "x"}}
	if w = call("/api/console/free-renewals/confirm", origin, token, bad); w.Code == 200 {
		t.Fatal("tampered ticket accepted")
	}
	var result struct {
		ID    int64  `json:"id"`
		State string `json:"state"`
	}
	w = call("/api/console/free-renewals/confirm", origin, token, confirm)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.ID < 1 || result.State != "recovery" {
		t.Fatal(w.Code, w.Body.String())
	}
	w = call("/api/console/free-renewals/confirm", origin, token, confirm)
	if w.Code != 200 || remote.updates != 1 {
		t.Fatal("duplicate dispatch", w.Code, remote.updates)
	}
	remote.outcome = remoteSucceeded
	if e = store.processRenewal(ctx, token, result.ID, "", "", true, remote, now); e != nil {
		t.Fatal(e)
	}
	var state, reason string
	var actor int64
	if e = shop.QueryRow("SELECT status FROM key_renewals WHERE id=?", result.ID).Scan(&state); e != nil || state != "complete" {
		t.Fatal(state, e)
	}
	if e = shop.QueryRow("SELECT reason,admin_id FROM go_financial_actions WHERE kind='free-renewal-authorization' AND target_id=?", result.ID).Scan(&reason, &actor); e != nil || reason != "Synthetic goodwill" || actor < 1 {
		t.Fatal("audit", e)
	}
	after, e := walletBalance(ctx, shop, 41)
	if e != nil || after != balance || count("SELECT count(*) FROM ledger") != ledger || count("SELECT count(*) FROM capacity_reservations") != reservations || count("SELECT count(*) FROM orders") != orders {
		t.Fatal("financial or allocation change", e)
	}
	if e = store.processRenewal(ctx, token, result.ID, "add", "add", false, remote, now); e == nil {
		t.Fatal("unsigned free renewal accepted")
	}
	form.Set("data_policy", "replace")
	form.Set("time_policy", "replace")
	form.Set("unlimited_data", "true")
	form.Set("unlimited_validity", "true")
	w = call("/api/console/free-renewals/preview", origin, token, form)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &preview) != nil {
		t.Fatal("unlimited preview", w.Code)
	}
	confirm.Set("review_token", preview.Token)
	w = call("/api/console/free-renewals/confirm", origin, token, confirm)
	result = struct {
		ID    int64  `json:"id"`
		State string `json:"state"`
	}{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.State != "complete" {
		t.Fatal("unlimited confirmation", w.Code)
	}
	op, e := findRenewal(ctx, shop, result.ID)
	if e != nil || !op.UnlimitedData || !op.UnlimitedValidity || op.Bytes != 0 || op.Days != 0 {
		t.Fatal("unlimited terms", op.UnlimitedData, op.UnlimitedValidity, e)
	}
	if count("SELECT count(*) FROM ledger") != ledger || count("SELECT count(*) FROM capacity_reservations") != reservations || count("SELECT count(*) FROM orders") != orders {
		t.Fatal("unlimited free renewal changed financial or capacity records")
	}
}

func TestRevokedConsentBlocksClaimAndCharge(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx, now := context.Background(), time.Now().UTC()
	if e := migrateUnlimitedTerms(ctx, shop); e != nil {
		t.Fatal(e)
	}
	var group, plan, price int64
	if e := shop.QueryRow("SELECT group_id,id,price_mmk FROM group_plans WHERE source_plan_id=9 LIMIT 1").Scan(&group, &plan, &price); e != nil {
		t.Fatal(e)
	}
	client, _ := json.Marshal(issuedClient{ID: "synthetic-consent-key", Email: "consent@example.test", SubID: "synthetic-sub", QuotaBytes: 10 << 30, ExpiryMS: now.Add(time.Hour).UnixMilli(), DeviceLimit: 2})
	res, e := shop.Exec("INSERT INTO orders(user_id,plan,months,devices,amount,status,created,client_info,panel_id,inbound_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token,server_group_id,group_plan_id) VALUES(41,'Synthetic',0,2,?,'completed',?,?,7,13,'10',30,?,2,'consent-revoke-fixture',?,?)", price, automationNow(now), string(client), price, group, plan)
	if e != nil {
		t.Fatal(e)
	}
	key, _ := res.LastInsertId()
	if _, e = shop.Exec("UPDATE go_automation_policy SET enabled=1,renewal_enabled=1 WHERE id=1"); e != nil {
		t.Fatal(e)
	}
	input := automationMandateInput{IdempotencyKey: "consent-revoke-test-0001", Kind: "renewal", KeyKind: "o", KeyID: key, GroupID: group, GroupPlanID: plan, TriggerKind: "expiry", TriggerValue: 7, FrequencyMinutes: 1440, DataPolicy: "add", TimePolicy: "add", MaxPerExecutionMMK: price, SpendingLimitMMK: price * 2, MaxExecutions: 3, Consent: true, ConsentRevision: automationConsentRevision}
	mandate, _, e := createCustomerAutomation(ctx, shop, 41, input, now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = shop.Exec("UPDATE go_automation_mandates SET next_eligible_at=? WHERE id=?", automationNow(now.Add(-time.Second)), mandate); e != nil {
		t.Fatal(e)
	}
	worker := automationWorker{shop: shop, finance: financeStore{shop: shop}, now: func() time.Time { return now }}
	claim, state, e := worker.claim(ctx, mandate, now)
	if e != nil || state != "claimed" {
		t.Fatal("claim", state, e)
	}
	before, e := walletBalance(ctx, shop, 41)
	if e != nil {
		t.Fatal(e)
	}
	if e = revokeCustomerAutomation(ctx, shop, 42, mandate, now); e == nil {
		t.Fatal("foreign revocation")
	}
	if e = revokeCustomerAutomation(ctx, shop, 41, mandate, now); e != nil {
		t.Fatal(e)
	}
	if _, _, e = requestGroupPlanRenewalRecord(ctx, shop, 41, "order", key, plan, price, now, claim); e == nil {
		t.Fatal("revoked claim created renewal")
	}
	if _, _, e = worker.claim(ctx, mandate, now); e == nil {
		t.Fatal("revoked mandate claimed")
	}
	if e = worker.poll(ctx, now); e != nil {
		t.Fatal(e)
	}
	after, e := walletBalance(ctx, shop, 41)
	if e != nil || before != after {
		t.Fatal("revoked consent charged", e)
	}
	var n int
	if e = shop.QueryRow("SELECT count(*) FROM key_renewals WHERE key_id=? AND key_kind='o'", key).Scan(&n); e != nil || n != 0 {
		t.Fatal("renewal after revocation", n, e)
	}
}
