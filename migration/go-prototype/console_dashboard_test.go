package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDashboardCountsRequireCompleteIdentity(t *testing.T) {
	yes, no, n := true, false, 1
	client := panelClient{ID: "synthetic", Enabled: &yes, Expired: &no, UnlimitedValidity: &no}
	rows := []panelInbound{{TotalClients: &n, clients: []panelClient{client}}, {TotalClients: &n, clients: []panelClient{client}}}
	got := dashboardCounts(rows)
	if got == nil || got.Total != 1 || got.Active == nil || *got.Active != 1 || got.Expired == nil || *got.Expired != 0 {
		t.Fatal("incorrect unique counts", got)
	}
	rows[1].clients[0].Enabled = &no
	if dashboardCounts(rows) != nil {
		t.Fatal("conflicting identities accepted")
	}
	rows[1].TotalClients = nil
	if dashboardCounts(rows) != nil {
		t.Fatal("incomplete enumeration accepted")
	}
}

func TestDashboardSummaryPermissions(t *testing.T) {
	_, shop, admin := monitoringFixture(t)
	raw, err := os.ReadFile(filepath.Join(os.Getenv("SHOP_PHASE_B_DIR"), "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Key string }
	if json.Unmarshal(raw, &f) != nil {
		t.Fatal("fixture metadata")
	}
	security := securityStore{db: admin, key: f.Key}
	ctx := context.Background()
	now := time.Unix(59, 0)
	owner, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	limited, err := security.login(ctx, "fixture-admin", "fixture-only-admin", "287082", now)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mountDashboard(mux, security, shop, func() time.Time { return now })
	call := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/console/dashboard", nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call(""); w.Code != 401 {
		t.Fatal("unauthenticated", w.Code)
	}
	if w := call(owner); w.Code != 200 || !strings.Contains(w.Body.String(), `"finance"`) {
		t.Fatal("owner summary unavailable", w.Code)
	}
	if w := call(limited); w.Code != 200 || strings.Contains(w.Body.String(), `"finance"`) {
		t.Fatal("limited admin received finance", w.Code)
	}
}
