package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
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

type manualProvision struct {
	calls   int
	outcome provisionResult
}

func (m *manualProvision) ValidateTarget(_ context.Context, panel, inbound int64) error {
	if panel != 8 || inbound != 13 {
		return errInvalid
	}
	return nil
}
func (m *manualProvision) Create(_ context.Context, op provisionOperation) (provisionResult, issuedClient) {
	m.calls++
	outcome := m.outcome
	if outcome == "" {
		outcome = remoteSucceeded
	}
	return outcome, issuedClient{ID: op.ClientID, Email: op.Email, SubID: op.SubID,
		URI: "vless://synthetic", QuotaBytes: op.QuotaBytes, ExpiryMS: op.ExpiryMS, DeviceLimit: op.DeviceLimit}
}
func (m *manualProvision) Reconcile(ctx context.Context, op provisionOperation) (provisionResult, issuedClient) {
	return m.Create(ctx, op)
}

func TestManualIssueFreeAndWalletCharge(t *testing.T) {
	_, dir := copyFixture(t)
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx, now := context.Background(), time.Now().UTC()
	if err := migrateCapacity(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO panels(id,name,base_url,username,password_enc,share_host,created,enabled) VALUES(8,'fixture','https://panel.fixture.test','','','vpn.fixture.test','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	security := securityStore{admin, ""}
	token, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`INSERT INTO admin_security_events(account_id,action,created_at) VALUES(1,?,?)`, financeReauthEvent(token), now.Unix()); err != nil {
		t.Fatal(err)
	}
	const origin = "https://fixture.example.test"
	const fakeBot = "fixture-only-bot-token"
	provider := &manualProvision{}
	capacity := &capacityService{shop: shop, now: func() time.Time { return now }, read: syntheticCapacityRead(8, 13, 0, now)}
	handler := applicationRouter(security, appConfig{origin: origin, finance: shop, capacity: capacity, botToken: fakeBot, provision: provider}, func() time.Time { return now })
	loginCookie := &http.Cookie{Name: sessionCookie, Value: token}
	call := func(method, path string, values url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		req.AddCookie(loginCookie)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	csrfResponse := call("GET", "/api/security", nil)
	var securityBody struct {
		CSRF string `json:"csrf"`
	}
	if csrfResponse.Code != 200 || json.Unmarshal(csrfResponse.Body.Bytes(), &securityBody) != nil || securityBody.CSRF == "" {
		t.Fatal("could not obtain CSRF token", csrfResponse.Code)
	}
	if _, err := admin.Exec(`INSERT INTO admin_security_events(account_id,action,created_at) VALUES(1,?,?)`, financeReauthEvent(token), now.Unix()); err != nil {
		t.Fatal(err)
	}
	makeQuote := func(nonce, user, name, mode, price string) url.Values {
		return url.Values{"csrf": {securityBody.CSRF}, "nonce": {nonce}, "user_id": {user}, "name": {name},
			"username": {""}, "plan_id": {"0"}, "plan_name": {"Manual 10GB"}, "quota_gb": {"10"},
			"validity_days": {"30"}, "device_limit": {"2"}, "price_mmk": {price}, "charge_mode": {mode},
			"panel_id": {"8"}, "inbound_id": {"13"}}
	}
	issue := func(values url.Values) int64 {
		t.Helper()
		preview := call("POST", "/api/finance/manual-issues/preview", values)
		var body struct {
			IssueID int64            `json:"issue_id"`
			Quote   manualIssueQuote `json:"quote"`
		}
		if preview.Code != 200 || json.Unmarshal(preview.Body.Bytes(), &body) != nil || body.IssueID < 1 || body.Quote.UserID < 1 {
			t.Fatal("manual preview was rejected", preview.Code, preview.Body.String())
		}
		confirmed := call("POST", fmt.Sprintf("/api/finance/manual-issues/%d/confirm", body.IssueID), url.Values{"csrf": {securityBody.CSRF}})
		var result struct {
			OrderID  int64  `json:"order_id"`
			Status   string `json:"status"`
			Delivery string `json:"customer_delivery"`
		}
		if confirmed.Code != 200 || json.Unmarshal(confirmed.Body.Bytes(), &result) != nil || result.OrderID < 1 || result.Status != "completed" || result.Delivery != "pending" {
			t.Fatal("manual issuance did not complete", confirmed.Code, confirmed.Body.String())
		}
		repeated := call("POST", fmt.Sprintf("/api/finance/manual-issues/%d/confirm", body.IssueID), url.Values{"csrf": {securityBody.CSRF}})
		if repeated.Code != 200 || provider.calls == 0 {
			t.Fatal("repeated confirmation failed", repeated.Code, repeated.Body.String())
		}
		return result.OrderID
	}
	before, err := walletBalance(ctx, shop, 41)
	if err != nil {
		t.Fatal(err)
	}
	freeOrder := issue(makeQuote("manual-free-fixture", "777", "U Kyaw", "free", "0"))
	var reservationState string
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id='manual:manual-free-fixture'`).Scan(&reservationState); err != nil || reservationState != "confirmed" {
		t.Fatal("manual issuance did not confirm the reserved slot", reservationState, err)
	}
	if user, err := walletBalance(ctx, shop, 777); err != nil || user != 0 {
		t.Fatal("free issuance created or charged a wallet unexpectedly", user, err)
	}
	var state string
	if err := shop.QueryRow(`SELECT status FROM orders WHERE id=?`, freeOrder).Scan(&state); err != nil || state != "completed" {
		t.Fatal("free key order not recorded", state, err)
	}
	var issueID int64
	if err := shop.QueryRow("SELECT id FROM manual_key_issues WHERE order_id=?", freeOrder).Scan(&issueID); err != nil {
		t.Fatal(err)
	}
	credentialPath := fmt.Sprintf("/api/finance/manual-issues/%d/credential", issueID)
	credential := func(kind, format string) *httptest.ResponseRecorder {
		return call("POST", credentialPath, url.Values{"csrf": {securityBody.CSRF}, "kind": {kind}, "format": {format}})
	}
	if got := credential("direct", "copy"); got.Code != 200 || !strings.Contains(got.Body.String(), "vless://synthetic") {
		t.Fatal("direct credential unavailable", got.Code)
	}
	if got := credential("direct", "qr"); got.Code != 200 || got.Header().Get("Content-Type") != "image/png" {
		t.Fatal("direct QR unavailable", got.Code)
	}
	if got := credential("subscription", "copy"); got.Code != 404 {
		t.Fatal("unsupported subscription was exposed", got.Code)
	}
	if got := call("POST", credentialPath, url.Values{"kind": {"direct"}, "format": {"copy"}}); got.Code != 403 {
		t.Fatal("credential accepted without CSRF", got.Code)
	}
	var audits int
	if err := shop.QueryRow("SELECT count(*) FROM manual_key_issue_audit WHERE issue_id=? AND action LIKE 'credential_%'", issueID).Scan(&audits); err != nil || audits != 2 {
		t.Fatal("credential audit mismatch", audits, err)
	}
	telegramCall := func(user int64, path string) *httptest.ResponseRecorder {
		fields := url.Values{"auth_date": {strconv.FormatInt(now.Unix(), 10)}, "user": {fmt.Sprintf(`{"id":%d}`, user)}}
		first := hmac.New(sha256.New, []byte("WebAppData"))
		first.Write([]byte(fakeBot))
		second := hmac.New(sha256.New, first.Sum(nil))
		second.Write([]byte("auth_date=" + fields.Get("auth_date") + "\nuser=" + fields.Get("user")))
		fields.Set("hash", hex.EncodeToString(second.Sum(nil)))
		req := httptest.NewRequest("GET", origin+path, nil)
		req.Header.Set("X-Telegram-Init-Data", fields.Encode())
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	if got := telegramCall(777, fmt.Sprintf("/api/customer/keys/order/%d", freeOrder)); got.Code != 200 || !strings.Contains(got.Body.String(), "vless://synthetic") {
		t.Fatal("manual key is not available to its later Telegram owner", got.Code, got.Body.String())
	}
	if got := telegramCall(778, fmt.Sprintf("/api/customer/keys/order/%d", freeOrder)); got.Code != 404 {
		t.Fatal("different Telegram customer accessed the issued key", got.Code)
	}
	paidOrder := issue(makeQuote("manual-paid-fixture", "41", "", "wallet", "1000"))
	if after, err := walletBalance(ctx, shop, 41); err != nil || after != before-1000 {
		t.Fatal("wallet charge was not applied exactly once", after, err)
	}
	provider.outcome = remoteFailed
	failedValues := makeQuote("manual-failed-fixture", "41", "", "wallet", "1000")
	failedPreview := call("POST", "/api/finance/manual-issues/preview", failedValues)
	var failedBody struct {
		IssueID int64 `json:"issue_id"`
	}
	if failedPreview.Code != 200 || json.Unmarshal(failedPreview.Body.Bytes(), &failedBody) != nil {
		t.Fatal("could not preview refundable issuance", failedPreview.Code)
	}
	failedConfirm := call("POST", fmt.Sprintf("/api/finance/manual-issues/%d/confirm", failedBody.IssueID), url.Values{"csrf": {securityBody.CSRF}})
	if failedConfirm.Code != 200 || !strings.Contains(failedConfirm.Body.String(), `"status":"refunded"`) {
		t.Fatal("verified remote failure did not refund", failedConfirm.Code, failedConfirm.Body.String())
	}
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id='manual:manual-failed-fixture'`).Scan(&reservationState); err != nil || reservationState != "released" {
		t.Fatal("verified provisioning failure did not release reserved capacity", reservationState, err)
	}
	failedRepeat := call("POST", fmt.Sprintf("/api/finance/manual-issues/%d/confirm", failedBody.IssueID), url.Values{"csrf": {securityBody.CSRF}})
	if failedRepeat.Code != 200 || !strings.Contains(failedRepeat.Body.String(), `"status":"refunded"`) {
		t.Fatal("repeated refunded issuance was not idempotent", failedRepeat.Code, failedRepeat.Body.String())
	}
	if after, err := walletBalance(ctx, shop, 41); err != nil || after != before-1000 {
		t.Fatal("verified failure refund was not applied exactly once", after, err)
	}
	if provider.calls != 3 {
		t.Fatal("duplicate confirmation repeated remote provisioning", provider.calls)
	}
	var issues int
	if err := shop.QueryRow(`SELECT count(*) FROM manual_key_issues WHERE status='issued' AND order_id IN (?,?)`, freeOrder, paidOrder).Scan(&issues); err != nil || issues != 2 {
		t.Fatal("manual issuance history was not retained", issues, err)
	}
}

func TestManualGroupPlanQuoteUsesAuthoritativeTerms(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("CREATE TABLE group_plans(id INTEGER,group_id INTEGER,name TEXT,quota_gb TEXT,validity_days INTEGER,device_limit INTEGER,price_mmk INTEGER,active INTEGER); CREATE TABLE users(id INTEGER,name TEXT,username TEXT); INSERT INTO group_plans VALUES(7,2,'Fixture plan','10',30,2,3000,1)")
	if err != nil {
		t.Fatal(err)
	}
	quote := func(group string) (manualIssueQuote, error) {
		v := url.Values{"nonce": {"fixture-group-plan"}, "user_id": {"777"}, "name": {"Fixture"}, "group_id": {group}, "plan_id": {"0"}, "group_plan_id": {"7"}, "charge_mode": {"wallet"}, "price_mmk": {"1"}}
		r := httptest.NewRequest("POST", "/", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		return manualQuoteFromForm(r, db)
	}
	q, err := quote("2")
	if err != nil || q.Price != 3000 || q.Amount != 3000 || q.QuotaGB != "10" || q.GroupPlanID != 7 {
		t.Fatal("unexpected quote", q, err)
	}
	if _, err = quote("3"); err == nil {
		t.Fatal("accepted foreign group plan")
	}
}
