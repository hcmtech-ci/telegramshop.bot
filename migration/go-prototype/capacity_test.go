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
	"sync"
	"testing"
	"time"
)

func syntheticCapacityRead(panelID, inboundID int64, count int, readAt time.Time) func(context.Context, int64) (remotePanelCapacity, error) {
	return func(_ context.Context, requested int64) (remotePanelCapacity, error) {
		if requested != panelID {
			return remotePanelCapacity{}, errPanelTransport
		}
		ids := map[string]bool{}
		emails := map[string]bool{}
		emailIDs := map[string]string{}
		panelIDs := map[string]bool{}
		for i := 0; i < count; i++ {
			id, email := fmt.Sprintf("remote-%d", i), fmt.Sprintf("remote-%d@example.test", i)
			ids[id], emails[email], emailIDs[email], panelIDs["uuid:"+id] = true, true, id, true
		}
		return remotePanelCapacity{PanelID: panelID, ReadAt: readAt, ByInbound: map[int64]remoteInboundCapacity{
			inboundID: {Count: count, Eligible: true, IDs: ids, Emails: emails, EmailIDs: emailIDs},
		}, PanelIDs: panelIDs}, nil
	}
}

func TestCapacityMigrationV12IsAdditiveAndIdempotent(t *testing.T) {
	_, dir := copyFixture(t)
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrateCapacity(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	version, err := identifySchema(context.Background(), db, "shop.sqlite3")
	if err != nil || version.version != 12 || version.fingerprint != capacityShopSchema {
		t.Fatal("v12 fingerprint not registered", version, err)
	}
	var panelDefault, inboundDefault int
	if err := db.QueryRow(`SELECT max_panel_clients,max_inbound_clients FROM capacity_defaults WHERE id=1`).Scan(&panelDefault, &inboundDefault); err != nil || panelDefault != 85 || inboundDefault != 8 {
		t.Fatal("wrong fresh-install capacity defaults", panelDefault, inboundDefault, err)
	}
	if _, err := db.Exec(`UPDATE capacity_defaults SET max_panel_clients=91,max_inbound_clients=6 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := migrateCapacity(context.Background(), db); err != nil {
		t.Fatal("rerun failed", err)
	}
	if err := db.QueryRow(`SELECT max_panel_clients,max_inbound_clients FROM capacity_defaults WHERE id=1`).Scan(&panelDefault, &inboundDefault); err != nil || panelDefault != 91 || inboundDefault != 6 {
		t.Fatal("rerun overwrote administrator settings", panelDefault, inboundDefault, err)
	}
}

func TestCapacityParserCountsEnabledDisabledExpiredAndExternalClients(t *testing.T) {
	data := json.RawMessage(`[{
		"id":13,"remark":"fixture","protocol":"vless","port":443,"enable":true,
		"settings":{"clients":[
			{"id":"active-uuid","email":"active","enable":true,"totalGB":100,"expiryTime":4102444800000},
			{"id":"offline-uuid","email":"offline","enable":true,"totalGB":100,"expiryTime":4102444800000},
			{"id":"disabled-uuid","email":"disabled","enable":false,"totalGB":100,"expiryTime":4102444800000},
			{"id":"expired-uuid","email":"expired","enable":true,"totalGB":100,"expiryTime":1},
			{"id":"external-uuid","email":"direct-3x-ui","enable":true,"totalGB":0,"expiryTime":0}
		]},"clientStats":[]}]`)
	rows, err := normalizePanelInbounds(data, time.Now())
	if err != nil || len(rows) != 1 || rows[0].TotalClients == nil || *rows[0].TotalClients != 5 || len(rows[0].clients) != 5 {
		t.Fatal("capacity parser omitted configured clients", rows, err)
	}
}

func capacityFixture(t *testing.T) (*sql.DB, string) {
	t.Helper()
	_, dir := copyFixture(t)
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := migrateCapacity(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO panels(name,base_url,username,password_enc,share_host,created,enabled) VALUES('Capacity fixture','https://panel.fixture.test','','','vpn.fixture.test','fixture',1)`)
	if err != nil {
		t.Fatal(err)
	}
	return db, filepath.Join(dir, "admin.sqlite3")
}

func TestCapacityConcurrentReservationsIdempotencyAndRecovery(t *testing.T) {
	shop, _ := capacityFixture(t)
	ctx := context.Background()
	var mu sync.Mutex
	now := time.Now().UTC()
	actual := 0
	remoteRead := func(_ context.Context, panelID int64) (remotePanelCapacity, error) {
		mu.Lock()
		defer mu.Unlock()
		return syntheticCapacityRead(panelID, 13, actual, now)(context.Background(), panelID)
	}
	var panelID int64
	if err := shop.QueryRow(`SELECT id FROM panels WHERE name='Capacity fixture'`).Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	service := &capacityService{shop: shop, now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now }, read: remoteRead}
	var successes, full int
	var resultMu sync.Mutex
	var wait sync.WaitGroup
	for i := 0; i < 20; i++ {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			err := service.reserve(ctx, fmt.Sprintf("checkout:%d", i), panelID, 13, fmt.Sprintf("client-%d", i), fmt.Sprintf("email-%d", i), now)
			resultMu.Lock()
			defer resultMu.Unlock()
			if err == nil {
				successes++
			} else if errors.Is(err, errCapacityFull) {
				full++
			} else {
				t.Errorf("unexpected reservation result: %v", err)
			}
		}(i)
	}
	wait.Wait()
	if successes != 8 || full != 12 {
		t.Fatalf("inbound limit 8 not enforced atomically: success=%d full=%d", successes, full)
	}
	// A successfully created reservation remains idempotent after the limit fills.
	var operationID, clientID, clientEmail string
	if err := shop.QueryRow(`SELECT operation_id,client_id,client_email FROM capacity_reservations WHERE state='reserved' ORDER BY operation_id LIMIT 1`).Scan(&operationID, &clientID, &clientEmail); err != nil {
		t.Fatal(err)
	}
	if err := service.reserve(ctx, operationID, panelID, 13, clientID, clientEmail, now); err != nil {
		t.Fatal("duplicate reservation was not idempotent", err)
	}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		return setReservationState(ctx, c, operationID, "uncertain", now.Format(time.RFC3339Nano))
	}); err != nil {
		t.Fatal(err)
	}
	// Unknown outcomes remain held indefinitely until verified; elapsed time alone does not release them.
	mu.Lock()
	now = now.Add(365 * 24 * time.Hour)
	mu.Unlock()
	remoteRead = func(_ context.Context, id int64) (remotePanelCapacity, error) {
		mu.Lock()
		defer mu.Unlock()
		return syntheticCapacityRead(id, 13, 0, now)(context.Background(), id)
	}
	view, _, err := service.snapshot(ctx, panelID)
	if err != nil || view.ReservedClients != 8 || !view.Full {
		t.Fatal("uncertain reservations were not retained after simulated restart/elapsed time", view, err)
	}
}

func TestCapacityDefaultPanelLimit85AcrossEligibleInbounds(t *testing.T) {
	shop, _ := capacityFixture(t)
	ctx := context.Background()
	var panelID int64
	if err := shop.QueryRow(`SELECT id FROM panels WHERE name='Capacity fixture'`).Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	remote := remotePanelCapacity{PanelID: panelID, ReadAt: now, ByInbound: map[int64]remoteInboundCapacity{}, PanelIDs: map[string]bool{}}
	for id := int64(1); id <= 11; id++ {
		remote.ByInbound[id] = remoteInboundCapacity{Eligible: true, IDs: map[string]bool{}, Emails: map[string]bool{}, EmailIDs: map[string]string{}}
	}
	service := &capacityService{shop: shop, now: func() time.Time { return now }, read: func(context.Context, int64) (remotePanelCapacity, error) { return remote, nil }}
	for i := 0; i < 85; i++ {
		inbound := int64(i%11 + 1)
		if err := service.reserve(ctx, fmt.Sprintf("panel-limit-%d", i), panelID, inbound, fmt.Sprintf("panel-client-%d", i), fmt.Sprintf("panel-email-%d", i), now); err != nil {
			t.Fatalf("default panel limit rejected client %d too early: %v", i+1, err)
		}
	}
	if err := service.reserve(ctx, "panel-limit-86", panelID, 11, "panel-client-85", "panel-email-85", now); !errors.Is(err, errCapacityFull) {
		t.Fatal("default panel capacity 85 was not enforced across inbounds", err)
	}
}

func TestCapacityConfirmedRemoteClientIsNotDoubleCountedAndFailureReleases(t *testing.T) {
	shop, _ := capacityFixture(t)
	ctx := context.Background()
	var panelID int64
	if err := shop.QueryRow(`SELECT id FROM panels WHERE name='Capacity fixture'`).Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	remote := syntheticCapacityRead(panelID, 13, 0, now)
	service := &capacityService{shop: shop, now: func() time.Time { return now }, read: remote}
	if err := service.reserve(ctx, "new-key", panelID, 13, "stable-uuid", "stable-email", now); err != nil {
		t.Fatal(err)
	}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		return setReservationState(ctx, c, "new-key", "confirmed", now.Format(time.RFC3339Nano))
	}); err != nil {
		t.Fatal(err)
	}
	service.read = func(_ context.Context, id int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{PanelID: id, ReadAt: now, ByInbound: map[int64]remoteInboundCapacity{
			13: {Count: 1, Eligible: true, IDs: map[string]bool{"stable-uuid": true}, Emails: map[string]bool{"stable-email": true}, EmailIDs: map[string]string{"stable-email": "stable-uuid"}},
		}, PanelIDs: map[string]bool{"uuid:stable-uuid": true}}, nil
	}
	view, _, err := service.snapshot(ctx, panelID)
	if err != nil || view.ActualClients != 1 || view.ReservedClients != 0 {
		t.Fatal("confirmed remote client was double counted", view, err)
	}
	var state string
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id='new-key'`).Scan(&state); err != nil || state != "observed" {
		t.Fatal("remote confirmation was not durably observed", state, err)
	}
	if err := service.reserve(ctx, "failed-key", panelID, 13, "failed-uuid", "failed-email", now); err != nil {
		t.Fatal(err)
	}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		return setReservationState(ctx, c, "failed-key", "released", now.Format(time.RFC3339Nano))
	}); err != nil {
		t.Fatal(err)
	}
	service.read = remote
	view, _, err = service.snapshot(ctx, panelID)
	if err != nil || view.ActualClients != 0 || view.ReservedClients != 0 {
		t.Fatal("confirmed failure/release still consumed capacity", view, err)
	}
	if err := service.reserve(ctx, "failed-key", panelID, 13, "failed-uuid", "failed-email", now); err != nil {
		t.Fatal(err)
	}
	view, _, err = service.snapshot(ctx, panelID)
	if err != nil || view.ReservedClients != 1 {
		t.Fatal("retry did not reacquire released capacity", view, err)
	}
}

func TestCapacityRestartRecoveryKeepsWorkingProvisionReservationUncertain(t *testing.T) {
	shop, _ := capacityFixture(t)
	ctx := context.Background()
	var panelID, orderID int64
	if err := shop.QueryRow(`SELECT id FROM panels WHERE name='Capacity fixture'`).Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT id FROM orders ORDER BY id LIMIT 1`).Scan(&orderID); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := shop.Exec(`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id)
		VALUES('restart-capacity-op',?, 'restart-client', ?,13,'working',?,'restart-email','restart-sub')`, orderID, panelID, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO capacity_reservations(operation_id,panel_id,inbound_id,client_id,client_email,state,created_at,updated_at)
		VALUES('restart-capacity-op',?,13,'restart-client','restart-email','reserved',?,?)`, panelID, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := recoverInterruptedProvisioning(ctx, shop, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var operationState, reservationState string
	if err := shop.QueryRow(`SELECT state FROM go_provisioning_operations WHERE operation_id='restart-capacity-op'`).Scan(&operationState); err != nil || operationState != "unknown" {
		t.Fatal("interrupted operation did not become unknown", operationState, err)
	}
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id='restart-capacity-op'`).Scan(&reservationState); err != nil || reservationState != "uncertain" {
		t.Fatal("restart released or lost uncertain capacity reservation", reservationState, err)
	}
}

type capacityOrderProvision struct {
	shop            *sql.DB
	reservationSeen bool
}

func (p *capacityOrderProvision) Create(_ context.Context, op provisionOperation) (provisionResult, issuedClient) {
	var state string
	if p.shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id=?`, op.ID).Scan(&state) == nil && state == "reserved" {
		p.reservationSeen = true
	}
	return remoteSucceeded, issuedClient{ID: op.ClientID, Email: op.Email, SubID: op.SubID, URI: "vless://synthetic", QuotaBytes: op.QuotaBytes, ExpiryMS: op.ExpiryMS, DeviceLimit: op.DeviceLimit}
}
func (p *capacityOrderProvision) Reconcile(ctx context.Context, op provisionOperation) (provisionResult, issuedClient) {
	return p.Create(ctx, op)
}

func TestLegacyTargetlessOrderReservesBeforeRemoteProvisioning(t *testing.T) {
	shop, adminPath := capacityFixture(t)
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw")+"&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	ctx := context.Background()
	var panelID int64
	if err := shop.QueryRow(`SELECT id FROM panels WHERE name='Capacity fixture'`).Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`UPDATE admin_accounts SET telegram_id=901 WHERE id=1 AND active=1`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	capacity := &capacityService{shop: shop, now: func() time.Time { return now }, read: syntheticCapacityRead(panelID, 13, 0, now)}
	store := financeStore{shop: shop, security: securityStore{db: admin}, capacity: capacity}
	orderID, err := store.checkout(ctx, 41, 9, 3000, "legacy-targetless-capacity", now)
	if err != nil {
		t.Fatal(err)
	}
	var before int
	if err := shop.QueryRow(`SELECT count(*) FROM capacity_reservations WHERE operation_id=(SELECT operation_id FROM go_provisioning_operations WHERE order_id=?)`, orderID).Scan(&before); err != nil || before != 0 {
		t.Fatal("targetless legacy checkout unexpectedly reserved a panel", before, err)
	}
	provider := &capacityOrderProvision{shop: shop}
	if err := store.processProvision(ctx, "", orderID, panelID, 13, false, provider, now, 901); err != nil {
		t.Fatal(err)
	}
	if !provider.reservationSeen {
		t.Fatal("remote provisioning began before a durable capacity reservation")
	}
	var state string
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id=(SELECT operation_id FROM go_provisioning_operations WHERE order_id=?)`, orderID).Scan(&state); err != nil || state != "confirmed" {
		t.Fatal("legacy allocation did not confirm its reserved capacity", state, err)
	}
}

func TestCapacityStaleUnavailableAndLoweredLimitsFailClosed(t *testing.T) {
	shop, _ := capacityFixture(t)
	ctx := context.Background()
	var panelID int64
	if err := shop.QueryRow(`SELECT id FROM panels WHERE name='Capacity fixture'`).Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	service := &capacityService{shop: shop, now: func() time.Time { return now }, read: syntheticCapacityRead(panelID, 13, 2, now)}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `INSERT INTO panel_capacity_limits(panel_id,max_clients,updated_by,updated_at) VALUES(?,1,1,?)`, panelID, now.Format(time.RFC3339Nano))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	view, _, err := service.snapshot(ctx, panelID)
	if err != nil || !view.OverCapacity || !view.Full || view.ActualClients != 2 {
		t.Fatal("lowered limit changed or hid existing usage", view, err)
	}
	if err := service.reserve(ctx, "over-capacity", panelID, 13, "new-client", "new-email", now); !errors.Is(err, errCapacityFull) {
		t.Fatal("allocation proceeded above lowered capacity", err)
	}
	service.read = func(_ context.Context, id int64) (remotePanelCapacity, error) {
		return syntheticCapacityRead(id, 13, 0, now.Add(-capacityFreshness-time.Second))(context.Background(), id)
	}
	if err := service.reserve(ctx, "stale", panelID, 13, "stale-client", "stale-email", now); !errors.Is(err, errCapacityUnavailable) {
		t.Fatal("stale capacity was accepted", err)
	}
	service.read = func(context.Context, int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{}, errPanelTransport
	}
	if err := service.reserve(ctx, "offline", panelID, 13, "offline-client", "offline-email", now); !errors.Is(err, errCapacityUnavailable) {
		t.Fatal("unavailable capacity was accepted", err)
	}
}

func ptrInt(value int) *int { return &value }

func TestCapacityManagementAPIRequiresPermissionCSRFAndAudits(t *testing.T) {
	source, dir := copyFixture(t)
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
	if err := migrateCleanupReview(context.Background(), shop); err != nil {
		t.Fatal(err)
	}
	var panelID int64
	if err := shop.QueryRow(`SELECT id FROM panels ORDER BY id LIMIT 1`).Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	metadata, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(metadata, &fixture) != nil || fixture.Key == "" {
		t.Fatal("synthetic fixture key unavailable")
	}
	ctx := context.Background()
	security := securityStore{db: admin, key: fixture.Key}
	now := time.Unix(59, 0)
	ownerToken, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://capacity.fixture.test"
	capacity := &capacityService{shop: shop, now: func() time.Time { return now }, read: syntheticCapacityRead(panelID, 13, 2, now)}
	api := applicationRouter(security, appConfig{origin: origin, finance: shop, capacity: capacity, botToken: "synthetic-status-bot"}, func() time.Time { return now })
	call := func(token, method, path string, values url.Values, from string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if from != "" {
			req.Header.Set("Origin", from)
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		out := httptest.NewRecorder()
		api.ServeHTTP(out, req)
		return out
	}
	path := fmt.Sprintf("/api/panels/%d/capacity", panelID)
	if response := call("", http.MethodGet, path, nil, origin); response.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated capacity read allowed", response.Code)
	}
	if response := call(ownerToken, http.MethodPost, fmt.Sprintf("/api/panels/%d/capacity", panelID), url.Values{"max_clients": {"1"}}, origin); response.Code != http.StatusForbidden {
		t.Fatal("write without CSRF allowed", response.Code)
	}
	read := call(ownerToken, http.MethodGet, path, nil, origin)
	var view capacityView
	if read.Code != http.StatusOK || json.Unmarshal(read.Body.Bytes(), &view) != nil || view.MaxPanelClients != 85 || view.Inbounds[0].MaxClients != 8 || view.ActualClients != 2 {
		t.Fatal("capacity endpoint did not expose defaults and actual count", read.Code, read.Body.String())
	}
	post := func(route string, values url.Values) *httptest.ResponseRecorder {
		values.Set("csrf", csrfValue(ownerToken))
		return call(ownerToken, http.MethodPost, route, values, origin)
	}
	if response := post(fmt.Sprintf("/api/panels/%d/capacity", panelID), url.Values{"max_clients": {"1"}}); response.Code != http.StatusNoContent {
		t.Fatal("panel limit update failed", response.Code, response.Body.String())
	}
	read = call(ownerToken, http.MethodGet, path, nil, origin)
	if read.Code != http.StatusOK || json.Unmarshal(read.Body.Bytes(), &view) != nil || view.MaxPanelClients != 1 || !view.OverCapacity || !view.Full || view.ActualClients != 2 {
		t.Fatal("lower limit hid existing over-capacity clients", read.Code, view)
	}
	if response := post(fmt.Sprintf("/api/panels/%d/inbounds/13/capacity", panelID), url.Values{"max_clients": {"3"}}); response.Code != http.StatusNoContent {
		t.Fatal("custom inbound limit update failed", response.Code, response.Body.String())
	}
	read = call(ownerToken, http.MethodGet, path, nil, origin)
	if read.Code != http.StatusOK || json.Unmarshal(read.Body.Bytes(), &view) != nil || view.Inbounds[0].MaxClients != 3 {
		t.Fatal("custom inbound limit was not exposed", read.Code, view)
	}
	if response := post("/api/capacity/defaults", url.Values{"max_panel_clients": {"0"}, "max_inbound_clients": {"8"}}); response.Code != http.StatusNoContent {
		t.Fatal("default capacity update failed", response.Code, response.Body.String())
	}
	var audits int
	if err := shop.QueryRow(`SELECT count(*) FROM capacity_audit WHERE actor_account_id=1 AND actor_role='owner'`).Scan(&audits); err != nil || audits < 4 {
		t.Fatal("capacity setting changes were not audited", audits, err)
	}
	if _, err := admin.Exec(`INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'panels' FROM admin_accounts WHERE role='admin'`); err != nil {
		t.Fatal(err)
	}
	adminToken, err := security.login(ctx, "fixture-admin", "fixture-only-admin", "287082", now)
	if err != nil {
		t.Fatal(err)
	}
	if response := call(adminToken, http.MethodGet, path, nil, origin); response.Code != http.StatusForbidden {
		t.Fatal("Admin without panel permission read capacity", response.Code)
	}
	if response := call(adminToken, http.MethodPost, fmt.Sprintf("/api/panels/%d/capacity", panelID), url.Values{"csrf": {csrfValue(adminToken)}, "max_clients": {"50"}}, origin); response.Code != http.StatusForbidden {
		t.Fatal("Admin without panel permission changed capacity", response.Code)
	}
	var group int64
	if err := shop.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&group); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panelID, group); err != nil {
		t.Fatal(err)
	}
	priorityPath := fmt.Sprintf("/api/panels/%d/inbounds/13/allocation-priority", panelID)
	form := url.Values{"priority": {"7"}, "csrf": {csrfValue(ownerToken)}}
	for _, tc := range []struct {
		token, origin string
		code          int
	}{
		{"", origin, 401}, {adminToken, origin, 403}, {ownerToken, "https://foreign.fixture.test", 403},
	} {
		if res := call(tc.token, http.MethodPost, priorityPath, form, tc.origin); res.Code != tc.code {
			t.Fatal(res.Code, tc.code)
		}
	}
	if res := call(ownerToken, http.MethodPost, priorityPath, url.Values{"priority": {"7"}}, origin); res.Code != 403 {
		t.Fatal(res.Code)
	}
	if res := post(priorityPath, url.Values{"priority": {"-1"}}); res.Code != 400 {
		t.Fatal(res.Code)
	}
	if res := post(priorityPath, form); res.Code != 204 {
		t.Fatal(res.Code, res.Body.String())
	}
	if res := post(fmt.Sprintf("/api/panels/%d/allocation-priority", panelID), url.Values{"priority": {"2"}}); res.Code != 204 {
		t.Fatal(res.Code)
	}
	var n int
	if err := shop.QueryRow("SELECT count(*) FROM capacity_audit WHERE action='allocation_priority_changed' AND actor_account_id=1").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	for _, route := range []string{
		fmt.Sprintf("/api/server-groups/%d/allocation-capacity", group),
		fmt.Sprintf("/api/server-groups/%d/allocation/preview", group),
		"/api/allocation/decisions",
	} {
		if res := call(adminToken, http.MethodGet, route, nil, origin); res.Code != 403 {
			t.Fatal(route, res.Code)
		}
		res := call(ownerToken, http.MethodGet, route, nil, origin)
		if res.Code != 200 {
			t.Fatal(route, res.Code, res.Body.String())
		}
		for _, forbidden := range []string{"password", "operation_id", "subscription", "client_email"} {
			if strings.Contains(res.Body.String(), forbidden) {
				t.Fatal(route, forbidden)
			}
		}
	}
	statusRoute := fmt.Sprintf("/api/panels/%d/allocation-status", panelID)
	settingsRoute := fmt.Sprintf("/api/panels/%d/capacity-alert-settings", panelID)
	routes := []string{statusRoute, settingsRoute, "/api/allocation/alerts", "/api/key-retention/settings", "/api/key-retention/history"}
	check := func(token string, want int) {
		t.Helper()
		for _, route := range routes {
			res := call(token, http.MethodGet, route, nil, origin)
			if res.Code != want {
				t.Fatal(route, res.Code, want, res.Body.String())
			}
			for _, secret := range []string{"password", "subscription", "recipient_telegram_id", "token_enc", "client_email"} {
				if strings.Contains(res.Body.String(), secret) {
					t.Fatal(route, "leaked field", secret)
				}
			}
		}
	}
	check("", 401)
	check(adminToken, 403)
	check(ownerToken, 200)
	fields := url.Values{"auth_date": {fmt.Sprint(now.Unix())}, "user": {`{"id":41}`}}
	key := hmac.New(sha256.New, []byte("WebAppData"))
	key.Write([]byte("synthetic-status-bot"))
	signature := hmac.New(sha256.New, key.Sum(nil))
	signature.Write([]byte("auth_date=" + fields.Get("auth_date") + "\nuser=" + fields.Get("user")))
	fields.Set("hash", hex.EncodeToString(signature.Sum(nil)))
	for _, route := range append([]string{"/api/customer/server-groups"}, routes...) {
		req := httptest.NewRequest(http.MethodGet, origin+route, nil)
		req.Header.Set("X-Telegram-Init-Data", fields.Encode())
		out := httptest.NewRecorder()
		api.ServeHTTP(out, req)
		want := 401
		if route == "/api/customer/server-groups" {
			want = 200
		}
		if out.Code != want {
			t.Fatal(route, out.Code, want)
		}
	}
	for _, stmt := range []struct {
		sql  string
		want int
	}{
		{"DELETE FROM admin_denied_permissions WHERE permission='panels'", 200},
		{"INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'panels' FROM admin_accounts WHERE role='admin'", 403},
		{"DELETE FROM admin_denied_permissions WHERE permission='panels'", 200},
		{"UPDATE admin_accounts SET active=0 WHERE role='admin'", 403},
		{"UPDATE admin_accounts SET active=1 WHERE role='admin'", 200},
	} {
		if _, err := admin.Exec(stmt.sql); err != nil {
			t.Fatal(err)
		}
		check(adminToken, stmt.want)
	}
	policy := url.Values{"csrf": {csrfValue(ownerToken)}, "retention_days": {"12"}, "expiry_lead_days": {"[3,1,0]"}}
	policyRoute := "/api/key-retention/settings"
	if res := call(ownerToken, http.MethodPost, policyRoute, policy, "https://wrong.test"); res.Code != 403 {
		t.Fatal(res.Code)
	}
	policy.Del("csrf")
	if res := call(ownerToken, http.MethodPost, policyRoute, policy, origin); res.Code != 403 {
		t.Fatal(res.Code)
	}
	policy.Set("csrf", csrfValue(adminToken))
	if res := call(adminToken, http.MethodPost, policyRoute, policy, origin); res.Code != 403 {
		t.Fatal(res.Code)
	}
	policy.Set("csrf", csrfValue(ownerToken))
	if res := call(ownerToken, http.MethodPost, policyRoute, policy, origin); res.Code != 204 {
		t.Fatal(res.Code, res.Body.String())
	}
	policy.Set("retention_days", "2")
	if res := call(ownerToken, http.MethodPost, policyRoute, policy, origin); res.Code != 409 {
		t.Fatal(res.Code, res.Body.String())
	}
	policy.Set("retention_days", "10")
	if res := call(ownerToken, http.MethodPost, policyRoute, policy, origin); res.Code != 409 {
		t.Fatal(res.Code, res.Body.String())
	}
	if res := call(ownerToken, http.MethodGet, policyRoute, nil, origin); res.Code != 200 || !strings.Contains(res.Body.String(), `"retention_days":12`) || strings.Contains(res.Body.String(), "deletion") || strings.Contains(res.Body.String(), "cleanup_enabled") {
		t.Fatal(res.Code, res.Body.String())
	}
	var legacyEnabled, legacyNotify bool
	var legacyCleanupLeads string
	if err := shop.QueryRow("SELECT cleanup_enabled,notify_deleted,cleanup_lead_days FROM key_retention_policy WHERE id=1").Scan(&legacyEnabled, &legacyNotify, &legacyCleanupLeads); err != nil || !legacyEnabled || !legacyNotify || legacyCleanupLeads != "[3,1]" {
		t.Fatal("legacy retention fields should remain untouched", legacyEnabled, legacyNotify, legacyCleanupLeads, err)
	}
	for _, legacy := range []string{"/api/key-cleanup/settings", "/api/key-cleanup/history", "/api/key-cleanup/preview/order/11", "/api/key-cleanup/review/order/11", fmt.Sprintf("/api/panels/%d/cleanup-policy", panelID)} {
		if res := call(ownerToken, http.MethodGet, legacy, nil, origin); res.Code != 404 {
			t.Fatal("legacy deletion-control contract remains mounted", legacy, res.Code)
		}
	}
	if res := call(ownerToken, http.MethodGet, "/api/key-retention/preview/order/11", nil, origin); res.Code != 404 {
		t.Fatal(res.Code, res.Body.String())
	}
	if _, err := shop.Exec(`UPDATE orders SET status='completed',client_info='{"uuid":"fixture-review-id","email":"fixture-review","sub_id":"fixture-review-sub"}' WHERE id=11;
		INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id)
		VALUES('fixture-review',11,'fixture-review-id',7,13,'completed','fixture','fixture-review','fixture-review-sub')`); err != nil {
		t.Fatal(err)
	}
	reviewPath := "/api/key-retention/review/order/11"
	reviewForm := url.Values{"confirm": {"true"}, "expected_state": {"none"}, "expected_revision": {"0"}, "state": {"confirmed_deletion"}}
	if res := post(reviewPath, reviewForm); res.Code != 400 {
		t.Fatal(res.Code, res.Body.String())
	}
	reviewForm.Set("state", "pending_review")
	if res := post(reviewPath, reviewForm); res.Code != 204 {
		t.Fatal(res.Code, res.Body.String())
	}
	if res := post(reviewPath, reviewForm); res.Code != 409 {
		t.Fatal(res.Code, res.Body.String())
	}
	res := call(ownerToken, http.MethodGet, "/api/key-retention/preview/order/11", nil, origin)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"review_state":"pending_review"`) || strings.Contains(res.Body.String(), "fixture-review-id") || strings.Contains(res.Body.String(), "deletion_available") || strings.Contains(res.Body.String(), `"eligible":`) {
		t.Fatal(res.Code, res.Body.String())
	}
	if err := security.revoke(ctx, adminToken); err != nil {
		t.Fatal(err)
	}
	check(adminToken, 403)
}

func TestCapacityObsoleteSnapshotAfterObservation(t *testing.T) {
	shop, _ := capacityFixture(t)
	ctx := context.Background()
	var panel int64
	if err := shop.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old, _ := syntheticCapacityRead(panel, 13, 0, now.Add(-time.Second))(ctx, panel)
	newer, _ := syntheticCapacityRead(panel, 13, 0, now)(ctx, panel)
	newer.PanelIDs["uuid:existing"] = true
	newer.ByInbound[13] = remoteInboundCapacity{Count: 1, Eligible: true, IDs: map[string]bool{"existing": true}}
	if _, err := shop.Exec("UPDATE capacity_defaults SET max_panel_clients=1,max_inbound_clients=1"); err != nil {
		t.Fatal(err)
	}
	reserve := func(snapshot remotePanelCapacity, operation, client string) error {
		return financeTransaction(ctx, shop, func(c *sql.Conn) error {
			return reserveCapacityTx(ctx, c, snapshot, operation, 13, client, "", now)
		})
	}
	if err := reserve(old, "first", "existing"); err != nil {
		t.Fatal(err)
	}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		return setReservationState(ctx, c, "first", "confirmed", now.UTC().Format(time.RFC3339Nano))
	}); err != nil {
		t.Fatal(err)
	}
	s := capacityService{shop: shop, now: func() time.Time { return now }}
	if _, err := s.buildView(ctx, newer); err != nil {
		t.Fatal(err)
	}
	if err := reserve(old, "second", "new"); !errors.Is(err, errCapacityUnavailable) {
		t.Fatalf("obsolete snapshot must fail closed, got %v", err)
	}
	if _, err := s.buildView(ctx, old); !errors.Is(err, errCapacityUnavailable) {
		t.Fatalf("obsolete overview must fail closed, got %v", err)
	}
	if err := reserve(newer, "second", "new"); !errors.Is(err, errCapacityFull) {
		t.Fatalf("current snapshot must enforce the limit, got %v", err)
	}
	if err := reserve(old, "first", "existing"); err != nil {
		t.Fatalf("existing operation must remain idempotent: %v", err)
	}
}
