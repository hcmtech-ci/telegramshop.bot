package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFinanceRoutes(t *testing.T) {
	_, dir := copyFixture(t)
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx := context.Background()
	if err := migrateAllocation(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if err := migrateGroupPlans(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if err := migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	const origin = "https://fixture.example.test"
	const fakeBot = "mock-fixture-bot-token"
	provider := &mockProvision{result: remoteSucceeded}
	renewal := &mockRenewal{outcome: remoteSucceeded, before: renewalEvidence{"fixture-client", renewalSnapshot{Quota: 30 << 30, Expiry: now.UnixMilli() + dayMS, Up: 16, Down: 32}}}
	capacity := &capacityService{shop: shop, now: func() time.Time { return now }, read: func(ctx context.Context, panelID int64) (remotePanelCapacity, error) {
		return syntheticCapacityRead(panelID, 13, 0, now)(ctx, panelID)
	}}
	var fixturePanelID int64
	handler := applicationRouter(securityStore{admin, ""}, appConfig{origin: origin, finance: shop, capacity: capacity, botToken: fakeBot, provision: provider, renewal: renewal,
		targetValidator: targetValidatorFunc(func(_ context.Context, panel, inbound int64) error {
			if panel == fixturePanelID && inbound == 13 {
				return nil
			}
			return errInvalid
		})}, func() time.Time { return now })
	call := func(method, path, from string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", from)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	path := "/api/finance/wallet/41"
	if call("GET", path, origin, nil, nil).Code != 401 {
		t.Fatal("unauthenticated read")
	}
	password := "fixture-only-owner"
	login := call("POST", "/login", origin, url.Values{"username": {"fixture-owner"}, "password": {password}}, nil)
	cookies := login.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal(login.Code)
	}
	cookie := cookies[0]
	if call("GET", "/api/panels", origin, nil, nil).Code != 401 {
		t.Fatal("unauthorized panel catalog")
	}
	panelInsert, err := shop.Exec(`INSERT INTO panels(name,base_url,username,password_enc,share_host,created,enabled) VALUES('Fixture second panel','https://private.example.test','fixture-management-user','fixture-encrypted-secret','vpn.example.test','fixture',1)`)
	if err != nil {
		t.Fatal(err)
	}
	fixturePanelID, err = panelInsert.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	panels := call("GET", "/api/panels", origin, nil, cookie)
	if panels.Code != 200 || !strings.Contains(panels.Body.String(), "Fixture second panel") || strings.Contains(panels.Body.String(), "fixture-encrypted-secret") || strings.Contains(panels.Body.String(), "fixture-management-user") {
		t.Fatal("panel catalog access or redaction failed")
	}
	csrf := func(c *http.Cookie) string {
		res := call("GET", "/api/security", origin, nil, c)
		var body struct{ CSRF string }
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &body) != nil || body.CSRF == "" {
			t.Fatal("missing session CSRF")
		}
		return body.CSRF
	}
	form := url.Values{"csrf": {csrf(cookie)}, "delta_mmk": {"50"}, "idempotency_key": {"fixture-adjust"}, "reason": {"fixture adjustment"}}
	if res := call("POST", path, origin, form, cookie); res.Code != 403 {
		t.Fatal("bypassed step-up", res.Code)
	}
	step := call("POST", "/api/security/reauthenticate", origin, url.Values{"csrf": {form.Get("csrf")}, "password": {password}}, cookie)
	cookies = step.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal(step.Code)
	}
	cookie = cookies[0]
	form.Set("csrf", csrf(cookie))
	if call("POST", path, "https://untrusted.test", form, cookie).Code != 403 || call("POST", path, origin, url.Values{}, cookie).Code != 403 {
		t.Fatal("cross-origin or missing CSRF accepted")
	}
	for i := 0; i < 2; i++ {
		if res := call("POST", path, origin, form, cookie); res.Code != 204 {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	if balance, err := walletBalance(ctx, shop, 41); err != nil || balance != 6050 {
		t.Fatal(balance, err)
	}
	if res := call("POST", "/api/finance/topups/1", origin, nil, nil); res.Code != 401 {
		t.Fatal("direct unauthorized top-up", res.Code)
	}
	customerCall := func(method, path string, user int64, form url.Values, stale bool) *httptest.ResponseRecorder {
		stamp := now
		if stale {
			stamp = stamp.Add(-10 * time.Minute)
		}
		fields := url.Values{"auth_date": {strconv.FormatInt(stamp.Unix(), 10)}, "user": {fmt.Sprintf(`{"id":%d}`, user)}}
		k := hmac.New(sha256.New, []byte("WebAppData"))
		k.Write([]byte(fakeBot))
		sig := hmac.New(sha256.New, k.Sum(nil))
		sig.Write([]byte("auth_date=" + fields.Get("auth_date") + "\nuser=" + fields.Get("user")))
		fields.Set("hash", hex.EncodeToString(sig.Sum(nil)))
		req := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Telegram-Init-Data", fields.Encode())
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	if customerCall("GET", "/api/customer/wallet", 41, nil, true).Code != 401 {
		t.Fatal("stale Telegram session accepted")
	}
	if call("GET", "/api/customer/wallet", origin, nil, nil).Code != 401 {
		t.Fatal("missing Telegram session accepted")
	}
	checkout := url.Values{"plan_id": {"9"}, "price_mmk": {"3000"}, "idempotency_key": {"fixture-order"}, "user_id": {"99"},
		"panel_id": {strconv.FormatInt(fixturePanelID, 10)}, "inbound_id": {"13"}}
	res := customerCall("POST", "/api/customer/checkout", 41, checkout, false)
	var result map[string]string
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &result) != nil || result["order_id"] == "" {
		t.Fatal(res.Code, res.Body.String())
	}
	order := result["order_id"]
	var initialReservation string
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id=?`, fmt.Sprintf("checkout:%d:%s", 41, "fixture-order")).Scan(&initialReservation); err != nil || initialReservation != "reserved" {
		t.Fatal("checkout did not reserve target capacity atomically", initialReservation, err)
	}
	badTarget := url.Values{}
	for key, values := range checkout {
		badTarget[key] = append([]string(nil), values...)
	}
	badTarget.Set("idempotency_key", "unsupported-panel")
	badTarget.Set("panel_id", "999")
	if rejected := customerCall("POST", "/api/customer/checkout", 41, badTarget, false); rejected.Code != 400 {
		t.Fatal("unsupported target was not rejected before reservation", rejected.Code)
	}
	var balanceAfterReservation, balanceAfterRejected int64
	if err := shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&balanceAfterReservation); err != nil {
		t.Fatal(err)
	}
	badTarget.Set("idempotency_key", "unconfigured-inbound")
	badTarget.Set("panel_id", strconv.FormatInt(fixturePanelID, 10))
	badTarget.Set("inbound_id", "999")
	if rejected := customerCall("POST", "/api/customer/checkout", 41, badTarget, false); rejected.Code != 400 {
		t.Fatal("unsupported inbound was accepted", rejected.Code)
	}
	if err := shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&balanceAfterRejected); err != nil || balanceAfterReservation != balanceAfterRejected {
		t.Fatal("unsupported target reserved customer funds", balanceAfterReservation, balanceAfterRejected, err)
	}
	adminOrder := "/api/finance/orders/" + order
	orderAction := url.Values{"csrf": {form.Get("csrf")}, "decision": {"provision"}, "panel_id": {strconv.FormatInt(fixturePanelID, 10)}, "inbound_id": {"13"}}
	conflictingTarget := url.Values{}
	for key, values := range orderAction {
		conflictingTarget[key] = append([]string(nil), values...)
	}
	conflictingTarget.Set("panel_id", "7")
	if conflict := call("POST", adminOrder, origin, conflictingTarget, cookie); conflict.Code != 409 {
		t.Fatal("Admin changed the customer's reserved target", conflict.Code, conflict.Body.String())
	}
	if claimed := call("POST", adminOrder, origin, orderAction, cookie); claimed.Code != 204 {
		var state, status string
		_ = shop.QueryRow(`SELECT p.state,o.status FROM go_provisioning_operations p JOIN orders o ON o.id=p.order_id WHERE o.id=?`, order).Scan(&state, &status)
		t.Fatal("order not claimed by Admin", claimed.Code, claimed.Body.String(), "provider calls", provider.creates, "state", state, "order status", status)
	}
	if customerCall("GET", "/api/customer/keys/order/"+order, 41, nil, false).Code != 404 {
		t.Fatal("unsettled key exposed")
	}
	orderAction.Set("decision", "reconcile")
	if call("POST", adminOrder, origin, orderAction, cookie).Code != 204 {
		t.Fatal("order not reconciled by Admin")
	}
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id=?`, fmt.Sprintf("checkout:%d:%s", 41, "fixture-order")).Scan(&initialReservation); err != nil || initialReservation != "confirmed" {
		t.Fatal("verified checkout provisioning did not confirm the capacity reservation", initialReservation, err)
	}
	if res := customerCall("GET", "/api/customer/keys/order/"+order, 41, nil, false); res.Code != 200 || !strings.Contains(res.Body.String(), "vless://synthetic") {
		t.Fatal("key not available to owner", res.Code)
	}
	if customerCall("GET", "/api/customer/keys/order/"+order, 99, nil, false).Code != 404 || customerCall("GET", "/api/customer/orders/"+order, 99, nil, false).Code != 404 {
		t.Fatal("different customer accessed key or order")
	}
	var renewalID int64
	if err := shop.QueryRow("SELECT id FROM key_renewals WHERE user_id=41").Scan(&renewalID); err != nil {
		t.Fatal(err)
	}
	renewalAction := url.Values{"csrf": {form.Get("csrf")}, "decision": {"approve"}, "data_policy": {"keep"}, "time_policy": {"add"}}
	renewalPath := fmt.Sprintf("/api/finance/renewals/%d", renewalID)
	if call("POST", renewalPath, origin, renewalAction, cookie).Code != 204 {
		t.Fatal("renewal not reserved")
	}
	renewalAction.Set("decision", "reconcile")
	if call("POST", renewalPath, origin, renewalAction, cookie).Code != 204 {
		t.Fatal("renewal not reconciled")
	}
	if amount, err := walletBalance(ctx, shop, 41); err != nil || amount != 50 {
		t.Fatal(amount, err)
	}
	var attempted string
	first := financialDispatcher{store: shop, send: func(_ context.Context, n financialNotice) error {
		attempted = n.ID
		return errors.New("mock unavailable")
	}}
	if err := first.drain(ctx, now); err == nil || attempted == "" {
		t.Fatal("failed notification was lost", err)
	}
	sent := map[string]int{}
	second := financialDispatcher{store: open("shop.sqlite3"), send: func(_ context.Context, n financialNotice) error {
		if n.Customer != 41 {
			t.Fatal("wrong notice recipient", n.Customer)
		}
		sent[n.ID]++
		return nil
	}}
	for i := 0; i < 2; i++ {
		if err := second.drain(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 3 || sent[attempted] != 1 {
		t.Fatal("notification recovery mismatch", sent)
	}
	for id, count := range sent {
		if count != 1 {
			t.Fatalf("notification %s delivered %d times", id, count)
		}
	}

	var sg int64
	if err := shop.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&sg); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", fixturePanelID, sg); err != nil {
		t.Fatal(err)
	}
	groupsPath := "/api/customer/server-groups"
	if call("GET", groupsPath, origin, nil, nil).Code != 401 || customerCall("GET", groupsPath, 41, nil, true).Code != 401 {
		t.Fatal("unauthenticated group discovery")
	}
	if res := customerCall("GET", groupsPath, 41, nil, false); res.Code != 200 || !strings.Contains(res.Body.String(), "Singapore Servers") {
		t.Fatal(res.Code, res.Body.String())
	}
	groupForm := url.Values{"group_id": {strconv.FormatInt(sg, 10)}, "plan_id": {"9"}, "price_mmk": {"3000"}, "idempotency_key": {"group-api-order"}}
	if _, err := shop.Exec("UPDATE server_groups SET status='paused' WHERE id=?", sg); err != nil {
		t.Fatal(err)
	}
	groupOffersPath := "/api/customer/server-groups/" + strconv.FormatInt(sg, 10) + "/plans"
	if res := customerCall("GET", groupOffersPath, 41, nil, false); res.Code != 404 {
		t.Fatal("paused group offers remained available", res.Code, res.Body.String())
	}
	if res := customerCall("POST", "/api/customer/checkout", 41, groupForm, false); res.Code != 503 {
		t.Fatal(res.Code, res.Body.String())
	}
	if res := customerCall("GET", groupsPath, 41, nil, false); res.Code != 200 || strings.Contains(res.Body.String(), "Singapore Servers") {
		t.Fatal(res.Code, res.Body.String())
	}
	if _, err := shop.Exec("UPDATE server_groups SET status='active' WHERE id=?", sg); err != nil {
		t.Fatal(err)
	}
	if res := customerCall("GET", groupOffersPath, 41, nil, false); res.Code != 200 || !strings.Contains(res.Body.String(), `"group_id":`) {
		t.Fatal("active group offers were not returned", res.Code, res.Body.String())
	}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		_, err := changeWallet(ctx, c, 41, 3000, 0, "synthetic grouped checkout funds", now.UTC().Format(time.RFC3339Nano))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	groupForm.Set("panel_id", strconv.FormatInt(fixturePanelID, 10))
	if res := customerCall("POST", "/api/customer/checkout", 41, groupForm, false); res.Code != 400 {
		t.Fatal(res.Code, res.Body.String())
	}
	groupForm.Del("panel_id")
	firstGroup := customerCall("POST", "/api/customer/checkout", 41, groupForm, false)
	secondGroup := customerCall("POST", "/api/customer/checkout", 41, groupForm, false)
	if firstGroup.Code != 200 || secondGroup.Code != 200 || firstGroup.Body.String() != secondGroup.Body.String() {
		t.Fatal(firstGroup.Code, firstGroup.Body.String(), secondGroup.Code, secondGroup.Body.String())
	}
	var grouped map[string]string
	if json.Unmarshal(firstGroup.Body.Bytes(), &grouped) != nil || grouped["order_id"] == "" {
		t.Fatal(firstGroup.Body.String())
	}
	if res := customerCall("GET", "/api/customer/orders/"+grouped["order_id"], 42, nil, false); res.Code != 404 {
		t.Fatal(res.Code, res.Body.String())
	}
	if amount, err := walletBalance(ctx, shop, 41); err != nil || amount != 50 {
		t.Fatal(amount, err)
	}
	if res := customerCall("GET", "/api/customer/server-groups/"+strconv.FormatInt(sg, 10)+"/plans", 41, nil, false); res.Code != 200 || !strings.Contains(res.Body.String(), `"price_mmk":3000`) {
		t.Fatal("authenticated group offer list missing server-priced offer", res.Code, res.Body.String())
	}
	if _, err := shop.Exec("UPDATE users SET balance=balance+10000 WHERE id=41"); err != nil {
		t.Fatal(err)
	}
	var groupOffer int64
	if err := shop.QueryRow("SELECT id FROM group_plans WHERE group_id=? AND source_plan_id=9 AND active=1", sg).Scan(&groupOffer); err != nil {
		t.Fatal(err)
	}
	planCheckout := url.Values{"group_id": {strconv.FormatInt(sg, 10)}, "group_plan_id": {strconv.FormatInt(groupOffer, 10)}, "quoted_price_mmk": {"2999"}, "idempotency_key": {"phase-e06-offer"}}
	if stale := customerCall("POST", "/api/customer/checkout", 41, planCheckout, false); stale.Code != 409 {
		t.Fatal("stale offer quote was not rejected", stale.Code, stale.Body.String())
	}
	planCheckout.Set("quoted_price_mmk", "3000")
	firstOffer := customerCall("POST", "/api/customer/checkout", 41, planCheckout, false)
	secondOffer := customerCall("POST", "/api/customer/checkout", 41, planCheckout, false)
	if firstOffer.Code != 200 || secondOffer.Code != 200 || firstOffer.Body.String() != secondOffer.Body.String() {
		t.Fatal("group offer checkout was not idempotent", firstOffer.Code, firstOffer.Body.String(), secondOffer.Code, secondOffer.Body.String())
	}
	var planSnapshot, groupSnapshot, amountSnapshot int64
	if err := shop.QueryRow("SELECT group_plan_id,server_group_id,amount FROM orders WHERE checkout_token='checkout:41:phase-e06-offer'").Scan(&planSnapshot, &groupSnapshot, &amountSnapshot); err != nil || planSnapshot != groupOffer || groupSnapshot != sg || amountSnapshot != 3000 {
		t.Fatal("group offer was not immutably snapshotted", planSnapshot, groupSnapshot, amountSnapshot, err)
	}
	if amount, err := walletBalance(ctx, shop, 41); err != nil || amount != 7050 {
		t.Fatal("group offer charged incorrectly or more than once", amount, err)
	}
	var offerOrder, offerPanel, offerInbound int64
	if err := shop.QueryRow(`SELECT o.id,p.panel_id,p.inbound_id FROM orders o JOIN go_provisioning_operations p ON p.order_id=o.id WHERE o.checkout_token='checkout:41:phase-e06-offer'`).Scan(&offerOrder, &offerPanel, &offerInbound); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`UPDATE orders SET status='completed',client_info='{"email":"api-renewal-fixture"}',panel_id=?,inbound_id=?,server_group_id=? WHERE id=?`, offerPanel, offerInbound, sg, offerOrder); err != nil {
		t.Fatal(err)
	}
	renewalOffersPath := fmt.Sprintf("/api/customer/keys/order/%d/renewal-plans", offerOrder)
	if res := customerCall("GET", renewalOffersPath, 41, nil, false); res.Code != 200 || !strings.Contains(res.Body.String(), `"group_id":`) {
		t.Fatal("customer renewal offers did not return the existing key's group", res.Code, res.Body.String())
	}
	if res := customerCall("GET", renewalOffersPath, 99, nil, false); res.Code != 404 {
		t.Fatal("another customer read renewal offers for this key", res.Code, res.Body.String())
	}
	renewPath := fmt.Sprintf("/api/customer/keys/order/%d/renewals", offerOrder)
	renewForm := url.Values{"group_plan_id": {strconv.FormatInt(groupOffer, 10)}, "quoted_price_mmk": {"2999"}}
	if stale := customerCall("POST", renewPath, 41, renewForm, false); stale.Code != 409 {
		t.Fatal("stale renewal quote accepted", stale.Code, stale.Body.String())
	}
	renewForm.Set("quoted_price_mmk", "3000")
	firstRenew := customerCall("POST", renewPath, 41, renewForm, false)
	secondRenew := customerCall("POST", renewPath, 41, renewForm, false)
	if firstRenew.Code != 200 || secondRenew.Code != 200 || firstRenew.Body.String() != secondRenew.Body.String() {
		t.Fatal("renewal request was not idempotent", firstRenew.Code, firstRenew.Body.String(), secondRenew.Code, secondRenew.Body.String())
	}
	var renewalGroup, renewalOffer, renewalPrice int64
	if err := shop.QueryRow("SELECT server_group_id,group_plan_id,price_mmk FROM key_renewals WHERE key_kind='o' AND key_id=? AND status='pending'", offerOrder).Scan(&renewalGroup, &renewalOffer, &renewalPrice); err != nil || renewalGroup != sg || renewalOffer != groupOffer || renewalPrice != 3000 {
		t.Fatal("renewal did not snapshot its group and price", renewalGroup, renewalOffer, renewalPrice, err)
	}
	if _, err := shop.Exec("UPDATE group_plans SET price_mmk=4000 WHERE id=?", groupOffer); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT price_mmk FROM key_renewals WHERE key_kind='o' AND key_id=? AND status='pending'", offerOrder).Scan(&renewalPrice); err != nil || renewalPrice != 3000 {
		t.Fatal("catalog edit rewrote pending renewal price", renewalPrice, err)
	}
}
