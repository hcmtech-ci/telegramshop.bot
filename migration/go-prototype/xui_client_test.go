package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
)

func TestPanelAuthentication(t *testing.T) {
	var logins atomic.Int32
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/prefix/login":
			n := logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "session", Value: fmt.Sprint(n), Secure: true, Path: "/prefix"})
			fmt.Fprint(w, `{"success":true}`)
		case "/prefix/panel/api/inbounds/list":
			if r.Header.Get("Authorization") != "Bearer mock-panel-token" {
				cookie, err := r.Cookie("session")
				if err != nil || cookie.Value != "2" {
					http.NotFound(w, r)
					return
				}
			}
			fmt.Fprint(w, `{"success":true,"obj":[{"id":13,"remark":"Fixture","port":443,"enable":true,"up":0}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	ctx := context.Background()
	legacy, err := xuiWithTransport(panelAccess{URL: panel.URL + "/prefix", Mode: "session", Username: "fixture", Password: "fixture"}, panel.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		rows, err := legacy.inbounds(ctx)
		if err != nil || len(rows) != 1 || rows[0].ID != 13 || rows[0].Up == nil || *rows[0].Up != 0 || rows[0].Down != nil {
			t.Fatal(rows, err)
		}
	}
	if logins.Load() != 2 {
		t.Fatal("session was not refreshed once", logins.Load())
	}
	bearer, err := xuiWithTransport(panelAccess{URL: panel.URL + "/prefix", Mode: "bearer", Token: "mock-panel-token"}, panel.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := bearer.inbounds(ctx); err != nil || len(rows) != 1 || logins.Load() != 2 {
		t.Fatal(rows, err)
	}
}

func TestPanelTransportPolicy(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "169.254.169.254", "::1", "fe80::1", "100.100.100.200", "::192.168.0.1", "::ffff:127.0.0.1", "10.5.2.3"} {
		if panelAddressAllowed(netip.MustParseAddr(raw), netip.Prefix{}) {
			t.Fatal("unsafe address allowed", raw)
		}
	}
	if !panelAddressAllowed(netip.MustParseAddr("10.5.2.3"), netip.MustParsePrefix("10.5.0.0/16")) || panelAddressAllowed(netip.MustParseAddr("10.6.2.3"), netip.MustParsePrefix("10.5.0.0/16")) {
		t.Fatal("private scope mismatch")
	}
	for _, raw := range []string{"http://example.test", "https://user:pass@example.test", "https://example.test/../unsafe", "https://example.test/?key=secret"} {
		if _, err := panelBase(raw); err == nil {
			t.Fatal("unsafe URL accepted")
		}
	}
	targetHits := atomic.Int32{}
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetHits.Add(1) }))
	defer target.Close()
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) }))
	defer panel.Close()
	c, err := xuiWithTransport(panelAccess{URL: panel.URL, Mode: "bearer", Token: "mock-panel-token"}, panel.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.inbounds(context.Background()); !errors.Is(err, errPanelProtocol) || targetHits.Load() != 0 {
		t.Fatal("redirect escaped original host", err)
	}
	strict, err := newXUIClient(panelAccess{URL: panel.URL, Mode: "bearer", Token: "mock-panel-token"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := strict.inbounds(context.Background()); !errors.Is(err, errPanelTransport) {
		t.Fatal("production transport accepted loopback", err)
	}
}

func TestInboundWriteUnknownIsNotRetried(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/panel/api/inbounds/setEnable/13" {
			http.NotFound(w, r)
			return
		}
		attempts.Add(1)
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer server.Close()
	c, err := xuiWithTransport(panelAccess{URL: server.URL, Mode: "bearer", Token: "fixture-token"}, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.setInboundEnabled(context.Background(), 13, false); !errors.Is(err, errPanelUnknown) || attempts.Load() != 1 {
		t.Fatal(err, attempts.Load())
	}
}

func TestPanelOnlineTotalDoesNotSumInbounds(t *testing.T) {
	one, two := 1, 1
	rows := []panelInbound{
		{TotalClients: &one, clients: []panelClient{{Name: "same-client"}}},
		{TotalClients: &two, clients: []panelClient{{Name: "same-client"}}},
	}
	if got := panelOnlineCount(rows, map[string]bool{"same-client": true}); got != nil {
		t.Fatal("ambiguous shared identity was counted", *got)
	}
	rows = rows[:1]
	if got := panelOnlineCount(rows, map[string]bool{"same-client": true}); got == nil || *got != 1 {
		t.Fatal("unique online identity unavailable", got)
	}
	if got := panelOnlineCount(rows, map[string]bool{}); got == nil || *got != 0 {
		t.Fatal("confirmed empty online set was not zero", got)
	}
	if got := panelOnlineCount(rows, nil); got != nil {
		t.Fatal("missing online response was treated as a count", *got)
	}
}
