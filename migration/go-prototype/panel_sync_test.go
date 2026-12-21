package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

func TestPanelSyncCompleteSnapshotStoresSafeObservationsAndConflicts(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("migrate v21", err)
	}
	var panel int64
	if err := shop.QueryRowContext(ctx, `SELECT id FROM panels WHERE name='Capacity fixture'`).Scan(&panel); err != nil {
		t.Fatal("fixture panel", err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	used, quota, expiry := int64(90), int64(1000), at.Add(24*time.Hour).UnixMilli()
	enabled := true
	client := syncClientObservation{UUID: "synthetic-remote-uuid", InboundID: 13, Email: "remote@example.test", SubscriptionID: "synthetic-sub", UploadBytes: ptrInt64(40), DownloadBytes: ptrInt64(50), TotalUsedBytes: &used, QuotaBytes: &quota, ExpiryMS: &expiry, Enabled: &enabled, Online: "unavailable", Fingerprint: hashText("synthetic-identity")}
	inbounds, _ := json.Marshal([]syncInboundObservation{{ID: 13, Name: "Fixture", Protocol: "vless", Port: 443, Enabled: true, ClientCount: 1}})
	capabilities := []byte(`{"inbound_list":true,"client_identity":true,"client_traffic":true,"online_identity":false,"api_version":"unavailable"}`)
	if _, err := (&panelSyncService{shop: shop}).storeCompleteSnapshot(ctx, panel, at, capabilities, inbounds, []syncClientObservation{client}, 1); err != nil {
		t.Fatal("store initial complete snapshot", err)
	}
	var count int
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM go_panel_client_observations WHERE panel_id=?`, panel).Scan(&count); err != nil || count != 1 {
		t.Fatalf("remote observation missing: %d %v", count, err)
	}
	client.TotalUsedBytes = ptrInt64(10)
	if _, err := (&panelSyncService{shop: shop}).storeCompleteSnapshot(ctx, panel, at.Add(time.Minute), capabilities, inbounds, []syncClientObservation{client}, 1); err != nil {
		t.Fatal("store subsequent complete snapshot", err)
	}
	// A delayed synchronization result must not replace newer remote evidence
	// or resolve conflicts merely because its older view omitted them.
	client.TotalUsedBytes = ptrInt64(0)
	if _, err := (&panelSyncService{shop: shop}).storeCompleteSnapshot(ctx, panel, at.Add(30*time.Second), capabilities, inbounds, []syncClientObservation{client}, 1); !errors.Is(err, errConflict) {
		t.Fatalf("out-of-order observation should be rejected, got %v", err)
	}
	var savedUsed int64
	var savedObserved string
	if err := shop.QueryRowContext(ctx, `SELECT total_used_bytes,observed_at FROM go_panel_client_observations WHERE panel_id=? AND client_uuid=?`, panel, client.UUID).Scan(&savedUsed, &savedObserved); err != nil {
		t.Fatal(err)
	}
	if savedUsed != 10 || savedObserved != at.Add(time.Minute).Format(time.RFC3339Nano) {
		t.Fatalf("older observation replaced current evidence: used=%d observed_at=%s", savedUsed, savedObserved)
	}
	var unmanaged, reset int
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM go_sync_conflicts WHERE panel_id=? AND kind='unmanaged_client' AND state='open'`, panel).Scan(&unmanaged); err != nil || unmanaged != 1 {
		t.Fatalf("unmanaged client conflict was not deduplicated: %d %v", unmanaged, err)
	}
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM go_sync_conflicts WHERE panel_id=? AND kind='traffic_reset' AND state='open'`, panel).Scan(&reset); err != nil || reset != 1 {
		t.Fatalf("traffic counter decrease was not flagged: %d %v", reset, err)
	}
	var details string
	if err := shop.QueryRowContext(ctx, `SELECT group_concat(details_json,' ') FROM go_sync_conflicts WHERE panel_id=?`, panel).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(details, client.UUID) || strings.Contains(details, client.Email) || strings.Contains(details, client.SubscriptionID) {
		t.Fatal("conflict details leaked client identifiers")
	}
}

func TestPanelSyncDetectsManagedClientMovedToAnotherInbound(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("migrate v21", err)
	}
	var panelID int64
	var raw string
	if err := shop.QueryRow("SELECT panel_id,client_info FROM orders WHERE id=11").Scan(&panelID, &raw); err != nil {
		t.Fatal("load synthetic managed client", err)
	}
	var managed issuedClient
	if err := json.Unmarshal([]byte(raw), &managed); err != nil || managed.ID == "" {
		t.Fatal("decode synthetic client mapping", err)
	}
	var originalInbound int64
	if err := shop.QueryRow("SELECT inbound_id FROM orders WHERE id=11").Scan(&originalInbound); err != nil || originalInbound != 13 {
		t.Fatalf("synthetic managed client target missing: inbound=%d err=%v", originalInbound, err)
	}
	inbound := int64(14)
	enabled := true
	client := syncClientObservation{UUID: managed.ID, InboundID: inbound, Email: managed.Email, SubscriptionID: managed.SubID,
		UploadBytes: ptrInt64(10), DownloadBytes: ptrInt64(20), TotalUsedBytes: ptrInt64(30), QuotaBytes: ptrInt64(managed.QuotaBytes),
		ExpiryMS: ptrInt64(managed.ExpiryMS), Enabled: &enabled, Online: "unavailable", Fingerprint: hashText(managed.ID)}
	inbounds, _ := json.Marshal([]syncInboundObservation{{ID: inbound, Name: "Moved inbound", Protocol: "vless", Port: 444, Enabled: true, ClientCount: 1}})
	if _, err := (&panelSyncService{shop: shop}).storeCompleteSnapshot(ctx, panelID, time.Now().UTC(), []byte(`{"client_identity":true}`), inbounds, []syncClientObservation{client}, 1); err != nil {
		t.Fatal("store synthetic moved-client observation", err)
	}
	var count int
	if err := shop.QueryRow(`SELECT count(*) FROM go_sync_conflicts WHERE panel_id=? AND kind='identity_changed' AND state='open' AND details_json='{"field":"managed_inbound_mismatch"}'`, panelID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("managed client movement was not detected: count=%d err=%v", count, err)
	}
	var savedInbound int64
	if err := shop.QueryRow("SELECT inbound_id FROM orders WHERE id=11").Scan(&savedInbound); err != nil || savedInbound != 13 {
		t.Fatalf("sync altered the immutable provisioning target: inbound=%d err=%v", savedInbound, err)
	}
}

func TestPanelSyncDoesNotFlagProvisioningCompletedAfterSnapshot(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("migrate v21", err)
	}
	var panelID int64
	var raw string
	if err := shop.QueryRow("SELECT panel_id,client_info FROM orders WHERE id=11").Scan(&panelID, &raw); err != nil {
		t.Fatal(err)
	}
	var saved issuedClient
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || saved.ID == "" {
		t.Fatal("synthetic key unavailable", err)
	}
	observedAt := time.Now().UTC()
	updatedAfter := observedAt.Add(time.Second).Format(time.RFC3339Nano)
	if _, err := shop.Exec(`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at)
		VALUES('sync-concurrent-provisioning',11,?,?,13,'completed',?)`, saved.ID, panelID, updatedAfter); err != nil {
		t.Fatal("seed concurrent completed provisioning", err)
	}
	inbounds, _ := json.Marshal([]syncInboundObservation{{ID: 13, Name: "Original inbound", Protocol: "vless", Port: 443, Enabled: true, ClientCount: 0}})
	if _, err := (&panelSyncService{shop: shop}).storeCompleteSnapshot(ctx, panelID, observedAt, []byte(`{"client_identity":true}`), inbounds, nil, 1); err != nil {
		t.Fatal("store pre-provisioning remote snapshot", err)
	}
	var missing int
	if err := shop.QueryRow(`SELECT count(*) FROM go_sync_conflicts WHERE panel_id=? AND kind='managed_client_missing' AND state='open'`, panelID).Scan(&missing); err != nil || missing != 0 {
		t.Fatalf("sync compared a future provisioning completion to an older snapshot: conflicts=%d err=%v", missing, err)
	}
}

func TestPanelSyncEncryptedRestorePreservesSettingsAndInvalidatesEvidence(t *testing.T) {
	source, _ := copyFixture(t)
	metadata, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil {
		t.Fatal("synthetic backup metadata", err)
	}
	var fixture struct {
		Key       string `json:"key"`
		BackupKey string `json:"backup_key"`
	}
	if err := json.Unmarshal(metadata, &fixture); err != nil || fixture.Key == "" || fixture.BackupKey == "" {
		t.Fatal("synthetic restore keys missing", err)
	}
	ctx := context.Background()
	newPair := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		for _, name := range databaseNames {
			data, readErr := os.ReadFile(filepath.Join(source, name))
			if readErr != nil {
				t.Fatal(readErr)
			}
			if writeErr := os.WriteFile(filepath.Join(dir, name), data, 0600); writeErr != nil {
				t.Fatal(writeErr)
			}
		}
		return dir
	}
	openShop := func(t *testing.T, dir string) *sql.DB {
		t.Helper()
		db, openErr := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
		if openErr != nil {
			t.Fatal(openErr)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	makeArchive := func(t *testing.T, dir string) string {
		t.Helper()
		pair, pairErr := registeredPair(ctx, dir, true)
		if pairErr != nil {
			t.Fatal(pairErr)
		}
		path := filepath.Join(t.TempDir(), "panel-sync.enc")
		if writeErr := writePreRestore(ctx, dir, path, fixture.BackupKey, pairFingerprints(pair)); writeErr != nil {
			t.Fatal("write encrypted synthetic archive", writeErr)
		}
		blob, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return string(blob)
	}

	t.Run("current v21 evidence is retained as historical", func(t *testing.T) {
		archiveDir := newPair(t)
		archiveShop := openShop(t, archiveDir)
		if err := migratePanelSync(ctx, archiveShop); err != nil {
			t.Fatal("archive migration to v21", err)
		}
		var panelID int64
		if err := archiveShop.QueryRow("SELECT id FROM panels LIMIT 1").Scan(&panelID); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().UTC().Format(time.RFC3339Nano)
		future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
		if _, err := archiveShop.Exec(`UPDATE go_sync_global_settings SET automatic_enabled=1,interval_seconds=1200,max_concurrency=2 WHERE id=1`); err != nil {
			t.Fatal("seed global sync settings", err)
		}
		if _, err := archiveShop.Exec(`UPDATE go_panel_sync_settings SET automatic_enabled=1,interval_seconds=600,evidence_fresh_until=?,status='succeeded' WHERE panel_id=?`, future, panelID); err != nil {
			t.Fatal("seed panel sync settings", err)
		}
		if _, err := archiveShop.Exec(`INSERT INTO go_panel_sync_observations(panel_id,observed_at,complete,api_version,capabilities_json,inbounds_json,client_count,managed_client_count) VALUES(?,?,1,'3.x','{"client_identity":true}','[]',1,0)`, panelID, stamp); err != nil {
			t.Fatal("seed panel sync observation", err)
		}
		if _, err := archiveShop.Exec(`INSERT INTO go_panel_client_observations(panel_id,client_uuid,inbound_id,email,online_state,identity_fingerprint,observed_at) VALUES(?, 'synthetic-restore-uuid',13,'restore@example.test','offline',?,?)`, panelID, hashText("restore-client"), stamp); err != nil {
			t.Fatal("seed client observation", err)
		}
		if _, err := archiveShop.Exec(`INSERT INTO go_sync_conflicts(panel_id,identity_fingerprint,inbound_id,kind,severity,state,details_json,first_seen,last_seen) VALUES(?, ?,13,'unmanaged_client','info','open','{"count":1}',?,?)`, panelID, hashText("restore-conflict"), stamp, stamp); err != nil {
			t.Fatal("seed sync conflict", err)
		}
		if _, err := archiveShop.Exec(`INSERT INTO go_sync_history(panel_id,trigger,status,started_at,completed_at,inbound_count,client_count,conflict_count) VALUES(?,'manual','succeeded',?,?,1,1,1)`, panelID, stamp, stamp); err != nil {
			t.Fatal("seed sync history", err)
		}
		if _, err := archiveShop.Exec(`INSERT INTO go_sync_history(panel_id,trigger,status,started_at) VALUES(?,'scheduled','running',?)`, panelID, stamp); err != nil {
			t.Fatal("seed interrupted sync history", err)
		}
		archiveToken := makeArchive(t, archiveDir)
		live := newPair(t)
		liveShop := openShop(t, live)
		if err := migratePanelSync(ctx, liveShop); err != nil {
			t.Fatal("live migration to v21", err)
		}
		if err := liveShop.Close(); err != nil {
			t.Fatal(err)
		}
		if err := restorePair(ctx, live, fixture.BackupKey, archiveToken, nil, nil, nil); err != nil {
			t.Fatal("restore encrypted v21 archive", err)
		}
		check := openShop(t, live)
		var enabled, interval, panelEnabled, complete, historyCount, conflictCount, clientCount, cancelledCount, runningCount int
		var fresh sql.NullString
		if err := check.QueryRow(`SELECT g.automatic_enabled,g.interval_seconds,p.automatic_enabled,o.complete,p.evidence_fresh_until,
			(SELECT count(*) FROM go_sync_history),(SELECT count(*) FROM go_sync_conflicts),(SELECT count(*) FROM go_panel_client_observations),
			(SELECT count(*) FROM go_sync_history WHERE status='cancelled'),(SELECT count(*) FROM go_sync_history WHERE status='running')
			FROM go_sync_global_settings g JOIN go_panel_sync_settings p ON p.panel_id=? JOIN go_panel_sync_observations o ON o.panel_id=? WHERE g.id=1`, panelID, panelID).
			Scan(&enabled, &interval, &panelEnabled, &complete, &fresh, &historyCount, &conflictCount, &clientCount, &cancelledCount, &runningCount); err != nil {
			t.Fatal("read restored sync state", err)
		}
		if enabled != 1 || interval != 1200 || panelEnabled != 1 || complete != 0 || fresh.Valid || historyCount != 2 || conflictCount != 1 || clientCount != 1 || cancelledCount != 1 || runningCount != 0 {
			t.Fatalf("restore must preserve policy/history but invalidate observations and close interrupted jobs: enabled=%d interval=%d panel_enabled=%d complete=%d fresh=%v history=%d conflicts=%d clients=%d cancelled=%d running=%d", enabled, interval, panelEnabled, complete, fresh, historyCount, conflictCount, clientCount, cancelledCount, runningCount)
		}
		var balance int
		if err := check.QueryRow("SELECT balance FROM users WHERE id=41").Scan(&balance); err != nil || balance != 6000 {
			t.Fatalf("financial record changed during E+08 restore: balance=%d err=%v", balance, err)
		}
	})

	t.Run("historical v20 archive advances with sync disabled", func(t *testing.T) {
		archiveDir := newPair(t)
		archiveShop := openShop(t, archiveDir)
		if err := migrateAutomation(ctx, archiveShop); err != nil {
			t.Fatal("historical archive migration to v20", err)
		}
		token := makeArchive(t, archiveDir)
		live := newPair(t)
		liveShop := openShop(t, live)
		if err := migratePanelSync(ctx, liveShop); err != nil {
			t.Fatal("live migration to v21", err)
		}
		if err := liveShop.Close(); err != nil {
			t.Fatal(err)
		}
		if err := restorePair(ctx, live, fixture.BackupKey, token, nil, nil, nil); err != nil {
			t.Fatal("restore historical encrypted v20 archive", err)
		}
		check := openShop(t, live)
		var version, enabled, observations int
		if err := check.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 21 {
			t.Fatalf("historical archive did not advance to v21: version=%d err=%v", version, err)
		}
		if err := check.QueryRow("SELECT automatic_enabled FROM go_sync_global_settings WHERE id=1").Scan(&enabled); err != nil || enabled != 0 {
			t.Fatalf("historical archive must get conservative sync defaults: enabled=%d err=%v", enabled, err)
		}
		if err := check.QueryRow("SELECT count(*) FROM go_panel_sync_observations").Scan(&observations); err != nil || observations != 0 {
			t.Fatalf("historical archive unexpectedly synthesized remote evidence: count=%d err=%v", observations, err)
		}
	})
}

func TestPanelSyncRetryJitterIsBounded(t *testing.T) {
	base, minimum := time.Minute, 30*time.Second
	for i := 0; i < 1000; i++ {
		delay := jitterPanelSyncDelay(base, minimum)
		if delay < 48*time.Second || delay > 72*time.Second {
			t.Fatalf("retry jitter outside the configured bounded range: %s", delay)
		}
		capped := jitterPanelSyncDelay(48*time.Hour, minimum)
		if capped < minimum || capped > 24*time.Hour {
			t.Fatalf("retry jitter exceeded the hard backoff bound: %s", capped)
		}
	}
}

func TestPanelSyncInterruptedJobRecoveryIsIdempotent(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal(err)
	}
	var panel int64
	if err := shop.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`UPDATE go_sync_global_settings SET automatic_enabled=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`UPDATE go_panel_sync_settings SET automatic_enabled=1,status='running',failure_count=0,evidence_fresh_until='2099-01-01T00:00:00Z' WHERE panel_id=?`, panel); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := shop.Exec(`INSERT INTO go_sync_history(panel_id,trigger,status,started_at) VALUES(?,'scheduled','running',?)`, panel, start); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := recoverInterruptedPanelSync(ctx, shop, now); err != nil {
		t.Fatal("recover interrupted sync", err)
	}
	var status, code string
	var failures int
	var fresh sql.NullString
	if err := shop.QueryRow("SELECT status,last_error_code,failure_count,evidence_fresh_until FROM go_panel_sync_settings WHERE panel_id=?", panel).Scan(&status, &code, &failures, &fresh); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || code != "cancelled" || failures != 1 || fresh.Valid {
		t.Fatalf("interrupted sync evidence was not invalidated safely: status=%s code=%s failures=%d freshness=%v", status, code, failures, fresh)
	}
	var historyStatus, historyError string
	if err := shop.QueryRow("SELECT status,error_code FROM go_sync_history WHERE panel_id=? ORDER BY id DESC LIMIT 1", panel).Scan(&historyStatus, &historyError); err != nil || historyStatus != "cancelled" || historyError != "cancelled" {
		t.Fatalf("in-flight history was not closed: status=%s error=%s err=%v", historyStatus, historyError, err)
	}
	if err := recoverInterruptedPanelSync(ctx, shop, now.Add(time.Minute)); err != nil {
		t.Fatal("repeat recovery", err)
	}
	if err := shop.QueryRow("SELECT failure_count FROM go_panel_sync_settings WHERE panel_id=?", panel).Scan(&failures); err != nil || failures != 1 {
		t.Fatalf("repeated recovery changed retry state: failures=%d err=%v", failures, err)
	}
}

func TestPanelSyncMockedRemoteCompletePartialRetryAndDisabled(t *testing.T) {
	var mode atomic.Int32
	var requests atomic.Int32
	requestPaths := make(chan string, 64)
	var entered chan struct{}
	var release chan struct{}
	const remoteResponse = `{"success":true,"obj":[{"id":13,"remark":"Synthetic inbound","protocol":"vless","port":443,"enable":true,"settings":"{\"clients\":[{\"id\":\"sync-uuid-01\",\"email\":\"sync@example.test\",\"subId\":\"sync-sub\",\"enable\":true,\"totalGB\":1073741824,\"expiryTime\":2000000000000}]}","clientStats":[{"email":"sync@example.test","up":123,"down":456}]}]}`
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		requestPaths <- r.URL.Path
		if r.Header.Get("Authorization") != "Bearer synthetic-sync-token" {
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/panel/api/inbounds/list":
			switch mode.Load() {
			case 1:
				fmt.Fprint(w, `{"success":true,"obj":[{"id":13,"remark":"Incomplete","protocol":"vless","port":443,"enable":true,"settings":"{}"}]}`)
			case 2:
				w.WriteHeader(http.StatusTooManyRequests)
				fmt.Fprint(w, `{"success":false,"obj":null}`)
			case 3:
				entered <- struct{}{}
				<-release
				fmt.Fprint(w, remoteResponse)
			default:
				fmt.Fprint(w, remoteResponse)
			}
		case "/panel/api/clients/onlines":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			fmt.Fprint(w, `{"success":true,"obj":["sync@example.test"]}`)
		case "/panel/api/inbounds/get/13":
			fmt.Fprint(w, `{"success":true,"obj":{"id":13,"protocol":"vless","nodeId":0,"enable":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	source, dir := copyFixture(t)
	meta, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(meta, &fixture) != nil || fixture.Key == "" {
		t.Fatal("synthetic Fernet key missing")
	}
	shop, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()
	ctx := context.Background()
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("migrate sync fixture", err)
	}
	var panelID int64
	if err := shop.QueryRow("SELECT id FROM panels LIMIT 1").Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	token, err := sealFernet(fixture.Key, []byte("synthetic-sync-token"), time.Now().UTC())
	if err != nil {
		t.Fatal("encrypt synthetic panel token", err)
	}
	if _, err := shop.Exec("UPDATE panels SET base_url=?,enabled=1 WHERE id=?", server.URL, panelID); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT OR REPLACE INTO go_panel_auth(panel_id,mode,token_enc) VALUES(?,'bearer',?)`, panelID, token); err != nil {
		t.Fatal(err)
	}
	cache := &panelReadCache{clients: map[int64]cachedPanelClient{}}
	panels := panelStore{db: shop, key: fixture.Key, connect: func(access panelAccess) (*xuiClient, error) {
		return xuiWithTransport(access, server.Client().Transport)
	}}
	clock := time.Now
	capacity := &capacityService{shop: shop, panels: panels, cache: cache, now: clock}
	syncer := &panelSyncService{shop: shop, panels: panels, cache: cache, capacity: capacity, now: clock}
	adminDB, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer adminDB.Close()
	security := securityStore{db: adminDB, key: fixture.Key}
	now := clock().UTC()
	owner, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal("login synthetic Owner", err)
	}
	api := applicationRouter(security, appConfig{origin: "https://sync.fixture.test", finance: shop, panelConnect: panels.connect}, time.Now)
	manual := func(token, origin string, csrf bool) *httptest.ResponseRecorder {
		form := url.Values{}
		if csrf {
			form.Set("csrf", csrfValue(token))
		}
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("https://sync.fixture.test/api/panels/%d/sync", panelID), strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		response := httptest.NewRecorder()
		api.ServeHTTP(response, req)
		return response
	}
	if got := manual("", "https://sync.fixture.test", true).Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated manual sync returned %d", got)
	}
	if got := manual(owner, "https://sync.fixture.test", false).Code; got != http.StatusForbidden {
		t.Fatalf("manual sync without CSRF returned %d", got)
	}
	if got := manual(owner, "https://foreign.fixture.test", true).Code; got != http.StatusForbidden {
		t.Fatalf("cross-origin manual sync returned %d", got)
	}
	manualResponse := manual(owner, "https://sync.fixture.test", true)
	if manualResponse.Code != http.StatusOK {
		var code string
		_ = shop.QueryRow("SELECT error_code FROM go_sync_history WHERE panel_id=? ORDER BY id DESC LIMIT 1", panelID).Scan(&code)
		seenPaths := []string{}
		for {
			select {
			case p := <-requestPaths:
				seenPaths = append(seenPaths, p)
			default:
				t.Fatalf("authorized manual sync failed: status=%d body=%s sync_error=%s requests=%d paths=%v", manualResponse.Code, manualResponse.Body.String(), code, requests.Load(), seenPaths)
			}
		}
	}
	var manualResult struct {
		Capacity *capacityView `json:"capacity"`
	}
	if err := json.Unmarshal(manualResponse.Body.Bytes(), &manualResult); err != nil || manualResult.Capacity == nil || !manualResult.Capacity.Fresh || manualResult.Capacity.ActualClients != 1 || manualResult.Capacity.ReservedClients != 0 {
		t.Fatalf("manual sync capacity summary was not fresh and reservation-safe: %+v err=%v", manualResult, err)
	}
	statusReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("https://sync.fixture.test/api/panels/%d/sync-status", panelID), nil)
	statusReq.AddCookie(&http.Cookie{Name: sessionCookie, Value: owner})
	statusResp := httptest.NewRecorder()
	api.ServeHTTP(statusResp, statusReq)
	var syncStatus struct {
		Capacity struct {
			Availability string       `json:"availability"`
			Fresh        bool         `json:"fresh"`
			Summary      capacityView `json:"summary"`
		} `json:"capacity"`
	}
	if statusResp.Code != http.StatusOK || json.Unmarshal(statusResp.Body.Bytes(), &syncStatus) != nil || !syncStatus.Capacity.Fresh || syncStatus.Capacity.Availability != "available" || syncStatus.Capacity.Summary.ActualClients != 1 {
		t.Fatalf("fresh observed capacity status unavailable: status=%d response=%s parsed=%+v", statusResp.Code, statusResp.Body.String(), syncStatus)
	}
	if got := manual(owner, "https://sync.fixture.test", true).Code; got != http.StatusConflict {
		t.Fatalf("manual sync rate limit did not reject duplicate request: %d", got)
	}

	beforeCompleteRequests := requests.Load()
	result, err := syncer.syncPanel(ctx, panelID, "manual")
	if err != nil || result.Status != "succeeded" || result.ClientCount != 1 || requests.Load()-beforeCompleteRequests != 3 {
		t.Fatalf("complete shared inbound snapshot failed or made per-client requests: result=%+v requests=%d err=%v", result, requests.Load(), err)
	}
	var complete int
	if err := shop.QueryRow("SELECT complete FROM go_panel_sync_observations WHERE panel_id=?", panelID).Scan(&complete); err != nil || complete != 1 {
		t.Fatalf("complete snapshot missing: complete=%d err=%v", complete, err)
	}
	var used, quota, up, down int64
	var online string
	if err := shop.QueryRow(`SELECT total_used_bytes,quota_bytes,upload_bytes,download_bytes,online_state FROM go_panel_client_observations WHERE panel_id=? AND client_uuid='sync-uuid-01'`, panelID).Scan(&used, &quota, &up, &down, &online); err != nil {
		t.Fatal("read synchronized client fields", err)
	}
	if used != 579 || quota != 1<<30 || up != 123 || down != 456 || online != "online" {
		t.Fatalf("remote values were not stored accurately: used=%d quota=%d up=%d down=%d online=%s", used, quota, up, down, online)
	}
	var previousObserved string
	if err := shop.QueryRow("SELECT observed_at FROM go_panel_sync_observations WHERE panel_id=?", panelID).Scan(&previousObserved); err != nil {
		t.Fatal(err)
	}

	mode.Store(1)
	if _, err := syncer.syncPanel(ctx, panelID, "manual"); !errors.Is(err, errPanelProtocol) {
		t.Fatal("incomplete response was accepted as a fresh complete sync", err)
	}
	var currentObserved string
	if err := shop.QueryRow("SELECT observed_at FROM go_panel_sync_observations WHERE panel_id=? AND complete=1", panelID).Scan(&currentObserved); err != nil || currentObserved != previousObserved {
		t.Fatalf("partial response replaced prior complete evidence: %q / %q err=%v", previousObserved, currentObserved, err)
	}
	var fresh sql.NullString
	if err := shop.QueryRow("SELECT evidence_fresh_until FROM go_panel_sync_settings WHERE panel_id=?", panelID).Scan(&fresh); err != nil || fresh.Valid {
		t.Fatalf("partial response left evidence marked fresh: %v err=%v", fresh, err)
	}

	mode.Store(0)
	if _, err := shop.Exec("UPDATE go_sync_global_settings SET automatic_enabled=0 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	before := requests.Load()
	result, err = syncer.syncPanel(ctx, panelID, "scheduled")
	if err != nil || result.Status != "disabled" || requests.Load() != before {
		t.Fatalf("disabled scheduled sync made a remote request: result=%+v before=%d after=%d err=%v", result, before, requests.Load(), err)
	}

	mode.Store(2)
	if _, err := shop.Exec("UPDATE go_sync_global_settings SET automatic_enabled=1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec("UPDATE go_panel_sync_settings SET automatic_enabled=1 WHERE panel_id=?", panelID); err != nil {
		t.Fatal(err)
	}
	_, err = syncer.syncPanel(ctx, panelID, "scheduled")
	if !errors.Is(err, errPanelRateLimited) {
		t.Fatalf("panel API rate limit was not surfaced for retry: %v", err)
	}
	var failures int
	var retryAt string
	if err := shop.QueryRow("SELECT failure_count,next_sync_at FROM go_panel_sync_settings WHERE panel_id=?", panelID).Scan(&failures, &retryAt); err != nil {
		t.Fatal(err)
	}
	if failures < 1 || retryAt == "" {
		t.Fatalf("rate limit did not schedule durable retry: failures=%d next=%q", failures, retryAt)
	}

	mode.Store(3)
	entered, release = make(chan struct{}, 1), make(chan struct{})
	first := make(chan error, 1)
	go func() { _, callErr := syncer.syncPanel(ctx, panelID, "manual"); first <- callErr }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("mock panel did not enter the blocking request")
	}
	if _, err := syncer.syncPanel(ctx, panelID, "manual"); !errors.Is(err, errConflict) {
		t.Fatal("overlapping synchronization for the same panel was not rejected", err)
	}
	close(release)
	select {
	case err := <-first:
		if err != nil {
			t.Fatal("single-flight sync did not finish", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("single-flight sync did not finish after release")
	}
}

func TestPanelSyncValidationDoesNotReconcileCapacityReservations(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("migrate v21", err)
	}
	var panelID int64
	if err := shop.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panelID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	remote := remotePanelCapacity{
		PanelID: panelID, ReadAt: now, PanelIDs: map[string]bool{"uuid:confirmed-sync-client": true},
		ByInbound: map[int64]remoteInboundCapacity{13: {
			Count: 1, Eligible: true, IDs: map[string]bool{"confirmed-sync-client": true},
			Emails: map[string]bool{"confirmed-sync-email": true}, EmailIDs: map[string]string{"confirmed-sync-email": "confirmed-sync-client"},
		}},
	}
	capacity := &capacityService{shop: shop, now: func() time.Time { return now }}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, `INSERT INTO capacity_reservations(operation_id,panel_id,inbound_id,client_id,client_email,state,created_at,updated_at) VALUES('sync-must-not-reconcile',?,13,'confirmed-sync-client','confirmed-sync-email','confirmed',?,?)`, panelID, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal("insert synthetic confirmed reservation", err)
	}
	if _, err := capacity.capacityView(ctx, remote, false); err != nil {
		t.Fatal("read-only sync capacity validation", err)
	}
	var state string
	if err := shop.QueryRow("SELECT state FROM capacity_reservations WHERE operation_id='sync-must-not-reconcile'").Scan(&state); err != nil || state != "confirmed" {
		t.Fatalf("panel sync changed reservation state: state=%q err=%v", state, err)
	}
}

func ptrInt64(value int64) *int64 { return &value }

func TestPanelSyncSettingsAPIRequiresPanelPermissionOriginAndCSRF(t *testing.T) {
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
	ctx := context.Background()
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("migrate synthetic settings API DB", err)
	}
	metadata, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(metadata, &fixture) != nil || fixture.Key == "" {
		t.Fatal("fixture encryption key missing")
	}
	security := securityStore{db: admin, key: fixture.Key}
	now := time.Unix(100, 0)
	owner, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	var panel int64
	if err := shop.QueryRowContext(ctx, "SELECT id FROM panels ORDER BY id LIMIT 1").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	const origin = "https://sync.fixture.test"
	api := applicationRouter(security, appConfig{origin: origin, finance: shop}, func() time.Time { return now })
	call := func(token, method, path, from string, values url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if from != "" {
			req.Header.Set("Origin", from)
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		return res
	}
	if got := call("", http.MethodGet, "/api/sync/settings", origin, nil).Code; got != http.StatusUnauthorized {
		t.Fatal("unauthenticated sync settings read", got)
	}
	if got := call(owner, http.MethodGet, "/api/sync/settings", origin, nil).Code; got != http.StatusOK {
		t.Fatal("Owner settings read failed", got)
	}
	panelSettingsPath := fmt.Sprintf("/api/panels/%d/sync-settings", panel)
	if _, err := shop.ExecContext(ctx, "DELETE FROM go_panel_sync_settings WHERE panel_id=?", panel); err != nil {
		t.Fatal("remove optional per-panel row for read-only GET check", err)
	}
	settingsRead := call(owner, http.MethodGet, panelSettingsPath, origin, nil)
	if settingsRead.Code != http.StatusOK || !strings.Contains(settingsRead.Body.String(), `"automatic_enabled":false`) {
		t.Fatal("read-only default panel settings failed", settingsRead.Code, settingsRead.Body.String())
	}
	var settingsRows int
	if err := shop.QueryRowContext(ctx, "SELECT count(*) FROM go_panel_sync_settings WHERE panel_id=?", panel).Scan(&settingsRows); err != nil || settingsRows != 0 {
		t.Fatalf("GET created a per-panel settings row: rows=%d err=%v", settingsRows, err)
	}
	globalPath := "/api/sync/settings"
	base := url.Values{"automatic_enabled": {"1"}, "interval_seconds": {"900"}, "timeout_seconds": {"8"}, "retry_limit": {"3"}, "retry_cooldown_seconds": {"60"}, "max_concurrency": {"1"}}
	if got := call(owner, http.MethodPost, globalPath, origin, base).Code; got != http.StatusForbidden {
		t.Fatal("write without CSRF allowed", got)
	}
	if got := call(owner, http.MethodPost, globalPath, "https://foreign.fixture.test", url.Values{"csrf": {csrfValue(owner)}}).Code; got != http.StatusForbidden {
		t.Fatal("cross-origin sync setting accepted", got)
	}
	invalid := url.Values{}
	for k, v := range base {
		invalid.Set(k, v[0])
	}
	invalid.Set("interval_seconds", "59")
	invalid.Set("csrf", csrfValue(owner))
	if got := call(owner, http.MethodPost, globalPath, origin, invalid).Code; got != http.StatusBadRequest {
		t.Fatal("invalid sync interval accepted", got)
	}
	form := url.Values{}
	for k, v := range base {
		form.Set(k, v[0])
	}
	form.Set("csrf", csrfValue(owner))
	if got := call(owner, http.MethodPost, globalPath, origin, form).Code; got != http.StatusNoContent {
		t.Fatal("Owner global settings update failed", got)
	}
	var enabled, interval int
	if err := shop.QueryRowContext(ctx, "SELECT automatic_enabled,interval_seconds FROM go_sync_global_settings WHERE id=1").Scan(&enabled, &interval); err != nil || enabled != 1 || interval != 900 {
		t.Fatalf("global setting not stored: %d %d %v", enabled, interval, err)
	}
	localPath := panelSettingsPath
	local := url.Values{"automatic_enabled": {"1"}, "interval_seconds": {"180"}, "timeout_seconds": {"5"}, "retry_limit": {"2"}, "retry_cooldown_seconds": {"30"}, "csrf": {csrfValue(owner)}}
	if got := call(owner, http.MethodPost, localPath, origin, local).Code; got != http.StatusNoContent {
		t.Fatal("per-panel sync settings update failed", got)
	}
	status := call(owner, http.MethodGet, fmt.Sprintf("/api/panels/%d/sync-status", panel), origin, nil)
	if status.Code != http.StatusOK || strings.Contains(status.Body.String(), "password") || strings.Contains(status.Body.String(), "token_enc") {
		t.Fatal("sync status unavailable or leaked credentials", status.Code, status.Body.String())
	}
	if _, err := admin.ExecContext(ctx, `INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'panels' FROM admin_accounts WHERE role='admin'`); err != nil {
		t.Fatal(err)
	}
	// The fixture's fixed TOTP code is valid for the 30-second window ending at 60.
	adminToken, err := security.login(ctx, "fixture-admin", "fixture-only-admin", "287082", time.Unix(59, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got := call(adminToken, http.MethodGet, "/api/sync/settings", origin, nil).Code; got != http.StatusForbidden {
		t.Fatal("Admin without panels permission read sync settings", got)
	}
	if _, err := admin.ExecContext(ctx, `UPDATE admin_accounts SET active=0 WHERE role='admin'`); err != nil {
		t.Fatal(err)
	}
	if got := call(adminToken, http.MethodGet, "/api/sync/settings", origin, nil).Code; got != http.StatusForbidden {
		t.Fatal("deactivated Admin session retained sync access", got)
	}
	if _, err := admin.ExecContext(ctx, "DELETE FROM admin_sessions WHERE token_hash=?", hashText(owner)); err != nil {
		t.Fatal(err)
	}
	if got := call(owner, http.MethodGet, "/api/sync/settings", origin, nil).Code; got != http.StatusForbidden {
		t.Fatal("revoked Owner session retained sync access", got)
	}
}
