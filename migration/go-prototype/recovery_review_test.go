package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRecoveryReviewAPI(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx, now := context.Background(), time.Now()
	if err := migrateRecovery(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := financeStore{shop: db, security: securityStore{db: admin}}
	owner, e := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); e != nil {
		t.Fatal(e)
	}
	a, e := s.security.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if e != nil {
		t.Fatal(e)
	}
	id, e := s.checkout(ctx, 41, 9, 3000, "synthetic-private-review", now)
	if e != nil {
		t.Fatal(e)
	}
	const origin = "https://fixture.invalid"
	base := "/api/recovery/operations/checkout/" + strconv.FormatInt(id, 10)
	mux := http.NewServeMux()
	mountFinance(mux, s, origin, func() time.Time { return now }, nil, nil)
	call := func(token, site, csrf, action, reason, key string, rev int) (int, string) {
		f := url.Values{"action": {action}, "reason": {reason}, "csrf": {csrf}, "request_key": {strings.Repeat(key, 43)}, "revision": {strconv.Itoa(rev)}}
		req := httptest.NewRequest("POST", base+"/review", strings.NewReader(f.Encode()))
		req.Header.Set("Origin", site)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	check := func(want int, token, site, csrf, action, reason, key string, rev int) {
		t.Helper()
		code, body := call(token, site, csrf, action, reason, key, rev)
		if code != want {
			t.Fatalf("got %d want %d %s", code, want, body)
		}
	}
	check(401, "", origin, "", "open", "awaiting_panel", "a", 0)
	check(403, owner, origin, csrfValue(owner), "open", "awaiting_panel", "a", 0)
	for _, tok := range []string{owner, a} {
		if _, e = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) SELECT id,?,? FROM admin_accounts WHERE username=?", financeReauthEvent(tok), now.Unix(), map[bool]string{true: "fixture-owner", false: "fixture-admin"}[tok == owner]); e != nil {
			t.Fatal(e)
		}
	}
	check(403, owner, "https://different.invalid", csrfValue(owner), "open", "awaiting_panel", "a", 0)
	check(403, owner, origin, "", "open", "awaiting_panel", "a", 0)
	for _, p := range []string{"keys", "renewals", "customers"} {
		if _, e = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,? FROM admin_accounts WHERE username='fixture-admin'", p); e != nil {
			t.Fatal(e)
		}
		check(403, a, origin, csrfValue(a), "open", "awaiting_panel", "a", 0)
		if _, e = admin.Exec("DELETE FROM admin_denied_permissions WHERE permission=?", p); e != nil {
			t.Fatal(e)
		}
	}
	start := make(chan struct{})
	done := make(chan int, 2)
	for range 2 {
		go func() {
			<-start
			code, _ := call(owner, origin, csrfValue(owner), "open", "awaiting_panel", "a", 0)
			done <- code
		}()
	}
	close(start)
	for range 2 {
		if code := <-done; code != 204 {
			t.Fatal(code)
		}
	}
	check(409, owner, origin, csrfValue(owner), "open", "identity_conflict", "a", 0)
	check(409, a, origin, csrfValue(a), "resolve", "verified_terminal", "b", 1)
	check(400, a, origin, csrfValue(a), "force_refund", "financial_conflict", "c", 1)
	check(204, a, origin, csrfValue(a), "defer", "awaiting_panel", "d", 1)
	check(409, a, origin, csrfValue(a), "defer", "awaiting_panel", "e", 2)
	if err := s.cancelReservedOrder(ctx, owner, id, now); err != nil {
		t.Fatal(err)
	}
	check(204, owner, origin, csrfValue(owner), "resolve", "verified_terminal", "f", 2)
	req := httptest.NewRequest("GET", base+"/history", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: owner})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var history []struct {
		Revision int
		After    string
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &history) != nil || len(history) != 3 || history[2].Revision != 3 || history[2].After != "resolved" || strings.Contains(w.Body.String(), "synthetic-private") {
		t.Fatal("incorrect history")
	}
	if _, e = admin.Exec("UPDATE admin_accounts SET active=0 WHERE username='fixture-admin'"); e != nil {
		t.Fatal(e)
	}
	check(403, a, origin, csrfValue(a), "open", "awaiting_panel", "g", 3)
}

func TestRecoveryEvidenceRetryLimit(t *testing.T) {
	_, db, _ := monitoringFixture(t)
	ctx := context.Background()
	if e := migrateRecovery(ctx, db); e != nil {
		t.Fatal(e)
	}
	_, e := db.Exec(`INSERT INTO orders(id,user_id,created) VALUES(9001,41,'fixture');
	INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,state,updated_at) VALUES('fixture',9001,'synthetic','unknown','fixture');
	INSERT INTO recovery_reviews VALUES('checkout',9001,1,'open');
	INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at) VALUES('checkout',9001,1,1,'fixture','request_evidence','awaiting_panel','open','open','unknown',0)`)
	if e != nil {
		t.Fatal(e)
	}
	imposeStop(t, db, 0, true)
	now := time.Now()
	for range 8 {
		// Construct a new worker each cycle to exercise persisted scheduling.
		w := monitoringWorker{shop: db, now: func() time.Time { return now }}
		for range 2 {
			if e = w.recoveryEvidenceTick(ctx); e != nil {
				t.Fatal(e)
			}
		}
		now = now.Add(time.Hour)
	}
	var claims, unresolved int
	e = db.QueryRow(`SELECT count(*),(SELECT count(*) FROM go_provisioning_operations WHERE order_id=9001 AND state='unknown') FROM recovery_history WHERE action='evidence_claim'`).Scan(&claims, &unresolved)
	if e != nil || claims != 5 || unresolved != 1 {
		t.Fatal(e, claims, unresolved)
	}
}
