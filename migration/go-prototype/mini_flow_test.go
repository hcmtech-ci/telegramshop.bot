package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestMiniCheckoutAndRedeemReplay(t *testing.T) {
	ctx := context.Background()
	shop, adminPath := automationV18Fixture(t)
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err = admin.Exec("UPDATE admin_accounts SET telegram_id=901 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	var panel, group, plan, price int64
	if err = shop.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	if err = shop.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&group); err != nil {
		t.Fatal(err)
	}
	if _, err = shop.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group); err != nil {
		t.Fatal(err)
	}
	if err = shop.QueryRow("SELECT id,price_mmk FROM group_plans WHERE group_id=? AND active=1 ORDER BY id LIMIT 1", group).Scan(&plan, &price); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	cap := &capacityService{shop: shop, now: func() time.Time { return now }, read: syntheticCapacityRead(panel, 13, 0, now)}
	sec := securityStore{db: admin}
	bot := goTelegramBot{shop: shop, admin: sec, capacity: cap, now: func() time.Time { return now }}
	codes, err := bot.createRedeemBatchTarget(ctx, 901, "sg", 30, 0, 0, group)
	if err != nil {
		t.Fatal(err)
	}
	provider := &redeemProvisionMock{}
	store := financeStore{shop: shop, security: sec, capacity: cap}
	const origin = "https://mini.example.test"
	const token = "synthetic-mini-token"
	mux := http.NewServeMux()
	mountCustomerFinance(mux, store, token, func() time.Time { return now }, panelStore{}, nil, nil, origin+"/mini")
	mountMiniCustomer(mux, store, token, origin, func() time.Time { return now }, panelStore{}, nil, provider)
	raw := automationInitData(token, 41, now)
	call := func(method, path, body, session, csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.Header.Set("X-Telegram-Init-Data", raw)
		r.Header.Set("X-Mini-Session", session)
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	w := call("GET", "/api/mini/session", "", "", "")
	var sess struct {
		Token string `json:"session_token"`
		CSRF  string `json:"csrf_token"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &sess) != nil || sess.Token == "" {
		t.Fatal("session", w.Code)
	}
	before, err := walletBalance(ctx, shop, 41)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"group_id": {intText(group)}, "group_plan_id": {intText(plan)}, "quoted_price_mmk": {intText(price)}, "idempotency_key": {"mini_checkout_fixture_001"}}
	for i := 0; i < 2; i++ {
		w = call("POST", "/api/mini/checkout", form.Encode(), sess.Token, sess.CSRF)
		if w.Code != 200 {
			t.Fatal("checkout", w.Code, w.Body.String())
		}
	}
	after, err := walletBalance(ctx, shop, 41)
	if err != nil || after != before-price {
		t.Fatal("duplicate debit", before, after, err)
	}
	for i := 0; i < 2; i++ {
		w = call("POST", "/api/mini/redeem", url.Values{"code": {codes[0]}}.Encode(), sess.Token, sess.CSRF)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "completed") {
			t.Fatal("redeem", w.Code, w.Body.String())
		}
	}
	if provider.calls.Load() != 1 {
		t.Fatal("duplicate remote creation", provider.calls.Load())
	}
	var used int
	if shop.QueryRow("SELECT use_count FROM redeem_codes WHERE code=?", codes[0]).Scan(&used) != nil || used != 1 {
		t.Fatal("duplicate redemption", used)
	}
}
