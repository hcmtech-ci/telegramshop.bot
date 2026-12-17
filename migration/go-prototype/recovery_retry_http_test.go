package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRecoveryRetryAuthorization(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx, now := context.Background(), time.Now()
	if e := migrateRecovery(ctx, db); e != nil {
		t.Fatal(e)
	}
	s := financeStore{shop: db, security: securityStore{db: admin}}
	if _, e := admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); e != nil {
		t.Fatal(e)
	}
	token, e := s.security.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mountFinance(mux, s, "https://fixture.invalid", func() time.Time { return now }, nil, nil)
	call := func(tok, origin, csrf string, want int) {
		t.Helper()
		f := url.Values{"csrf": {csrf}, "request_key": {strings.Repeat("a", 43)}}
		r := httptest.NewRequest("POST", "/api/recovery/operations/checkout/1/retry", strings.NewReader(f.Encode()))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if tok != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	call("", "https://fixture.invalid", "", 401)
	call(token, "https://fixture.invalid", csrfValue(token), 403)
	if _, e = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) SELECT id,?,? FROM admin_accounts WHERE username='fixture-admin'", financeReauthEvent(token), now.Unix()); e != nil {
		t.Fatal(e)
	}
	call(token, "https://untrusted.invalid", csrfValue(token), 403)
	call(token, "null", csrfValue(token), 403)
	call(token, "https://fixture.invalid", "", 403)
	for _, p := range []string{"keys", "renewals", "customers"} {
		if _, e = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,? FROM admin_accounts WHERE username='fixture-admin'", p); e != nil {
			t.Fatal(e)
		}
		call(token, "https://fixture.invalid", csrfValue(token), 403)
		if _, e = admin.Exec("DELETE FROM admin_denied_permissions WHERE permission=?", p); e != nil {
			t.Fatal(e)
		}
	}
	// Authentication succeeds, then the unavailable provider must fail closed.
	call(token, "https://fixture.invalid", csrfValue(token), 503)
	if _, e = admin.Exec("UPDATE admin_accounts SET active=0 WHERE username='fixture-admin'"); e != nil {
		t.Fatal(e)
	}
	call(token, "https://fixture.invalid", csrfValue(token), 403)
}
