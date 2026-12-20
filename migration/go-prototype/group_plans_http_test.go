package main

import (
	"context"
	"database/sql"
	"encoding/json"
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

func TestGroupPlansAPIRequiresPlanPermissionCSRFAndAudits(t *testing.T) {
	shop, adminPath := capacityFixture(t)
	if err := migrateGroupPlans(context.Background(), shop); err != nil {
		t.Fatal(err)
	}
	if err := migrateUnlimitedTerms(context.Background(), shop); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	metadata, err := os.ReadFile(filepath.Join(os.Getenv("SHOP_PHASE_B_DIR"), "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(metadata, &fixture); err != nil || fixture.Key == "" {
		t.Fatal("synthetic owner key missing", err)
	}
	security := securityStore{db: admin, key: fixture.Key}
	now := time.Unix(59, 0)
	owner, err := security.login(context.Background(), "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	adminToken, err := security.login(context.Background(), "fixture-admin", "fixture-only-admin", "287082", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'plans' FROM admin_accounts WHERE role='admin'"); err != nil {
		t.Fatal(err)
	}
	const origin = "https://plans.fixture.test"
	api := applicationRouter(security, appConfig{origin: origin, finance: shop}, func() time.Time { return now })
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
		api.ServeHTTP(out, req)
		return out
	}
	var group int64
	if err := shop.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&group); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/groups/%d/plans", group)
	if res := call("", http.MethodGet, path, nil, origin); res.Code != 401 {
		t.Fatal("unauthenticated plan list allowed", res.Code)
	}
	if res := call(adminToken, http.MethodGet, path, nil, origin); res.Code != 403 {
		t.Fatal("Admin without plans permission allowed", res.Code)
	}
	if _, err := admin.Exec("DELETE FROM admin_denied_permissions WHERE account_id=(SELECT id FROM admin_accounts WHERE role='admin') AND permission='plans'"); err != nil {
		t.Fatal(err)
	}
	if res := call(adminToken, http.MethodGet, path, nil, origin); res.Code != 200 {
		t.Fatal("permission change was not effective for the active Admin session", res.Code)
	}
	list := call(owner, http.MethodGet, path, nil, origin)
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"source_plan_id":9`) || strings.Contains(list.Body.String(), "password") {
		t.Fatal("group plan list did not preserve a configured source offer", list.Code, list.Body.String())
	}
	form := url.Values{"code": {"myanmar-premium"}, "name": {"Myanmar Premium"}, "quota_gb": {"25"}, "validity_days": {"45"}, "price_mmk": {"7500"}, "device_limit": {"3"}, "active": {"true"}}
	if res := call(owner, http.MethodPost, path, form, origin); res.Code != 403 {
		t.Fatal("write without CSRF accepted", res.Code)
	}
	form.Set("csrf", csrfValue(owner))
	if res := call(owner, http.MethodPost, path, form, "https://foreign.fixture.test"); res.Code != 403 {
		t.Fatal("cross-origin plan write accepted", res.Code)
	}
	create := func(values url.Values) *httptest.ResponseRecorder {
		values.Set("csrf", csrfValue(owner))
		return call(owner, http.MethodPost, path, values, origin)
	}
	if res := create(url.Values{"code": {"bad"}, "name": {"Bad"}, "quota_gb": {"25"}, "validity_days": {"45"}, "price_mmk": {"-1"}, "device_limit": {"3"}}); res.Code != 400 {
		t.Fatal("invalid negative price accepted", res.Code, res.Body.String())
	}
	created := create(form)
	if created.Code != http.StatusCreated {
		t.Fatal("group plan create failed", created.Code, created.Body.String())
	}
	var plan int64
	if err := shop.QueryRow("SELECT id FROM group_plans WHERE group_id=? AND code='myanmar-premium'", group).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	adminForm := url.Values{"csrf": {csrfValue(adminToken)}, "code": {"admin-offer"}, "name": {"Admin Offer"}, "quota_gb": {"5"}, "validity_days": {"15"}, "price_mmk": {"1200"}, "device_limit": {"1"}, "active": {"true"}}
	if res := call(adminToken, http.MethodPost, path, adminForm, origin); res.Code != http.StatusCreated {
		t.Fatal("authorized Admin could not create a group offer", res.Code, res.Body.String())
	}
	var adminAudits int
	if err := shop.QueryRow("SELECT count(*) FROM group_plan_audit WHERE actor_role='admin' AND action='created'").Scan(&adminAudits); err != nil || adminAudits != 1 {
		t.Fatal("Admin plan mutation was not audited", adminAudits, err)
	}
	itemPath := fmt.Sprintf("%s/%d", path, plan)
	update := url.Values{"csrf": {csrfValue(owner)}, "code": {"myanmar-premium"}, "name": {"Myanmar Premium Plus"}, "quota_gb": {"30"}, "validity_days": {"60"}, "price_mmk": {"8900"}, "device_limit": {"4"}, "active": {"true"}}
	if res := call(owner, http.MethodPut, itemPath, update, origin); res.Code != 204 {
		t.Fatal("group plan update failed", res.Code, res.Body.String())
	}
	var saved string
	if err := shop.QueryRow("SELECT name||':'||quota_gb||':'||validity_days||':'||price_mmk||':'||device_limit FROM group_plans WHERE id=?", plan).Scan(&saved); err != nil || saved != "Myanmar Premium Plus:30:60:8900:4" {
		t.Fatal("group plan update values mismatch", saved, err)
	}
	if _, err := shop.Exec("UPDATE orders SET group_plan_id=? WHERE id=11", plan); err != nil {
		t.Fatal(err)
	}
	deletePath := itemPath
	if res := call(owner, http.MethodDelete, deletePath, url.Values{"csrf": {csrfValue(owner)}, "confirm": {"true"}}, origin); res.Code != 409 {
		t.Fatal("plan referenced by a historical order was deleted", res.Code)
	}
	var audits int
	if err := shop.QueryRow("SELECT count(*) FROM group_plan_audit WHERE group_id=? AND group_plan_id=? AND actor_account_id=1 AND actor_role='owner'", group, plan).Scan(&audits); err != nil || audits != 2 {
		t.Fatal("plan changes not audited", audits, err)
	}
	if err := security.revoke(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	if res := call(owner, http.MethodGet, path, nil, origin); res.Code != 403 {
		t.Fatal("revoked Owner session accessed plans", res.Code)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET active=0 WHERE role='admin'"); err != nil {
		t.Fatal(err)
	}
	if res := call(adminToken, http.MethodGet, path, nil, origin); res.Code != 403 {
		t.Fatal("deactivated Admin session accessed plans", res.Code)
	}
}
