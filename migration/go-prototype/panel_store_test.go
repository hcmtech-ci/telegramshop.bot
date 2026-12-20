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
	"sync/atomic"
	"testing"
	"time"
)

func TestPanelManagement(t *testing.T) {
	source, dir := copyFixture(t)
	var f struct {
		Key string `json:"key"`
	}
	raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(raw, &f) != nil {
		t.Fatal("fixture metadata")
	}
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
	for i := 0; i < 2; i++ {
		if err := migratePanelAuth(ctx, shop); err != nil {
			t.Fatal(err)
		}
	}
	secret := "fixture-bearer-original"
	var accepted atomic.Value
	accepted.Store(secret)
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/panel/api/clients/onlines" {
			fmt.Fprint(w, `{"success":true,"obj":["one"]}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+accepted.Load().(string) {
			http.Error(w, "upstream details", 401)
			return
		}
		fmt.Fprint(w, `{"success":true,"obj":[{"id":13,"settings":{"clients":[{"email":"one","enable":true,"totalGB":100,"expiryTime":0}]},"clientStats":[{"email":"one","up":10,"down":20}]}]}`)
	}))
	defer panel.Close()
	legacy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "fixture", Path: "/", Secure: true})
			fmt.Fprint(w, `{"success":true}`)
			return
		}
		if r.URL.Path == "/panel/api/inbounds/list" {
			if _, err := r.Cookie("session"); err == nil {
				fmt.Fprint(w, `{"success":true,"obj":[]}`)
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer legacy.Close()
	connect := func(access panelAccess) (*xuiClient, error) {
		if access.URL == legacy.URL {
			return xuiWithTransport(access, legacy.Client().Transport)
		}
		return xuiWithTransport(access, panel.Client().Transport)
	}
	security := securityStore{admin, f.Key}
	now := time.Now()
	token, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://fixture.example.test"
	api := applicationRouter(security, appConfig{origin: origin, finance: shop, panelConnect: connect}, func() time.Time { return now })
	call := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		return w
	}
	fields := func(address, mode, name, credential string) url.Values {
		return url.Values{"csrf": {csrfValue(token)}, "management_url": {address}, "name": {name}, "vpn_host": {"vpn.example.test"}, "auth_method": {mode}, "credential": {credential}}
	}
	bearer := fields(panel.URL, "bearer", "Bearer fixture", secret)
	result := call("POST", "/api/panels", bearer)
	var created struct{ ID int64 }
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &created) != nil || created.ID <= 7 {
		t.Fatal(result.Code, result.Body.String())
	}
	p, err := readPanel(ctx, shop, created.ID)
	if err != nil || p.TokenEnc == "" || strings.Contains(p.TokenEnc, secret) || p.PasswordEnc != "" {
		t.Fatal("credential storage", err)
	}
	path := fmt.Sprintf("/api/panels/%d", created.ID)
	detail := call("GET", path, nil)
	if detail.Code != 200 || strings.Contains(detail.Body.String(), secret) || strings.Contains(detail.Body.String(), p.TokenEnc) {
		t.Fatal("credential exposed")
	}
	if result := call("GET", path+"/inbounds/13/clients", nil); result.Code != 200 || !strings.Contains(result.Body.String(), `"remaining_bytes":70`) || !strings.Contains(result.Body.String(), `"online":"online"`) {
		t.Fatal(result.Code, result.Body.String())
	}
	if result := call("GET", "/api/overview?panel_id="+fmt.Sprint(created.ID), nil); result.Code != 200 || !strings.Contains(result.Body.String(), `"status":"connected"`) || !strings.Contains(result.Body.String(), `"online_clients":1`) || strings.Contains(result.Body.String(), secret) {
		t.Fatal("panel overview was not safely mapped", result.Code, result.Body.String())
	}
	bearer.Set("revision", p.revision())
	bearer.Set("credential", "wrong-token")
	if res := call("POST", path+"/edit", bearer); res.Code != 403 {
		t.Fatal("invalid credential replaced working settings", res.Code)
	}
	if res := call("GET", path+"/inbounds", nil); res.Code != 200 {
		t.Fatal("old credentials lost", res.Code)
	}
	secret = "fixture-bearer-rotated"
	accepted.Store(secret)
	bearer.Set("credential", secret)
	if res := call("POST", path+"/edit", bearer); res.Code != 204 {
		t.Fatal("credential rotation failed", res.Code, res.Body.String())
	}
	if p, err := readPanel(ctx, shop, created.ID); err != nil || p.VPNHost != "vpn.example.test" {
		t.Fatal("customer host changed", err)
	}
	legacyForm := fields(legacy.URL, "session", "Legacy fixture", "fixture-password")
	legacyForm.Set("username", "fixture-user")
	if res := call("POST", "/api/panels", legacyForm); res.Code != 200 {
		t.Fatal("legacy panel creation failed", res.Code)
	}
	if res := call("POST", "/api/panels/7/remove", url.Values{"csrf": {csrfValue(token)}, "confirm": {"remove"}}); res.Code != 409 {
		t.Fatal("deleted linked panel", res.Code)
	}
	if res := call("POST", path+"/disable", url.Values{"csrf": {csrfValue(token)}}); res.Code != 204 {
		t.Fatal(res.Code)
	}
	if res := call("GET", path+"/inbounds", nil); res.Code != 404 {
		t.Fatal("disabled panel contacted", res.Code)
	}
	if res := call("POST", path+"/remove", url.Values{"csrf": {csrfValue(token)}, "confirm": {"remove"}}); res.Code != 204 {
		t.Fatal(res.Code)
	}
	var events int
	if err := shop.QueryRow("SELECT count(*) FROM panel_change_audit WHERE panel_id=?", created.ID).Scan(&events); err != nil || events != 4 {
		t.Fatal(events, err)
	}
}

func TestPanelMonitoringFreshness(t *testing.T) {
	now := time.Unix(5000, 0)
	var sampled int64 = 4975
	key := strings.Repeat("a", 43)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, "denied", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"sampled_at":%d,"cpu_percent":0,"memory":{"used":30,"total":20},"services":{"panel":"up"}}`, sampled)
	}))
	defer server.Close()
	result := fetchMonitor(context.Background(), server.Client(), server.URL+"/metrics", key, func() time.Time { return now })
	if result == nil || result.CPU == nil || *result.CPU != 0 || result.Memory != nil || result.Services.Xray != nil {
		t.Fatal("monitoring values were fabricated", result)
	}
	if result := fetchMonitor(context.Background(), server.Client(), server.URL+"/metrics", key, func() time.Time { return now.Add(time.Second) }); result != nil {
		t.Fatal("stale sample treated as available")
	}
}
