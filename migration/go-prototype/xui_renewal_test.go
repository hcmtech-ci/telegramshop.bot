package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestV3RenewalReconcilesTimeoutInPlace(t *testing.T) {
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
	ctx, now := context.Background(), time.Now()
	if err := migratePanelAuth(ctx, shop); err != nil {
		t.Fatal(err)
	}
	const stable = "00000000-0000-4000-8000-000000000001"
	const fixtureKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	var mu sync.Mutex
	quota, expiry := int64(30<<30), now.UnixMilli()+dayMS
	writes, reset := 0, false
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			http.Error(w, "unauthorized", 401)
			return
		}
		switch r.URL.Path {
		case "/panel/api/inbounds/get/13":
			fmt.Fprint(w, `{"success":true,"obj":{"id":13,"protocol":"vless"}}`)
		case "/panel/api/clients/get/fixture-client":
			fmt.Fprintf(w, `{"success":true,"obj":{"client":{"id":18,"uuid":%q,"email":"fixture-client","subId":"fixture-sub","enable":true,"totalGB":%d,"expiryTime":%d,"up":100,"down":125},"inboundIds":[13]}}`, stable, quota, expiry)
		case "/panel/api/clients/traffic/fixture-client":
			fmt.Fprint(w, `{"success":true,"obj":{"email":"fixture-client","up":100,"down":125}}`)
		case "/panel/api/clients/update/fixture-client":
			writes++
			var body map[string]json.RawMessage
			if json.NewDecoder(r.Body).Decode(&body) != nil || r.URL.Query().Get("inboundIds") != "13" || string(body["id"]) != fmt.Sprintf("%q", stable) || string(body["subId"]) != `"fixture-sub"` || body["up"] != nil || body["down"] != nil {
				reset = true
				http.Error(w, "invalid update", 400)
				return
			}
			if json.Unmarshal(body["totalGB"], &quota) != nil || json.Unmarshal(body["expiryTime"], &expiry) != nil {
				http.Error(w, "invalid limits", 400)
				return
			}
			w.WriteHeader(http.StatusGatewayTimeout)
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	sealed, err := sealFernet(fixtureKey, []byte("fixture-token"), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`UPDATE panels SET base_url=? WHERE id=7`, panel.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO go_panel_auth(panel_id,mode,token_enc) VALUES(7,'bearer',?)`, sealed); err != nil {
		t.Fatal(err)
	}
	ps := panelStore{db: shop, key: fixtureKey, connect: func(a panelAccess) (*xuiClient, error) { return xuiWithTransport(a, panel.Client().Transport) }}
	adapter := xuiRenewal{ps, &panelReadCache{clients: map[int64]cachedPanelClient{}}}
	svc := financeStore{shop: shop, security: securityStore{admin, fixtureKey}}
	token, err := svc.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := shop.QueryRow(`SELECT id FROM key_renewals WHERE key_id=11`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := svc.processRenewal(ctx, token, id, "replace", "keep", false, adapter, now); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := shop.QueryRow(`SELECT status FROM key_renewals WHERE id=?`, id).Scan(&state); err != nil || state != "recovery" {
		t.Fatal(state, err)
	}
	if err := svc.processRenewal(ctx, token, id, "", "", true, adapter, now); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT status FROM key_renewals WHERE id=?`, id).Scan(&state); err != nil || state != "complete" {
		t.Fatal(state, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if writes != 1 || reset || quota != (12<<30)+225 {
		t.Fatal("unexpected writes or renewal limits", writes, reset, quota)
	}
}
