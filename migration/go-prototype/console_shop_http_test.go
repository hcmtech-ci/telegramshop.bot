package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConsoleShopContracts(t *testing.T) {
	_, dir := copyFixture(t)
	open := func(name string) *sql.DB {
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx := context.Background()
	for _, migrate := range []func(context.Context, *sql.DB) error{migrateAllocation, migrateGroupPlans, migrateUnlimitedTerms} {
		if err := migrate(ctx, shop); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	const origin = "https://fixture.example.test"
	mux := applicationRouter(securityStore{admin, ""}, appConfig{origin: origin, finance: shop}, func() time.Time { return now })
	call := func(method, path, from string, form url.Values, c *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", from)
		if c != nil {
			req.AddCookie(c)
		}
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		return out
	}
	if res := call("GET", "/api/console/shop/customers", origin, nil, nil); res.Code != 401 {
		t.Fatal(res.Code)
	}
	login := call("POST", "/login", origin, url.Values{"username": {"fixture-owner"}, "password": {"fixture-only-owner"}}, nil)
	if len(login.Result().Cookies()) != 1 {
		t.Fatal("login", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	for _, resource := range []string{"groups", "plans", "customers", "orders", "renewals", "transactions", "wallet", "topups", "accounts", "redeem", "keys"} {
		for _, query := range []string{"", "?search=fixture&limit=1&offset=0"} {
			res := call("GET", "/api/console/shop/"+resource+query, origin, nil, cookie)
			if res.Code != 200 {
				t.Errorf("%s%s: %d", resource, query, res.Code)
			}
			if strings.Contains(res.Body.String(), "fixture-encrypted-secret") {
				t.Errorf("%s leaked secret", resource)
			}
		}
	}
	if res := call("GET", "/api/console/shop/customers?limit=101", origin, nil, cookie); res.Code != 400 {
		t.Fatal("pagination", res.Code)
	}
	if res := call("POST", "/api/console/payment-accounts/0", "https://evil.test", url.Values{}, cookie); res.Code != 403 {
		t.Fatal("origin", res.Code)
	}
	var session struct {
		CSRF string `json:"csrf"`
	}
	if e := json.Unmarshal(call("GET", "/api/console/session", origin, nil, cookie).Body.Bytes(), &session); e != nil {
		t.Fatal(e)
	}
	form := url.Values{"csrf": {session.CSRF}, "name": {"Fixture account"}, "account_number": {"TEST ONLY"}, "instructions": {"Synthetic"}, "active": {"true"}}
	if res := call("POST", "/api/console/payment-accounts/0", origin, form, cookie); res.Code != 403 {
		t.Fatal("missing step-up", res.Code)
	}
	step := call("POST", "/api/security/reauthenticate", origin, url.Values{"csrf": {session.CSRF}, "password": {"fixture-only-owner"}}, cookie)
	if len(step.Result().Cookies()) != 1 {
		t.Fatal("reauth", step.Code)
	}
	cookie = step.Result().Cookies()[0]
	if e := json.Unmarshal(call("GET", "/api/console/session", origin, nil, cookie).Body.Bytes(), &session); e != nil {
		t.Fatal(e)
	}
	form.Set("csrf", session.CSRF)
	form.Set("csrf", "invalid")
	if res := call("POST", "/api/console/payment-accounts/0", origin, form, cookie); res.Code != 403 {
		t.Fatal("csrf", res.Code)
	}
	form.Set("csrf", session.CSRF)
	form.Set("qr", "invalid")
	if res := call("POST", "/api/console/payment-accounts/0", origin, form, cookie); res.Code != 400 {
		t.Fatal("invalid QR", res.Code)
	}
	var img bytes.Buffer
	if e := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	form.Set("qr", base64.StdEncoding.EncodeToString(img.Bytes()))
	if res := call("POST", "/api/console/payment-accounts/0", origin, form, cookie); res.Code != 204 {
		t.Fatal("create account", res.Code, res.Body.String())
	}
	var id int64
	if e := shop.QueryRow("SELECT max(id) FROM kbzpay_accounts").Scan(&id); e != nil {
		t.Fatal(e)
	}
	if res := call("GET", "/api/console/payment-accounts/"+strconv.FormatInt(id, 10)+"/qr", origin, nil, cookie); res.Code != 200 || res.Header().Get("Content-Type") != "image/png" {
		t.Fatal("QR", res.Code)
	}
	del := url.Values{"csrf": {session.CSRF}, "action": {"delete"}, "confirm": {"true"}}
	if res := call("POST", "/api/console/payment-accounts/"+strconv.FormatInt(id, 10), origin, del, cookie); res.Code != 204 {
		t.Fatal("delete", res.Code, res.Body.String())
	}
	var audits int
	if e := shop.QueryRow("SELECT count(*) FROM shop_settings_audit WHERE entity='kbzpay_accounts' AND entity_id=?", id).Scan(&audits); e != nil || audits < 2 {
		t.Fatal("audit", audits, e)
	}
	for _, query := range []string{"?from=bad", "?type=invalid"} {
		if res := call("GET", "/api/console/shop/transactions"+query, origin, nil, cookie); res.Code != 400 {
			t.Fatal("filter validation", res.Code)
		}
	}

}
