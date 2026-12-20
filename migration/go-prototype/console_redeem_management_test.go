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
	"testing"
	"time"
)

func TestConsoleRedeemManagement(t *testing.T) {
	_, dir := copyFixture(t)
	open := func(name string) *sql.DB {
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate&_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx, now := context.Background(), time.Now().UTC()
	if err := migrateGroupPlans(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if err := migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	sec := securityStore{db: admin}
	token, err := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	store := financeStore{shop: shop, security: sec}
	mux := http.NewServeMux()
	const origin = "https://fixture.example.test"
	mountConsoleRedeem(mux, store, func() time.Time { return now }, origin)
	call := func(path, site, session string, values url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", origin+path, strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", site)
		if session != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	check := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("status %d, want %d", w.Code, status)
		}
	}
	var group int64
	if err = shop.QueryRow("SELECT id FROM server_groups WHERE status='active' ORDER BY id LIMIT 1").Scan(&group); err != nil {
		t.Fatal(err)
	}
	batch := url.Values{"group_id": {strconv.FormatInt(group, 10)}, "days": {"30"}, "devices": {"1"}, "idempotency_key": {"synthetic-management-batch-001"}, "csrf": {csrfValue(token)}}
	const path = "/api/console/redeem-codes/manage"
	values := url.Values{"action": {"history"}, "csrf": {csrfValue(token)}}
	check(call(path, origin, "", values), 401)
	check(call(path, origin, token, values), 403)
	if _, err = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) VALUES(1,?,?)", financeReauthEvent(token), now.Unix()); err != nil {
		t.Fatal(err)
	}
	check(call(path, "https://evil.invalid", token, values), 403)
	if _, err = admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); err != nil {
		t.Fatal(err)
	}
	limited, err := sec.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'keys' FROM admin_accounts WHERE username='fixture-admin'"); err != nil {
		t.Fatal(err)
	}
	check(call(path, origin, limited, values), 403)
	values.Set("csrf", "bad")
	check(call(path, origin, token, values), 403)
	values.Set("csrf", csrfValue(token))
	w := call("/api/console/redeem-batches", origin, token, batch)
	check(w, 200)
	var result struct {
		Codes []string `json:"codes"`
	}
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Codes) != 5 {
		t.Fatal("batch response")
	}
	code := result.Codes[0]
	values.Set("code", code)
	manage := func(action string, status int) {
		t.Helper()
		values.Set("action", action)
		check(call(path, origin, token, values), status)
	}
	manage("history", 200)
	values.Set("expires_at", now.Add(time.Hour).Format(time.RFC3339))
	manage("edit", 200)
	values.Set("expires_at", "invalid")
	manage("edit", 400)
	values.Del("expires_at")
	manage("disable", 200)
	manage("enable", 200)
	values.Set("confirm", "")
	manage("delete", 400)
	values.Set("confirm", "DELETE")
	manage("delete", 200)
	manage("history", 409)
	check(call("/api/console/redeem-batches", origin, token, batch), 409)
	used := result.Codes[1]
	values.Set("code", used)
	if _, err = shop.Exec("UPDATE redeem_codes SET used_by=41,used_at=?,use_count=1 WHERE code=?", now.Format(time.RFC3339), used); err != nil {
		t.Fatal(err)
	}
	manage("delete", 409)
	working := result.Codes[3]
	values.Set("code", working)
	if _, err = shop.Exec(`INSERT INTO go_free_key_operations(operation_id,code,free_key_id,customer_id,client_id,client_email,subscription_id,panel_id,inbound_id,expiry_ms,state,updated_at)
	 SELECT 'synthetic-operation',code,free_key_id,41,'synthetic-client','synthetic-email','synthetic-sub',1,1,1,'working',? FROM redeem_codes WHERE code=?`, now.Format(time.RFC3339), working); err != nil {
		t.Fatal(err)
	}
	manage("delete", 409)
	manage("edit", 409)
	manage("edit", 409)
	manage("enable", 409)
	manage("disable", 200)
	manage("history", 200)
	inFlight := result.Codes[2]
	values.Set("code", inFlight)
	if _, err = shop.Exec("INSERT INTO go_redeem_events(code,free_key_id,customer_id,action,created_at) SELECT code,free_key_id,41,'claimed',? FROM redeem_codes WHERE code=?", now.Format(time.RFC3339), inFlight); err != nil {
		t.Fatal(err)
	}
	manage("delete", 409)
	var audit int
	if err = shop.QueryRow("SELECT count(*) FROM console_system_audit WHERE action='redeem_delete' AND target=?", hashText(code)).Scan(&audit); err != nil || audit != 1 {
		t.Fatal("delete audit", audit, err)
	}
	var retained int
	if err = shop.QueryRow("SELECT count(*) FROM go_redeem_events WHERE code=?", code).Scan(&retained); err != nil || retained < 1 {
		t.Fatal("evidence lost", err)
	}
}
