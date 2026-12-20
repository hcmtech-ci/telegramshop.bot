package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConsoleF05Workflows(t *testing.T) {
	_, dir := copyFixture(t)
	open := func(name string) *sql.DB {
		db, e := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate&_pragma=busy_timeout(5000)")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx, now := context.Background(), time.Now().UTC()
	if e := migrateUnlimitedTerms(ctx, shop); e != nil {
		t.Fatal(e)
	}
	sec := securityStore{db: admin}
	token, e := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if e != nil {
		t.Fatal(e)
	}
	store := financeStore{shop: shop, security: sec}
	remote := &automationRenewalMock{before: renewalEvidence{"synthetic-private-identity", renewalSnapshot{Quota: 30 << 30, Expiry: now.Add(24 * time.Hour).UnixMilli(), Up: 123, Down: 456}}, outcome: remoteSucceeded}
	mux := http.NewServeMux()
	const origin = "https://fixture.example.test"
	clock := func() time.Time { return now }
	mountConsoleRedeem(mux, store, clock, origin)
	mountConsoleRenewal(mux, store, clock, origin, remote)
	call := func(method, path, site, tok string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", site)
		if tok != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	var group, renewal int64
	if e = shop.QueryRow("SELECT id FROM server_groups WHERE status='active' ORDER BY id LIMIT 1").Scan(&group); e != nil {
		t.Fatal(e)
	}
	if e = shop.QueryRow("SELECT id FROM key_renewals WHERE key_id=11 AND status='pending' LIMIT 1").Scan(&renewal); e != nil {
		t.Fatal(e)
	}
	form := url.Values{"group_id": {strconv.FormatInt(group, 10)}, "days": {"30"}, "devices": {"2"}, "idempotency_key": {"synthetic-console-batch-0001"}, "csrf": {csrfValue(token)}}
	if w := call("POST", "/api/console/redeem-batches", origin, "", form); w.Code != 401 {
		t.Fatal("unauthenticated", w.Code)
	}
	if w := call("POST", "/api/console/redeem-batches", origin, token, form); w.Code != 403 {
		t.Fatal("step-up", w.Code)
	}
	if _, e = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) VALUES(1,?,?)", financeReauthEvent(token), now.Unix()); e != nil {
		t.Fatal(e)
	}
	if w := call("POST", "/api/console/redeem-batches", "https://evil.invalid", token, form); w.Code != 403 {
		t.Fatal("origin", w.Code)
	}
	form.Set("csrf", "bad")
	if w := call("POST", "/api/console/redeem-batches", origin, token, form); w.Code != 403 {
		t.Fatal("csrf", w.Code)
	}
	form.Set("csrf", csrfValue(token))
	var wg sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- call("POST", "/api/console/redeem-batches", origin, token, form) }()
	}
	wg.Wait()
	close(results)
	var first string
	for w := range results {
		if w.Code != 200 {
			t.Fatal("batch", w.Code, w.Body.String())
		}
		var v struct {
			Codes []string `json:"codes"`
		}
		if json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Codes) != 5 {
			t.Fatal("codes")
		}
		joined := strings.Join(v.Codes, ",")
		if first == "" {
			first = joined
		} else if first != joined {
			t.Fatal("duplicate batch")
		}
	}
	var count int
	if e = shop.QueryRow("SELECT count(*) FROM redeem_codes WHERE code=?", strings.Split(first, ",")[0]).Scan(&count); e != nil || count != 1 {
		t.Fatal("duplicate code", count, e)
	}
	form.Set("days", "31")
	if w := call("POST", "/api/console/redeem-batches", origin, token, form); w.Code != 409 {
		t.Fatal("changed batch", w.Code)
	}
	path := "/api/console/renewals/" + strconv.FormatInt(renewal, 10)
	policies := url.Values{"csrf": {csrfValue(token)}, "data_policy": {"replace"}, "time_policy": {"add"}}
	balance, _ := walletBalance(ctx, shop, 41)
	preview := call("POST", path+"/preview", origin, token, policies)
	if preview.Code != 200 {
		t.Fatal("preview", preview.Code, preview.Body.String())
	}
	var quote struct {
		Token string `json:"review_token"`
	}
	if json.Unmarshal(preview.Body.Bytes(), &quote) != nil || quote.Token == "" || strings.Contains(preview.Body.String(), "synthetic-private-identity") {
		t.Fatal("unsafe preview")
	}
	if after, _ := walletBalance(ctx, shop, 41); after != balance || remote.updates != 0 {
		t.Fatal("preview changed state")
	}
	approve := url.Values{"csrf": {csrfValue(token)}, "review_token": {quote.Token}}
	remote.before.Snapshot.Expiry++
	if w := call("POST", path+"/approve", origin, token, approve); w.Code != 409 {
		t.Fatal("stale review", w.Code)
	}
	remote.before.Snapshot.Expiry--
	for i := 0; i < 2; i++ {
		if w := call("POST", path+"/approve", origin, token, approve); w.Code != 204 {
			t.Fatal("approve", w.Code, w.Body.String())
		}
	}
	if remote.updates != 1 {
		t.Fatal("duplicate update", remote.updates)
	}
	var price int64
	if e = shop.QueryRow("SELECT price_mmk FROM key_renewals WHERE id=?", renewal).Scan(&price); e != nil {
		t.Fatal(e)
	}
	if after, _ := walletBalance(ctx, shop, 41); after != balance-price {
		t.Fatal("duplicate charge", balance, after, price)
	}
	// A synthetic customer-consented mandate remains scoped to its key.
	_, e = shop.Exec(`INSERT INTO go_automation_mandates
	 (id,customer_id,idempotency_key,request_hash,kind,key_kind,key_id,group_id,group_plan_id,plan_revision,
	 approved_price_mmk,quota_gb,validity_days,device_limit,trigger_kind,data_policy,time_policy,frequency_minutes,
	 trigger_value,max_per_execution_mmk,spending_limit_mmk,max_executions,state,consent_text_hash,consented_at,next_eligible_at,created_at,updated_at)
	 SELECT 'synthetic-mandate-0001',41,'synthetic-consent-key-0001',?,'renewal','o',11,group_id,id,1,
	 price_mmk,quota_gb,validity_days,device_limit,'expiry','add','replace',1440,7,price_mmk,price_mmk*2,2,'active',?,?,?, ?,?
	 FROM group_plans WHERE group_id=? AND active=1 LIMIT 1`, hashText("synthetic"), hashText("consent"), automationNow(now), automationNow(now), automationNow(now), automationNow(now), group)
	if e != nil {
		t.Fatal(e)
	}
	keyConsent := "/api/console/keys/o/11/automation"
	if w := call("GET", keyConsent, origin, token, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"data_policy":"add"`) || !strings.Contains(w.Body.String(), `"time_policy":"replace"`) {
		t.Fatal("consent terms", w.Code)
	}
	mountAutomationAdmin(mux, sec, shop, clock, origin)
	suspend := url.Values{"csrf": {csrfValue(token)}, "reason": {"Synthetic review"}}
	if w := call("POST", "/api/admin/automation/mandates/synthetic-mandate-0001/suspend", "https://evil.invalid", token, suspend); w.Code != 403 {
		t.Fatal("consent origin", w.Code)
	}
	if w := call("POST", "/api/admin/automation/mandates/synthetic-mandate-0001/suspend", origin, token, suspend); w.Code != 204 {
		t.Fatal("suspend consent", w.Code)
	}
	var consentState string
	if e = shop.QueryRow("SELECT state FROM go_automation_mandates WHERE id='synthetic-mandate-0001'").Scan(&consentState); e != nil || consentState != "suspended" {
		t.Fatal("consent state", consentState, e)
	}
	revoke := "/api/console/keys/o/11/automation/synthetic-mandate-0001/revoke"
	if w := call("POST", revoke, origin, token, url.Values{"csrf": {"invalid"}}); w.Code != 403 {
		t.Fatal("revocation csrf", w.Code)
	}
	if w := call("POST", "/api/console/keys/o/12/automation/synthetic-mandate-0001/revoke", origin, token, suspend); w.Code != 409 {
		t.Fatal("cross-key revocation", w.Code)
	}
	if w := call("POST", revoke, origin, token, suspend); w.Code != 204 {
		t.Fatal("revoke consent", w.Code)
	}
	if w := call("POST", revoke, origin, token, suspend); w.Code != 409 {
		t.Fatal("duplicate revocation", w.Code)
	}
	var auditCount int
	if e = shop.QueryRow("SELECT count(*) FROM go_automation_audit WHERE mandate_id='synthetic-mandate-0001' AND action='revoked_by_admin'").Scan(&auditCount); e != nil || auditCount != 1 {
		t.Fatal("revocation audit", auditCount, e)
	}
	if _, e = admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); e != nil {
		t.Fatal(e)
	}
	limited, e := sec.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'keys' FROM admin_accounts WHERE username='fixture-admin'"); e != nil {
		t.Fatal(e)
	}
	if w := call("POST", "/api/console/redeem-batches", origin, limited, form); w.Code != 403 {
		t.Fatal("keys permission", w.Code)
	}
	keyPath := "/api/console/keys/o/11/automation"
	if w := call("GET", keyPath, origin, limited, nil); w.Code != 403 {
		t.Fatal("consent permission", w.Code)
	}
	if _, e = admin.Exec("UPDATE admin_accounts SET active=0 WHERE username='fixture-admin'"); e != nil {
		t.Fatal(e)
	}
	if w := call("GET", keyPath, origin, limited, nil); w.Code != 403 {
		t.Fatal("revoked session", w.Code)
	}

}
