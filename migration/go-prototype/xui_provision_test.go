package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAssignedClientEmailNormalizesAndDisambiguates(t *testing.T) {
	one := assignedClientEmail(" U   Kyaw ", 41, hashText("operation-one"))
	two := assignedClientEmail("U Kyaw", 41, hashText("operation-two"))
	if !strings.HasPrefix(one, "U-Kyaw-41-") || one == two || strings.ContainsAny(one, " \t\r\n") || len(one) > 128 {
		t.Fatal("display-name email normalization or stable uniqueness failed", one, two)
	}
	if fallback := assignedClientEmail("  ", 42, hashText("operation-three")); !strings.HasPrefix(fallback, "TG-42-42-") {
		t.Fatal("missing-name fallback is incorrect", fallback)
	}
}

func TestXUIProvisionSettlesOnlyAfterVerifiedReadback(t *testing.T) {
	source, dir := copyFixture(t)
	var f struct {
		Key string `json:"key"`
	}
	data, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(data, &f) != nil {
		t.Fatal("fixture metadata")
	}
	shop, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()
	admin, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw")+"&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	ctx, now := context.Background(), time.Now().UTC()
	if err := migrateCapacity(ctx, shop); err != nil {
		t.Fatal(err)
	}
	tokenCipher, err := sealFernet(f.Key, []byte("fixture-bearer"), now)
	if err != nil {
		t.Fatal(err)
	}
	insert, err := shop.Exec(`INSERT INTO panels(name,base_url,username,password_enc,share_host,created) VALUES('Provision fixture','https://panel.fixture.test','', '', 'vpn.fixture.test',?)`, now.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	panelID, err := insert.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO go_panel_auth(panel_id,mode,token_enc) VALUES(?,'bearer',?)`, panelID, tokenCipher); err != nil {
		t.Fatal(err)
	}
	type remoteClient struct {
		ID      string `json:"id"`
		Email   string `json:"email"`
		SubID   string `json:"subId"`
		Quota   int64  `json:"totalGB"`
		Expiry  int64  `json:"expiryTime"`
		Devices int64  `json:"limitIp"`
		Enabled bool   `json:"enable"`
	}
	var stored atomic.Value
	var hideClient atomic.Bool
	var wrongSubscription atomic.Bool
	var subscriptionReads atomic.Int32
	var additions atomic.Int32
	var lastPath atomic.Value
	loseResponse := true
	stable := hashText("checkout:41:xui-verified-provision")
	var customerName string
	if err := shop.QueryRow(`SELECT name FROM users WHERE id=41`).Scan(&customerName); err != nil {
		t.Fatal(err)
	}
	email := assignedClientEmail(customerName, 41, stable)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/public-sub/") {
			client, ok := stored.Load().(remoteClient)
			if !ok || r.URL.Path != "/public-sub/"+client.SubID || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				http.NotFound(w, r)
				return
			}
			subscriptionReads.Add(1)
			uri := "vless://" + client.ID + "@vpn.fixture.test:443?type=tcp&security=tls#fixture"
			if wrongSubscription.Load() {
				uri = "vless://different@vpn.fixture.test:443"
			}
			fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte(uri)))
			return
		}
		lastPath.Store(r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer fixture-bearer" {
			http.Error(w, "redacted", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/panel/api/inbounds/get/13":
			fmt.Fprint(w, `{"success":true,"obj":{"id":13,"protocol":"vless","nodeId":0,"enable":true}}`)
		case "/panel/api/clients/list":
			client, ok := stored.Load().(remoteClient)
			if ok {
				fmt.Fprintf(w, `{"success":true,"obj":[{"email":%q}]}`, client.Email)
			} else {
				fmt.Fprint(w, `{"success":true,"obj":[]}`)
			}
		case "/panel/api/clients/add":
			var body struct {
				Client struct {
					ID      string `json:"id"`
					Email   string `json:"email"`
					SubID   string `json:"subId"`
					Quota   int64  `json:"totalGB"`
					Expiry  int64  `json:"expiryTime"`
					Devices int64  `json:"limitIp"`
					Enabled bool   `json:"enable"`
				} `json:"client"`
				Inbounds []int64 `json:"inboundIds"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Inbounds) != 1 || body.Inbounds[0] != 13 || body.Client.ID == "" || body.Client.Email == "" {
				http.Error(w, "invalid fixture write", http.StatusBadRequest)
				return
			}
			stored.Store(remoteClient{body.Client.ID, body.Client.Email, body.Client.SubID, body.Client.Quota, body.Client.Expiry, body.Client.Devices, body.Client.Enabled})
			additions.Add(1)
			if loseResponse {
				loseResponse = false
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			fmt.Fprint(w, `{"success":true,"obj":true}`)
		case "/panel/api/clients/get/" + email:
			if hideClient.Load() {
				fmt.Fprint(w, `{"success":false,"obj":null}`)
				return
			}
			client, ok := stored.Load().(remoteClient)
			if !ok {
				fmt.Fprint(w, `{"success":false,"obj":null}`)
				return
			}
			fmt.Fprintf(w, `{"success":true,"obj":{"client":{"uuid":%q,"email":%q,"subId":%q,"totalGB":%d,"expiryTime":%d,"limitIp":%d,"enable":%t},"inboundIds":[13]}}`, client.ID, client.Email, client.SubID, client.Quota, client.Expiry, client.Devices, client.Enabled)
		case "/panel/api/clients/links/" + email:
			if r.Host != "vpn.fixture.test" {
				http.Error(w, "wrong customer host", http.StatusBadRequest)
				return
			}
			client, ok := stored.Load().(remoteClient)
			if !ok {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `{"success":true,"obj":["vless://%s@vpn.fixture.test:443?type=tcp&security=tls#fixture"]}`, client.ID)
		case "/panel/api/clients/traffic/" + email:
			fmt.Fprintf(w, `{"success":true,"obj":{"email":%q,"up":0,"down":0}}`, email)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("HCM_XUI_SUBSCRIPTION_BASES", fmt.Sprintf(`{%q:%q}`, fmt.Sprint(panelID), server.URL+"/public-sub/"))
	if _, err := shop.Exec(`UPDATE panels SET base_url=? WHERE id=?`, server.URL, panelID); err != nil {
		t.Fatal(err)
	}
	connect := func(a panelAccess) (*xuiClient, error) { return xuiWithTransport(a, server.Client().Transport) }
	panels := panelStore{db: shop, key: f.Key, connect: connect}
	cache := &panelReadCache{clients: map[int64]cachedPanelClient{}}
	provider := xuiProvision{panels, cache}
	finance := financeStore{shop: shop, security: securityStore{admin, f.Key}}
	owner, err := finance.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`INSERT INTO admin_security_events(account_id,action,created_at) VALUES(1,?,?)`, financeReauthEvent(owner), now.Unix()); err != nil {
		t.Fatal(err)
	}
	orderID, err := finance.checkout(ctx, 41, 9, 3000, "xui-verified-provision", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := finance.processProvision(ctx, owner, orderID, panelID, 13, false, provider, now); err != nil {
		t.Fatal(err)
	}
	if additions.Load() != 1 {
		var state, email, sub string
		var customer, quota, expires, days, devices int64
		_ = shop.QueryRow(`SELECT p.state,p.client_email,p.subscription_id,p.target_expiry_ms,o.user_id,o.validity_days,o.device_limit FROM go_provisioning_operations p JOIN orders o ON o.id=p.order_id WHERE o.id=?`, orderID).Scan(&state, &email, &sub, &expires, &customer, &days, &devices)
		_ = shop.QueryRow(`SELECT quota_gb FROM orders WHERE id=?`, orderID).Scan(&quota)
		t.Fatal("creation did not reach the mock panel", additions.Load(), lastPath.Load(), state, email, sub, expires, customer, quota, days, devices)
	}
	var status, info string
	if err := shop.QueryRow(`SELECT status,client_info FROM orders WHERE id=?`, orderID).Scan(&status, &info); err != nil || status != "completed" {
		t.Fatal(status, err)
	}
	var issued issuedClient
	if err := json.Unmarshal([]byte(info), &issued); err != nil || issued.Email != email || issued.SubID == "" || issued.ID == "" || issued.URI != "vless://"+issued.ID+"@vpn.fixture.test:443?type=tcp&security=tls#fixture" {
		t.Fatal("verified customer key was not persisted", issued, err)
	}
	if issued.SubscriptionURL != server.URL+"/public-sub/"+issued.SubID || subscriptionReads.Load() < 1 {
		t.Fatal("subscription was not verified for issued client")
	}
	if got := resolveXUISubscription(ctx, panels, cache, panelID, 13, issued); got != issued.SubscriptionURL {
		t.Fatal("existing client subscription was not resolved")
	}
	legacy := issued
	legacy.SubID = ""
	if got := resolveXUISubscription(ctx, panels, cache, panelID, 13, legacy); got != issued.SubscriptionURL {
		t.Fatal("legacy client subscription ID was not verified")
	}
	wrongSubscription.Store(true)
	if got := resolveXUISubscription(ctx, panels, cache, panelID, 13, issued); got != "" {
		t.Fatal("foreign subscription accepted")
	}
	wrongSubscription.Store(false)
	// Renewal changes remote terms while retaining the same client identity.
	original := stored.Load().(remoteClient)
	renewed := original
	renewed.Quota += 1024
	renewed.Expiry += 86400000
	stored.Store(renewed)
	if got := resolveXUISubscription(ctx, panels, cache, panelID, 13, issued); got != issued.SubscriptionURL {
		t.Fatal("renewed client subscription unavailable")
	}
	stored.Store(original)
	var reservationsBefore, reservationsAfter, ledgerBefore, ledgerAfter int
	if err := shop.QueryRow("SELECT count(*) FROM capacity_reservations").Scan(&reservationsBefore); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM ledger").Scan(&ledgerBefore); err != nil {
		t.Fatal(err)
	}
	if got := resolveXUISubscription(ctx, panels, cache, panelID, 13, issued); got != issued.SubscriptionURL {
		t.Fatal("repeat subscription unavailable")
	}
	if err := shop.QueryRow("SELECT count(*) FROM capacity_reservations").Scan(&reservationsAfter); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM ledger").Scan(&ledgerAfter); err != nil {
		t.Fatal(err)
	}
	if reservationsBefore != reservationsAfter || ledgerBefore != ledgerAfter {
		t.Fatal("subscription lookup changed financial or capacity records")
	}
	if balance, err := walletBalance(ctx, shop, 41); err != nil || balance != 3000 {
		t.Fatal("wallet was not settled once", balance, err)
	}
	if err := finance.processProvision(ctx, owner, orderID, panelID, 13, false, provider, now); err != nil {
		t.Fatal("repeated completed order request was not idempotent", err)
	}
	if additions.Load() != 1 {
		t.Fatal("duplicate submit created another client", additions.Load())
	}
	// The panel retained the client but a subsequent email lookup reports 404.
	hideClient.Store(true)
	for range 2 {
		outcome, _ := provider.Reconcile(ctx, provisionOperation{PanelID: panelID, InboundID: 13, ClientID: issued.ID, Email: email, SubID: issued.SubID, QuotaBytes: issued.QuotaBytes, ExpiryMS: issued.ExpiryMS, DeviceLimit: issued.DeviceLimit})
		if outcome != remoteUnknown || additions.Load() != 1 {
			t.Fatal("ambiguous lookup caused settlement or duplicate creation", outcome, additions.Load())
		}
	}
}
