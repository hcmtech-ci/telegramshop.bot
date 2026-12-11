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
	"sync"
	"testing"
	"time"
)

func TestPanelClientAuthorizationEditAndDeleteDependencies(t *testing.T) {
	source, dir := copyFixture(t)
	var fixture struct {
		Key string `json:"key"`
	}
	raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("fixture metadata")
	}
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
	if err := migratePanelMonitoring(ctx, shop); err != nil {
		t.Fatal(err)
	}
	const email = "U-Kyaw-41-fixturehash"
	const uuid = "e8c06d4b-951c-46c5-b224-c4a86e45e21f"
	const subID = "fixture-subscription"
	var quota, expiry, devices int64 = 10 << 30, 2000000000000, 2
	enabled, exists := true, true
	up, down := int64(10), int64(20)
	var deletionQuery string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-client-token" {
			http.Error(w, "redacted", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/panel/api/inbounds/get/13":
			fmt.Fprint(w, `{"success":true,"obj":{"id":13,"protocol":"vless","nodeId":0,"enable":true}}`)
		case "/panel/api/clients/get/" + email:
			if !exists {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `{"success":true,"obj":{"client":{"uuid":%q,"email":%q,"subId":%q,"totalGB":%d,"expiryTime":%d,"limitIp":%d,"enable":%t,"flow":"xtls-rprx-vision"},"inboundIds":[13]}}`, uuid, email, subID, quota, expiry, devices, enabled)
		case "/panel/api/clients/traffic/" + email:
			fmt.Fprintf(w, `{"success":true,"obj":{"email":%q,"up":%d,"down":%d}}`, email, up, down)
		case "/panel/api/clients/update/" + email:
			var request struct {
				Client map[string]json.RawMessage `json:"client"`
			}
			if json.NewDecoder(r.Body).Decode(&request) != nil {
				http.Error(w, "bad payload", 400)
				return
			}
			_ = json.Unmarshal(request.Client["totalGB"], &quota)
			_ = json.Unmarshal(request.Client["expiryTime"], &expiry)
			_ = json.Unmarshal(request.Client["limitIp"], &devices)
			_ = json.Unmarshal(request.Client["enable"], &enabled)
			if request.Client["up"] != nil || request.Client["down"] != nil {
				http.Error(w, "traffic counters included in update", 400)
				return
			}
			fmt.Fprint(w, `{"success":true,"obj":true}`)
		case "/panel/api/clients/del/" + email:
			deletionQuery = r.URL.RawQuery
			exists = false
			fmt.Fprint(w, `{"success":true,"obj":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sealed, err := sealFernet(fixture.Key, []byte("fixture-client-token"), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO panels(id,name,base_url,username,password_enc,share_host,created,enabled) VALUES(9,'Client fixture',?,'','','vpn.fixture.test','fixture',1)`, server.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO go_panel_auth(panel_id,mode,token_enc) VALUES(9,'bearer',?)`, sealed); err != nil {
		t.Fatal(err)
	}
	connect := func(access panelAccess) (*xuiClient, error) {
		return xuiWithTransport(access, server.Client().Transport)
	}
	security := securityStore{admin, fixture.Key}
	token, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`UPDATE admin_session_security SET verified_at=? WHERE token_hash=?`, now.Unix(), hashText(token)); err != nil {
		t.Fatal(err)
	}
	const origin = "https://fixture.example.test"
	api := applicationRouter(security, appConfig{origin: origin, finance: shop, panelConnect: connect}, func() time.Time { return now })
	call := func(method, path string, values url.Values, withSession bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		if withSession {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		response := httptest.NewRecorder()
		api.ServeHTTP(response, req)
		return response
	}
	detailPath := "/api/panels/9/clients/" + email
	if res := call("GET", detailPath, nil, false); res.Code != 401 {
		t.Fatal("unauthorized client detail read", res.Code)
	}
	detail := call("GET", detailPath, nil, true)
	var client struct {
		Revision string `json:"revision"`
	}
	if detail.Code != 200 || json.Unmarshal(detail.Body.Bytes(), &client) != nil || client.Revision == "" {
		t.Fatal("authorized client detail unavailable", detail.Code, detail.Body.String())
	}
	if res := call("POST", detailPath+"/disable", url.Values{"csrf": {csrfValue(token)}}, false); res.Code != 401 {
		t.Fatal("unauthorized client mutation accepted", res.Code)
	}
	var group sync.WaitGroup
	type mutationResult struct {
		code int
		body string
	}
	results := make(chan mutationResult, 2)
	for _, quotaGB := range []string{"20", "21"} {
		group.Add(1)
		go func(value string) {
			defer group.Done()
			edit := url.Values{"csrf": {csrfValue(token)}, "revision": {client.Revision}, "inbound_id": {"13"}, "quota_gb": {value}, "expiry_ms": {"2100000000000"}, "device_limit": {"3"}}
			response := call("POST", detailPath+"/edit", edit, true)
			results <- mutationResult{response.Code, strings.TrimSpace(response.Body.String())}
		}(quotaGB)
	}
	group.Wait()
	close(results)
	var updatedCount, conflictCount int
	var replies []mutationResult
	for result := range results {
		replies = append(replies, result)
		if result.code == 204 {
			updatedCount++
		} else if result.code == 409 {
			conflictCount++
		}
	}
	if updatedCount != 1 || conflictCount != 1 {
		t.Fatal("concurrent edits were not serialized with revision conflict", updatedCount, conflictCount, replies)
	}
	updated := call("GET", detailPath, nil, true)
	if json.Unmarshal(updated.Body.Bytes(), &client) != nil {
		t.Fatal("edited client disappeared")
	}
	if res := call("POST", "/api/panels/8/clients/"+email+"/disable", url.Values{"csrf": {csrfValue(token)}, "revision": {client.Revision}, "inbound_id": {"13"}}, true); res.Code != 404 {
		t.Fatal("cross-panel client update accepted", res.Code)
	}
	keyInfo, _ := json.Marshal(issuedClient{ID: uuid, Email: email, SubID: subID})
	order, err := shop.Exec(`INSERT INTO orders(user_id,plan,months,devices,amount,status,created,panel_id,inbound_id,client_info) VALUES(41,'fixture',0,1,0,'reconciliation_required','fixture',9,13,?)`, string(keyInfo))
	if err != nil {
		t.Fatal(err)
	}
	deleteValues := url.Values{"csrf": {csrfValue(token)}, "revision": {client.Revision}, "inbound_id": {"13"}, "confirm": {"DELETE " + email}}
	if res := call("POST", detailPath+"/delete", deleteValues, true); res.Code != 409 {
		t.Fatal("client with unresolved financial dependency deleted", res.Code)
	}
	orderID, _ := order.LastInsertId()
	if _, err := shop.Exec(`UPDATE orders SET status='completed' WHERE id=?`, orderID); err != nil {
		t.Fatal(err)
	}
	if res := call("POST", detailPath+"/delete", deleteValues, true); res.Code != 204 {
		t.Fatal("confirmed client delete failed", res.Code, res.Body.String())
	}
	if deletionQuery != "keepTraffic=1" {
		t.Fatal("client delete did not preserve traffic", deletionQuery)
	}
	var historical int
	if err := shop.QueryRow(`SELECT count(*) FROM orders WHERE id=? AND status='completed'`, orderID).Scan(&historical); err != nil || historical != 1 {
		t.Fatal("client delete removed order history", historical, err)
	}
	var clientAuditCount int
	if err := shop.QueryRow(`SELECT count(*) FROM go_panel_client_audit WHERE panel_id=? AND client_email=?`, 9, email).Scan(&clientAuditCount); err != nil || clientAuditCount < 4 {
		t.Fatal("client operation audit history missing", clientAuditCount, err)
	}
}
