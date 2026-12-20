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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func automationInitData(token string, user int64, now time.Time) string {
	values := url.Values{
		"auth_date": {fmt.Sprint(now.Unix())},
		"user":      {fmt.Sprintf(`{"id":%d}`, user)},
	}
	seed := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = seed.Write([]byte(token))
	sig := hmac.New(sha256.New, seed.Sum(nil))
	_, _ = sig.Write([]byte("auth_date=" + values.Get("auth_date") + "\nuser=" + values.Get("user")))
	values.Set("hash", hex.EncodeToString(sig.Sum(nil)))
	return values.Encode()
}

func TestAutomationMiniAppConsentIsAuthenticatedScopedAndIdempotent(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	if err := migrateUnlimitedTerms(context.Background(), shop); err != nil {
		t.Fatal(err)
	}
	var groupID, planID, price int64
	if err := shop.QueryRow(`SELECT gp.group_id,gp.id,gp.price_mmk FROM group_plans gp WHERE gp.active=1 ORDER BY gp.id LIMIT 1`).Scan(&groupID, &planID, &price); err != nil {
		t.Fatal(err)
	}
	const token = "synthetic-automation-bot-token"
	const origin = "https://mini.fixture.test"
	now := nowForAutomationTest()
	mux := http.NewServeMux()
	mountAutomationCustomer(mux, shop, token, func() time.Time { return now }, origin)
	call := func(user int64, age time.Duration, method, path, requestOrigin string, body any, csrf string) *httptest.ResponseRecorder {
		var raw string
		if body != nil {
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw = string(encoded)
		}
		req := httptest.NewRequest(method, origin+path, strings.NewReader(raw))
		req.Header.Set("X-Telegram-Init-Data", automationInitData(token, user, now.Add(-age)))
		if requestOrigin != "" {
			req.Header.Set("Origin", requestOrigin)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		return out
	}
	if res := call(41, 0, http.MethodGet, "/api/customer/automation", origin, nil, ""); res.Code != 200 || !strings.Contains(res.Body.String(), `"mandates":[]`) {
		t.Fatal("verified customer could not list empty automation settings", res.Code, res.Body.String())
	}
	if res := call(41, 6*time.Minute, http.MethodGet, "/api/customer/automation", origin, nil, ""); res.Code != http.StatusUnauthorized {
		t.Fatal("stale Telegram initData was accepted", res.Code)
	}
	if res := call(41, 0, http.MethodGet, "/api/customer/automation", "https://attacker.fixture.test", nil, ""); res.Code != http.StatusForbidden {
		t.Fatal("foreign Origin was accepted", res.Code)
	}
	if res := call(41, 0, http.MethodPost, "/api/customer/automation/mandates", origin, map[string]any{}, ""); res.Code != http.StatusForbidden {
		t.Fatal("write without CSRF was accepted", res.Code)
	}
	stored := issuedClient{ID: "synthetic-api-renewal-client", Email: "api-renewal@example.test", SubID: "synthetic-api-renewal-sub", URI: "vless://synthetic", QuotaBytes: 30 << 30, ExpiryMS: now.Add(24 * time.Hour).UnixMilli(), DeviceLimit: 2}
	clientBytes, _ := json.Marshal(stored)
	row, err := shop.Exec(`INSERT INTO orders(user_id,plan,months,devices,amount,status,created,client_info,panel_id,inbound_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token,server_group_id,group_plan_id)
		VALUES(41,'Synthetic API renewal plan',0,2,?,'completed',?,?,?,?,?,?,?,2,'synthetic-api-e07-renewal',?,?)`, price, automationNow(now), string(clientBytes), 7, 13, "10", 30, price, groupID, planID)
	if err != nil {
		t.Fatal("insert isolated owned renewal key", err)
	}
	keyID, err := row.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	initData := automationInitData(token, 41, now)
	csrf := automationCSRF(initData, token)
	post := func(originValue string, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, origin+"/api/customer/automation/mandates", strings.NewReader(payload))
		req.Header.Set("Origin", originValue)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Telegram-Init-Data", initData)
		req.Header.Set("X-CSRF-Token", csrf)
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		return out
	}
	renewal := automationMandateInput{IdempotencyKey: "miniapp-renewal-consent-request-001", Kind: "renewal", KeyKind: "o", KeyID: keyID,
		GroupID: groupID, GroupPlanID: planID, TriggerKind: "expiry", TriggerValue: 7, FrequencyMinutes: 1440,
		DataPolicy: "add", TimePolicy: "add", MaxPerExecutionMMK: price, SpendingLimitMMK: price * 2,
		MaxExecutions: 2, Consent: true, ConsentRevision: automationConsentRevision}
	encoded, _ := json.Marshal(renewal)
	created := post(origin, string(encoded))
	if created.Code != http.StatusCreated {
		t.Fatal("authenticated customer could not consent to an owned-key renewal", created.Code, created.Body.String())
	}
	var first map[string]string
	if err := json.Unmarshal(created.Body.Bytes(), &first); err != nil || first["mandate_id"] == "" || first["state"] != "active" {
		t.Fatal("renewal consent response is incomplete", first, err)
	}
	replay := post(origin, string(encoded))
	var replayed map[string]string
	if replay.Code != http.StatusCreated || json.Unmarshal(replay.Body.Bytes(), &replayed) != nil || replayed["mandate_id"] != first["mandate_id"] {
		t.Fatal("identical renewal consent did not replay idempotently", replay.Code, replay.Body.String())
	}
	if res := call(42, 0, http.MethodGet, "/api/customer/automation", origin, nil, ""); res.Code != http.StatusOK || strings.Contains(res.Body.String(), first["mandate_id"]) {
		t.Fatal("another customer could read the renewal mandate", res.Code, res.Body.String())
	}
	var owner int64
	if err := shop.QueryRow(`SELECT customer_id FROM go_automation_mandates WHERE id=?`, first["mandate_id"]).Scan(&owner); err != nil || owner != 41 {
		t.Fatal("validated Telegram identity was not used for mandate ownership", owner, err)
	}
	renewal.SpendingLimitMMK = price * 3
	changed, _ := json.Marshal(renewal)
	if res := post(origin, string(changed)); res.Code != http.StatusConflict {
		t.Fatal("same idempotency key accepted changed renewal terms", res.Code, res.Body.String())
	}
	if res := call(41, 0, http.MethodPost, "/api/customer/automation/mandates/"+first["mandate_id"]+"/revoke", origin, nil, csrf); res.Code != http.StatusNoContent {
		t.Fatal("customer could not revoke their own renewal consent", res.Code, res.Body.String())
	}
	if res := call(42, 0, http.MethodPost, "/api/customer/automation/mandates/"+first["mandate_id"]+"/revoke", origin, nil, automationCSRF(automationInitData(token, 42, now), token)); res.Code != http.StatusNotFound {
		t.Fatal("customer could revoke another customer's renewal consent", res.Code, res.Body.String())
	}
	legacyPurchase := automationMandateInput{IdempotencyKey: "miniapp-recurring-purchase-denied", Kind: "purchase", GroupID: groupID, GroupPlanID: planID,
		TriggerKind: "schedule", FrequencyMinutes: 1440, MaxPerExecutionMMK: price, SpendingLimitMMK: price * 2,
		MaxExecutions: 2, Consent: true, ConsentRevision: automationConsentRevision}
	encoded, _ = json.Marshal(legacyPurchase)
	if res := post(origin, string(encoded)); res.Code != http.StatusBadRequest {
		t.Fatal("Mini App accepted a new recurring purchase mandate", res.Code, res.Body.String())
	}
	var mandates int
	if err := shop.QueryRow(`SELECT count(*) FROM go_automation_mandates WHERE kind='purchase'`).Scan(&mandates); err != nil || mandates != 0 {
		t.Fatal("rejected recurring purchase created historical mandate", mandates, err)
	}
}

func TestConfiguredMiniOriginRequiresPublicHTTPS(t *testing.T) {
	for _, value := range []string{"", "http://mini.example.test", "https://user@mini.example.test", "https://"} {
		if got := configuredMiniOrigin(value); got != "" {
			t.Fatalf("unsafe public URL %q produced Origin %q", value, got)
		}
	}
	if got := configuredMiniOrigin("https://mini.example.test/app"); got != "https://mini.example.test" {
		t.Fatalf("configured Mini App origin mismatch: %q", got)
	}
}

func TestAutomationAdminAuthorizationPolicyAndAudit(t *testing.T) {
	shop, adminPath := automationV18Fixture(t)
	if err := migrateUnlimitedTerms(context.Background(), shop); err != nil {
		t.Fatal(err)
	}
	adminDB, err := openAutomationAdminFixture(adminPath)
	if err != nil {
		t.Fatal(err)
	}
	defer adminDB.Close()
	metadata, err := os.ReadFile(filepath.Join(os.Getenv("SHOP_PHASE_B_DIR"), "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(metadata, &fixture); err != nil || fixture.Key == "" {
		t.Fatal("synthetic security key missing", err)
	}
	security := securityStore{db: adminDB, key: fixture.Key}
	now := time.Unix(59, 0)
	owner, err := security.login(context.Background(), "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal("synthetic Owner login", err)
	}
	adminToken, err := security.login(context.Background(), "fixture-admin", "fixture-only-admin", "287082", now)
	if err != nil {
		t.Fatal("synthetic Admin login", err)
	}
	if _, err := adminDB.Exec(`INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'keys' FROM admin_accounts WHERE role='admin'`); err != nil {
		t.Fatal(err)
	}
	const origin = "https://admin.fixture.test"
	mux := http.NewServeMux()
	mountAutomationAdmin(mux, security, shop, func() time.Time { return now }, origin)
	call := func(token, method, path string, values url.Values, requestOrigin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if requestOrigin != "" {
			req.Header.Set("Origin", requestOrigin)
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		return out
	}
	policyPath := "/api/admin/automation/policy"
	if res := call("", http.MethodGet, policyPath, nil, origin); res.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated policy read allowed", res.Code)
	}
	if res := call(adminToken, http.MethodGet, policyPath, nil, origin); res.Code != http.StatusForbidden {
		t.Fatal("Admin without keys permission read automation settings", res.Code)
	}
	if _, err := adminDB.Exec(`DELETE FROM admin_denied_permissions WHERE account_id=(SELECT id FROM admin_accounts WHERE role='admin') AND permission='keys'`); err != nil {
		t.Fatal(err)
	}
	if res := call(adminToken, http.MethodGet, policyPath, nil, origin); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"enabled":false`) {
		t.Fatal("authorized Admin could not read safe policy", res.Code, res.Body.String())
	}
	policy := url.Values{"enabled": {"1"}, "purchase_enabled": {"1"}, "renewal_enabled": {"0"}, "max_retries": {"2"}, "retry_cooldown_minutes": {"60"}, "min_frequency_minutes": {"1440"}, "max_frequency_minutes": {"525600"}, "max_per_execution_mmk": {"100000"}, "max_spending_limit_mmk": {"500000"}, "max_execution_count": {"10"}, "csrf": {csrfValue(adminToken)}}
	if res := call(adminToken, http.MethodPost, policyPath, policy, origin); res.Code != http.StatusForbidden {
		t.Fatal("Admin changed Owner-only global automation policy", res.Code, res.Body.String())
	}
	if res := call(owner, http.MethodPost, policyPath, policy, "https://foreign.fixture.test"); res.Code != http.StatusForbidden {
		t.Fatal("cross-origin Owner policy change accepted", res.Code)
	}
	policy.Set("csrf", csrfValue(owner))
	if res := call(owner, http.MethodPost, policyPath, policy, origin); res.Code != http.StatusBadRequest {
		t.Fatal("Owner legacy purchase policy field was accepted", res.Code, res.Body.String())
	}
	policy.Del("purchase_enabled")
	policy.Set("csrf", csrfValue(owner))
	policy.Set("renewal_enabled", "1")
	if res := call(owner, http.MethodPost, policyPath, policy, origin); res.Code != http.StatusNoContent {
		t.Fatal("Owner renewal policy update failed", res.Code, res.Body.String())
	}
	var enabled, purchases, renewals, audits int
	if err := shop.QueryRow(`SELECT enabled,purchase_enabled,renewal_enabled FROM go_automation_policy WHERE id=1`).Scan(&enabled, &purchases, &renewals); err != nil || enabled != 1 || purchases != 0 || renewals != 1 {
		t.Fatal("Owner policy was not persisted without recurring purchases", enabled, purchases, renewals, err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM go_automation_audit WHERE action='global_policy_changed' AND actor_type='admin'`).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("Owner policy change was not audited", audits, err)
	}
	var groupID, planID, price int64
	if err := shop.QueryRow(`SELECT gp.group_id,gp.id,gp.price_mmk FROM group_plans gp WHERE gp.active=1 ORDER BY gp.id LIMIT 1`).Scan(&groupID, &planID, &price); err != nil {
		t.Fatal(err)
	}
	mandate := insertLegacyPurchaseMandate(t, shop, 41, "legacy-admin-suspension-0001", planID, now)
	suspend := url.Values{"csrf": {csrfValue(adminToken)}, "reason": {"synthetic risk review"}}
	if res := call(adminToken, http.MethodPost, "/api/admin/automation/mandates/"+mandate+"/suspend", suspend, origin); res.Code != http.StatusNoContent {
		t.Fatal("authorized Admin could not suspend a mandate", res.Code, res.Body.String())
	}
	var mandateState string
	if err := shop.QueryRow(`SELECT state FROM go_automation_mandates WHERE id=?`, mandate).Scan(&mandateState); err != nil || mandateState != "suspended" {
		t.Fatal("Admin suspension did not persist", mandateState, err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM go_automation_audit WHERE mandate_id=? AND actor_type='admin' AND action='suspended'`, mandate).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("Admin suspension was not audited", audits, err)
	}
	if err := security.revoke(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	if res := call(owner, http.MethodGet, policyPath, nil, origin); res.Code != http.StatusForbidden {
		t.Fatal("revoked Owner session read automation settings", res.Code)
	}
}

func openAutomationAdminFixture(path string) (*sql.DB, error) {
	return sql.Open("sqlite", sqliteURI(path, "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
}

func TestAutomationCustomerNoticeOutboxDeliveryAndRetry(t *testing.T) {
	shop, adminPath := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	admin, err := openAutomationAdminFixture(adminPath)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := shop.Exec(`INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at) VALUES('automation-notice-test',41,'telegram_customer:automation','synthetic Burmese notice','2026-12-13T12:00:00Z','')`); err != nil {
		t.Fatal(err)
	}
	now := nowForAutomationTest()
	sends := 0
	worker := monitoringWorker{shop: shop, admin: admin, botToken: "synthetic", now: func() time.Time { return now }, send: func(context.Context, string, int64, string) error {
		sends++
		if sends == 1 {
			return errors.New("synthetic transport failure")
		}
		return nil
	}}
	allowed, err := worker.notificationRecipientActive(ctx, 41, "telegram_customer:automation")
	if err != nil || !allowed {
		t.Fatal("automation customer notices are not authorized for the existing outbox", allowed, err)
	}
	if allowed, err := worker.notificationRecipientActive(ctx, 999999, "telegram_customer:automation"); err != nil || allowed {
		t.Fatal("nonexistent customer was allowed to receive automation notice", allowed, err)
	}
	worker.drainOutbox(ctx, now)
	var attempts int
	var delivered sql.NullString
	if err := shop.QueryRow(`SELECT attempt_count,delivered_at FROM go_notification_outbox WHERE id='automation-notice-test'`).Scan(&attempts, &delivered); err != nil || attempts != 1 || delivered.Valid || sends != 1 {
		t.Fatal("failed delivery was not safely queued for retry", attempts, delivered, sends, err)
	}
	now = now.Add(2 * time.Second)
	worker.drainOutbox(ctx, now)
	if err := shop.QueryRow(`SELECT attempt_count,delivered_at FROM go_notification_outbox WHERE id='automation-notice-test'`).Scan(&attempts, &delivered); err != nil || attempts != 1 || !delivered.Valid || sends != 2 {
		t.Fatal("notification retry did not deliver once after transport recovery", attempts, delivered, sends, err)
	}
}
