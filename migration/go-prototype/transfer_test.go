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

func TestTransferReviewMigrationV22IsAdditiveAndIdempotent(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("advance synthetic shop to v21", err)
	}
	var wallet, ledger, orderCount, renewalCount, reservationCount int64
	var clientInfo string
	if err := shop.QueryRow(`SELECT balance,(SELECT coalesce(sum(delta),0) FROM ledger WHERE user_id=41) FROM users WHERE id=41`).Scan(&wallet, &ledger); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*),max(client_info) FROM orders WHERE id=11`).Scan(&orderCount, &clientInfo); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM key_renewals`).Scan(&renewalCount); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM capacity_reservations`).Scan(&reservationCount); err != nil {
		t.Fatal(err)
	}
	if err := migrateTransferReviews(ctx, shop); err != nil {
		t.Fatal("migrate v21 to v22", err)
	}
	rows, err := catalog(ctx, shop, "main")
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := schemaFingerprint(rows)
	t.Logf("v22 synthetic shop schema fingerprint: %s", fingerprint)
	if err := migrateTransferReviews(ctx, shop); err != nil {
		t.Fatal("idempotent rerun", err)
	}
	version, err := identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil {
		t.Fatalf("v22 fingerprint must be registered (fingerprint=%s): %v", fingerprint, err)
	}
	if version.version != 22 || version.fingerprint != transferReviewShopSchema {
		t.Fatalf("unexpected current schema: %+v", version)
	}
	var afterWallet, afterLedger, afterOrderCount, afterRenewalCount, afterReservations int64
	var afterClientInfo string
	if err := shop.QueryRow(`SELECT balance,(SELECT coalesce(sum(delta),0) FROM ledger WHERE user_id=41) FROM users WHERE id=41`).Scan(&afterWallet, &afterLedger); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*),max(client_info) FROM orders WHERE id=11`).Scan(&afterOrderCount, &afterClientInfo); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM key_renewals`).Scan(&afterRenewalCount); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM capacity_reservations`).Scan(&afterReservations); err != nil {
		t.Fatal(err)
	}
	if wallet != afterWallet || ledger != afterLedger || orderCount != afterOrderCount || renewalCount != afterRenewalCount || reservationCount != afterReservations || clientInfo != afterClientInfo {
		t.Fatalf("migration changed business state: wallet %d/%d ledger %d/%d orders %d/%d renewals %d/%d reservations %d/%d", wallet, afterWallet, ledger, afterLedger, orderCount, afterOrderCount, renewalCount, afterRenewalCount, reservationCount, afterReservations)
	}
	var reviews, events int
	if err := shop.QueryRow(`SELECT (SELECT count(*) FROM go_transfer_reviews),(SELECT count(*) FROM go_transfer_review_events)`).Scan(&reviews, &events); err != nil || reviews != 0 || events != 0 {
		t.Fatalf("migration seeded transfer state: reviews=%d events=%d err=%v", reviews, events, err)
	}
	if err := integrity(ctx, shop, "main"); err != nil {
		t.Fatal("v22 integrity", err)
	}
}

func TestTransferIdentityEvidenceRequiresCompleteIdentityAndInbound(t *testing.T) {
	observed := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	total := 1
	client := panelClient{ID: "client-uuid", InboundID: 13, Name: "customer-email", SubscriptionID: "subscription-id"}
	correct := inspectTransferIdentity([]panelInbound{{ID: 13, TotalClients: &total, clients: []panelClient{client}}}, observed, 13, client.ID, client.Name, client.SubscriptionID)
	if !correct.Complete || correct.ExactMatches != 1 || correct.ExpectedInboundMatches != 1 || len(correct.MatchedInbounds) != 1 || correct.MatchedInbounds[0] != 13 {
		t.Fatalf("exact identity and expected inbound not recognized: %+v", correct)
	}

	wrongInbound := inspectTransferIdentity([]panelInbound{{ID: 14, TotalClients: &total, clients: []panelClient{client}}}, observed, 13, client.ID, client.Name, client.SubscriptionID)
	if !wrongInbound.Complete || wrongInbound.ExactMatches != 1 || wrongInbound.ExpectedInboundMatches != 0 {
		t.Fatalf("identity on a different inbound was accepted as expected location: %+v", wrongInbound)
	}

	incomplete := inspectTransferIdentity([]panelInbound{{ID: 13, clients: []panelClient{client}}}, observed, 13, client.ID, client.Name, client.SubscriptionID)
	if incomplete.Complete || incomplete.Status != "incomplete" {
		t.Fatalf("missing total-client evidence must remain incomplete: %+v", incomplete)
	}

	missingSubscription := client
	missingSubscription.SubscriptionID = ""
	incomplete = inspectTransferIdentity([]panelInbound{{ID: 13, TotalClients: &total, clients: []panelClient{missingSubscription}}}, observed, 13, client.ID, client.Name, client.SubscriptionID)
	if incomplete.Complete || incomplete.ExactMatches != 0 {
		t.Fatalf("missing subscription identity must not be considered complete: %+v", incomplete)
	}

	conflicting := client
	conflicting.Name = "replacement-email"
	evidence := inspectTransferIdentity([]panelInbound{{ID: 13, TotalClients: &total, clients: []panelClient{conflicting}}}, observed, 13, client.ID, client.Name, client.SubscriptionID)
	if evidence.ExactMatches != 0 || evidence.UUIDMatches != 1 || evidence.EmailMatches != 0 {
		t.Fatalf("partial UUID match was treated as an exact identity: %+v", evidence)
	}
}

func TestTransferReviewUUIDValidationIsStrict(t *testing.T) {
	for _, value := range []string{
		"00000000-0000-4000-8000-000000000001",
		"ffffffff-ffff-ffff-ffff-ffffffffffff",
	} {
		if !validOperationUUID(value) {
			t.Fatalf("valid UUID rejected: %q", value)
		}
	}
	for _, value := range []string{
		"00000000-0000-4000-8000-00000000000g",
		"zzzzzzzz-zzzz-zzzz-zzzz-zzzzzzzzzzzz",
		"00000000000040008000000000000001",
	} {
		if validOperationUUID(value) {
			t.Fatalf("invalid UUID accepted: %q", value)
		}
	}
}

func TestTransferCapabilityIsExecutionDisabled(t *testing.T) {
	if transferExecutionCapability {
		t.Fatal("official unmodified 3X-UI adapter must not enable transfer execution")
	}
}

func TestTransferReviewEncryptedRestoreAndHistoricalV21Migration(t *testing.T) {
	source, _ := copyFixture(t)
	var fixture struct {
		Key       string `json:"key"`
		BackupKey string `json:"backup_key"`
	}
	metadata, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(metadata, &fixture) != nil || fixture.Key == "" || fixture.BackupKey == "" {
		t.Fatal("synthetic restore keys unavailable", err)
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
	archive := func(t *testing.T, dir string) string {
		t.Helper()
		pair, pairErr := registeredPair(ctx, dir, true)
		if pairErr != nil {
			t.Fatal("verify synthetic archive schema", pairErr)
		}
		path := filepath.Join(t.TempDir(), "e09-synthetic.enc")
		if writeErr := writePreRestore(ctx, dir, path, fixture.BackupKey, pairFingerprints(pair)); writeErr != nil {
			t.Fatal("write synthetic encrypted archive", writeErr)
		}
		blob, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return string(blob)
	}
	seedReview := func(t *testing.T, db *sql.DB) {
		t.Helper()
		var panelID, groupID int64
		if err := db.QueryRow(`SELECT id FROM panels ORDER BY id LIMIT 1`).Scan(&panelID); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT id FROM server_groups WHERE stable_id='sg'`).Scan(&groupID); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().UTC().Format(time.RFC3339Nano)
		_, err := db.Exec(`INSERT INTO go_transfer_reviews(review_id,idempotency_key,key_kind,key_id,customer_id,source_panel_id,source_inbound_id,source_group_id,destination_panel_id,destination_inbound_id,destination_group_id,client_fingerprint,preview_revision,status,revision,created_by,created_username,created_role,updated_by,updated_username,updated_role,created_at,updated_at,last_note)
			VALUES('00000000-0000-4000-8000-000000000099','restore-e09-idempotency-fixture-01','order',11,41,?,13,?,?,13,?,?,?,'pending_review',1,1,'fixture-owner','owner',1,'fixture-owner','owner',?,?, 'restore-fixture')`, panelID, groupID, panelID, groupID, hashText("restore-e09-client"), hashText("restore-e09-preview"), stamp, stamp)
		if err != nil {
			t.Fatal("seed synthetic review", err)
		}
		if _, err := db.Exec(`INSERT INTO go_transfer_review_events(review_id,actor_account_id,actor_username,actor_role,action,prior_status,new_status,evidence_json,created_at)
			VALUES('00000000-0000-4000-8000-000000000099',1,'fixture-owner','owner','created','','pending_review','{"remote_execution_enabled":false}',?)`, stamp); err != nil {
			t.Fatal("seed synthetic review event", err)
		}
	}

	t.Run("current encrypted v22 archive preserves review history", func(t *testing.T) {
		archiveDir := newPair(t)
		archiveShop := openShop(t, archiveDir)
		if err := migrateTransferReviews(ctx, archiveShop); err != nil {
			t.Fatal("archive migration to v22", err)
		}
		seedReview(t, archiveShop)
		walletBefore, ledgerBefore := transferFinancialSnapshot(t, archiveShop)
		clientBefore, panelBefore, inboundBefore := transferOrderSnapshot(t, archiveShop)
		token := archive(t, archiveDir)

		live := newPair(t)
		liveShop := openShop(t, live)
		if err := migrateTransferReviews(ctx, liveShop); err != nil {
			t.Fatal("live migration to v22", err)
		}
		if err := liveShop.Close(); err != nil {
			t.Fatal(err)
		}
		if err := restorePair(ctx, live, fixture.BackupKey, token, nil, nil, nil); err != nil {
			t.Fatal("restore encrypted v22 archive", err)
		}
		check := openShop(t, live)
		version, err := identifySchema(ctx, check, "shop.sqlite3")
		if err != nil || version.version != 22 || version.fingerprint != transferReviewShopSchema {
			t.Fatalf("restored v22 schema mismatch: %+v err=%v", version, err)
		}
		review, events, err := readTransferReview(ctx, check, "00000000-0000-4000-8000-000000000099")
		if err != nil || review.Status != "pending_review" || len(events) != 1 || events[0].Action != "created" {
			t.Fatalf("encrypted restore lost transfer review/history: review=%+v events=%+v err=%v", review, events, err)
		}
		walletAfter, ledgerAfter := transferFinancialSnapshot(t, check)
		clientAfter, panelAfter, inboundAfter := transferOrderSnapshot(t, check)
		if walletBefore != walletAfter || ledgerBefore != ledgerAfter || clientBefore != clientAfter || panelBefore != panelAfter || inboundBefore != inboundAfter {
			t.Fatal("restore changed wallet, immutable ledger, or customer key mapping")
		}
	})

	t.Run("historical encrypted v21 archive advances without inventing reviews", func(t *testing.T) {
		archiveDir := newPair(t)
		archiveShop := openShop(t, archiveDir)
		if err := migratePanelSync(ctx, archiveShop); err != nil {
			t.Fatal("archive migration to v21", err)
		}
		token := archive(t, archiveDir)

		live := newPair(t)
		liveShop := openShop(t, live)
		if err := migrateTransferReviews(ctx, liveShop); err != nil {
			t.Fatal("live migration to v22", err)
		}
		if err := liveShop.Close(); err != nil {
			t.Fatal(err)
		}
		if err := restorePair(ctx, live, fixture.BackupKey, token, nil, nil, nil); err != nil {
			t.Fatal("restore historical encrypted v21 archive", err)
		}
		check := openShop(t, live)
		version, err := identifySchema(ctx, check, "shop.sqlite3")
		if err != nil || version.version != 22 || version.fingerprint != transferReviewShopSchema {
			t.Fatalf("historical archive did not advance through v22: %+v err=%v", version, err)
		}
		var reviews, events int
		if err := check.QueryRow(`SELECT (SELECT count(*) FROM go_transfer_reviews),(SELECT count(*) FROM go_transfer_review_events)`).Scan(&reviews, &events); err != nil || reviews != 0 || events != 0 {
			t.Fatalf("restore fabricated transfer history: reviews=%d events=%d err=%v", reviews, events, err)
		}
		var wallet int64
		if err := check.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&wallet); err != nil || wallet != 6000 {
			t.Fatalf("historical restore changed wallet: balance=%d err=%v", wallet, err)
		}
	})
}

func transferFinancialSnapshot(t *testing.T, db *sql.DB) (int64, int64) {
	t.Helper()
	var balance, ledger int64
	if err := db.QueryRow(`SELECT balance,(SELECT coalesce(sum(delta),0) FROM ledger WHERE user_id=41) FROM users WHERE id=41`).Scan(&balance, &ledger); err != nil {
		t.Fatal(err)
	}
	return balance, ledger
}

func transferOrderSnapshot(t *testing.T, db *sql.DB) (string, int64, int64) {
	t.Helper()
	var client string
	var panel, inbound int64
	if err := db.QueryRow(`SELECT coalesce(client_info,''),panel_id,inbound_id FROM orders WHERE id=11`).Scan(&client, &panel, &inbound); err != nil {
		t.Fatal(err)
	}
	return client, panel, inbound
}

func TestTransferPreviewAndReviewAreReadOnlyAndProtected(t *testing.T) {
	shop, adminPath := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateTransferReviews(ctx, shop); err != nil {
		t.Fatal("advance isolated schema to v22", err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var fixture struct {
		Key string `json:"key"`
	}
	metadata, err := os.ReadFile(filepath.Join(os.Getenv("SHOP_PHASE_B_DIR"), "phaseb.json"))
	if err != nil || json.Unmarshal(metadata, &fixture) != nil || fixture.Key == "" {
		t.Fatal("synthetic fixture key unavailable", err)
	}
	var sourcePanel, groupID int64
	if err := shop.QueryRow(`SELECT id FROM panels WHERE name='Capacity fixture'`).Scan(&sourcePanel); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT id FROM server_groups WHERE stable_id='sg'`).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	const syntheticUUID = "e8c06d4b-951c-46c5-b224-c4a86e45e21f"
	const syntheticEmail = "fixture-client"
	const syntheticSubID = "fixture-subscription"
	issued, err := json.Marshal(issuedClient{ID: syntheticUUID, Email: syntheticEmail, SubID: syntheticSubID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`UPDATE orders SET user_id=41,status='completed',deleted_at=NULL,client_info=?,panel_id=?,inbound_id=13 WHERE id=11`, string(issued), sourcePanel); err != nil {
		t.Fatal("seed synthetic managed order key", err)
	}
	if _, err := shop.Exec(`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id,target_expiry_ms)
		VALUES('e09-synthetic-provisioning',11,?,?,13,'completed','fixture',?,?,2000000000000)`, syntheticUUID, sourcePanel, syntheticEmail, syntheticSubID); err != nil {
		t.Fatal("seed synthetic completed provisioning evidence", err)
	}
	key, err := loadManagedCleanupKey(ctx, shop, "order", 11)
	if err != nil {
		t.Fatal("load synthetic managed key", err)
	}
	var groupPlan int64
	if err := shop.QueryRow(`SELECT id FROM group_plans WHERE group_id=? ORDER BY id LIMIT 1`, groupID).Scan(&groupPlan); err != nil {
		t.Fatal("synthetic group plan", err)
	}
	if _, err := shop.Exec(`INSERT INTO panel_group_assignments(panel_id,group_id,assigned_by,assigned_at) VALUES(?,?,1,'fixture') ON CONFLICT(panel_id) DO UPDATE SET group_id=excluded.group_id`, sourcePanel, groupID); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`UPDATE orders SET server_group_id=?,group_plan_id=? WHERE id=11`, groupID, groupPlan); err != nil {
		t.Fatal(err)
	}

	const panelToken = "synthetic-read-only-panel-token"
	var now = time.Now().UTC().Truncate(time.Second)
	quota, expiry, devices := int64(20<<30), now.Add(24*time.Hour).UnixMilli(), int64(3)
	var mutatingRequests atomic.Int64
	destinationProtocol := "vless"
	destinationClientCount := 0
	makePanel := func(isSource bool, protocol string) *httptest.Server {
		return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method != http.MethodGet && !(r.Method == http.MethodPost && r.URL.Path == "/panel/api/clients/onlines") {
				mutatingRequests.Add(1)
				http.Error(w, "unexpected remote mutation", http.StatusMethodNotAllowed)
				return
			}
			if !isSource {
				protocol = destinationProtocol
			}
			switch r.URL.Path {
			case "/panel/api/clients/onlines":
				fmt.Fprint(w, `{"success":true,"obj":[]}`)
			case "/panel/api/inbounds/get/13":
				fmt.Fprintf(w, `{"success":true,"obj":{"id":13,"protocol":%q,"nodeId":0,"enable":true}}`, protocol)
			case "/panel/api/inbounds/list":
				clients := "[]"
				if isSource {
					clients = fmt.Sprintf(`[{"id":%q,"email":%q,"subId":%q,"enable":true,"totalGB":%d,"expiryTime":%d,"limitIp":%d}]`, key.ClientID, key.Email, key.Subscription, quota, expiry, devices)
				} else if destinationClientCount > 0 {
					configured := make([]panelConfigClient, 0, destinationClientCount)
					for i := 0; i < destinationClientCount; i++ {
						configured = append(configured, panelConfigClient{ID: fmt.Sprintf("capacity-client-%d", i), Email: fmt.Sprintf("capacity-%d@example.test", i), SubID: fmt.Sprintf("capacity-sub-%d", i), Enable: transferBool(true), Quota: ptrInt64(1), Expiry: ptrInt64(0)})
					}
					encoded, _ := json.Marshal(configured)
					clients = string(encoded)
				}
				fmt.Fprintf(w, `{"success":true,"obj":[{"id":13,"remark":"Synthetic inbound","protocol":%q,"port":443,"enable":true,"settings":{"clients":%s},"clientStats":[]}]}`, protocol, clients)
			case "/panel/api/clients/get/" + key.Email:
				if !isSource {
					http.NotFound(w, r)
					return
				}
				fmt.Fprintf(w, `{"success":true,"obj":{"client":{"uuid":%q,"email":%q,"subId":%q,"totalGB":%d,"expiryTime":%d,"limitIp":%d,"enable":true},"inboundIds":[13]}}`, key.ClientID, key.Email, key.Subscription, quota, expiry, devices)
			case "/panel/api/clients/traffic/" + key.Email:
				fmt.Fprintf(w, `{"success":true,"obj":{"email":%q,"up":1234,"down":5678}}`, key.Email)
			default:
				http.NotFound(w, r)
			}
		}))
	}
	sourceServer, destServer := makePanel(true, "vless"), makePanel(false, "vless")
	defer sourceServer.Close()
	defer destServer.Close()
	var destinationPanel int64
	if err := shop.QueryRow(`SELECT coalesce(max(id),0)+1 FROM panels`).Scan(&destinationPanel); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO panels(id,name,base_url,username,password_enc,share_host,created,enabled) VALUES(?,'Synthetic destination',?,'','','vpn-dest.test','fixture',1)`, destinationPanel, destServer.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`UPDATE panels SET base_url=?,name='Synthetic source' WHERE id=?`, sourceServer.URL, sourcePanel); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO panel_group_assignments(panel_id,group_id,assigned_by,assigned_at) VALUES(?,?,1,'fixture')`, destinationPanel, groupID); err != nil {
		t.Fatal(err)
	}
	var outsideGroup, outsidePanel int64
	if err := shop.QueryRow(`SELECT id FROM server_groups WHERE stable_id='us'`).Scan(&outsideGroup); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT coalesce(max(id),0)+1 FROM panels`).Scan(&outsidePanel); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO panels(id,name,base_url,username,password_enc,share_host,created,enabled) VALUES(?,'Other-group panel','https://outside.invalid','','','vpn-outside.test','fixture',1)`, outsidePanel); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO panel_group_assignments(panel_id,group_id,assigned_by,assigned_at) VALUES(?,?,1,'fixture')`, outsidePanel, outsideGroup); err != nil {
		t.Fatal(err)
	}
	sealed, err := sealFernet(fixture.Key, []byte(panelToken), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, panelID := range []int64{sourcePanel, destinationPanel} {
		if _, err := shop.Exec(`INSERT INTO go_panel_auth(panel_id,mode,token_enc) VALUES(?,'bearer',?)`, panelID, sealed); err != nil {
			t.Fatal(err)
		}
	}
	connect := func(access panelAccess) (*xuiClient, error) {
		transport := sourceServer.Client().Transport
		if access.URL == destServer.URL {
			transport = destServer.Client().Transport
		}
		return xuiWithTransport(access, transport)
	}
	cache := &panelReadCache{clients: map[int64]cachedPanelClient{}}
	panels := panelStore{db: shop, key: fixture.Key, connect: connect}
	remoteReadAt := now
	var remoteReadErr error
	capacity := &capacityService{shop: shop, panels: panels, cache: cache, now: func() time.Time { return now }, read: func(_ context.Context, panelID int64) (remotePanelCapacity, error) {
		if remoteReadErr != nil {
			return remotePanelCapacity{}, remoteReadErr
		}
		ids, emails, emailIDs, panelIDs := map[string]bool{}, map[string]bool{}, map[string]string{}, map[string]bool{}
		for i := 0; i < destinationClientCount; i++ {
			id, email := fmt.Sprintf("capacity-client-%d", i), fmt.Sprintf("capacity-%d@example.test", i)
			ids[id], emails[email], emailIDs[email], panelIDs["uuid:"+id] = true, true, id, true
		}
		return remotePanelCapacity{PanelID: panelID, ReadAt: remoteReadAt, ByInbound: map[int64]remoteInboundCapacity{13: {Count: destinationClientCount, Eligible: true, IDs: ids, Emails: emails, EmailIDs: emailIDs}}, PanelIDs: panelIDs}, nil
	}}

	interlocked, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now }, "order", 11, destinationPanel, 13)
	if err != nil || code != 200 || !containsTransferReason(interlocked.BlockingReasons, "renewal_in_progress") || len(interlocked.Destinations) != 1 || interlocked.Destinations[0].Recommended {
		t.Fatalf("pending renewal did not block transfer recommendation: code=%d preview=%+v err=%v", code, interlocked, err)
	}
	if _, err := shop.Exec(`UPDATE key_renewals SET status='complete' WHERE key_kind='o' AND key_id=11 AND status IN ('pending','reserved','processing','recovery','reconciliation_required','unknown')`); err != nil {
		t.Fatal("settle synthetic renewal interlock", err)
	}
	before := transferBusinessSnapshot(t, shop)
	preview, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now }, "order", 11, destinationPanel, 13)
	if err != nil || code != 200 || len(preview.Destinations) != 1 || preview.ExecutionEnabled || preview.SourcePanelID != sourcePanel || preview.SourceInboundID != 13 || preview.UsedBytes != 6912 || preview.DeviceLimit != devices || !preview.CustomerActionRequired || preview.ConnectionURLPreservable {
		t.Fatalf("unexpected read-only preview: code=%d preview=%+v err=%v", code, preview, err)
	}
	if preview.RemainingBytes == nil || *preview.RemainingBytes != quota-preview.UsedBytes || !preview.Destinations[0].Recommended || preview.Destinations[0].Compatibility != "protocol_compatible_transport_unverified" {
		t.Fatalf("quota or compatibility inspection missing: %+v", preview)
	}
	secondPreview, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now.Add(time.Second) }, "order", 11, destinationPanel, 13)
	if err != nil || code != 200 || secondPreview.PreviewRevision != preview.PreviewRevision {
		t.Fatalf("stable unchanged preview revision required: %s / %s code=%d err=%v", preview.PreviewRevision, secondPreview.PreviewRevision, code, err)
	}
	if after := transferBusinessSnapshot(t, shop); before != after {
		t.Fatalf("preview changed shop state: before=%+v after=%+v", before, after)
	}
	allCandidates, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now }, "order", 11, 0, 0)
	if err != nil || code != 200 || len(allCandidates.Destinations) != 1 || allCandidates.Destinations[0].PanelID != destinationPanel || allCandidates.Destinations[0].GroupID != groupID {
		t.Fatalf("same-group recommendation leaked or omitted a panel: code=%d destinations=%+v err=%v", code, allCandidates.Destinations, err)
	}
	if _, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now }, "order", 11, outsidePanel, 13); err == nil || code != http.StatusConflict {
		t.Fatalf("preview allowed cross-group target: code=%d err=%v", code, err)
	}
	destCached := cache.clients[destinationPanel].client
	destinationClientCount = 8
	destCached.readMu.Lock()
	destCached.readAt = time.Time{}
	destCached.readRows = nil
	destCached.readMu.Unlock()
	full, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now }, "order", 11, destinationPanel, 13)
	if err != nil || code != 200 || len(full.Destinations) != 1 || full.Destinations[0].Availability != "full" || full.Destinations[0].Recommended || full.Destinations[0].Capacity.Inbound == nil || !full.Destinations[0].Capacity.Inbound.Full {
		t.Fatalf("full destination capacity was not shown as blocked: code=%d destinations=%+v err=%v", code, full.Destinations, err)
	}
	destinationClientCount = 0
	destCached.readMu.Lock()
	destCached.readAt = time.Time{}
	destCached.readRows = nil
	destCached.readMu.Unlock()
	destCached.readMu.Lock()
	destCached.readAt = time.Time{}
	destCached.readRows = nil
	destCached.readMu.Unlock()
	destinationProtocol = "vmess"
	incompatible, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now }, "order", 11, destinationPanel, 13)
	if err != nil || code != 200 || len(incompatible.Destinations) != 1 || incompatible.Destinations[0].Compatibility != "incompatible" || incompatible.Destinations[0].Availability != "incompatible" || incompatible.Destinations[0].Recommended || !containsTransferReason(incompatible.Destinations[0].BlockingReasons, "protocol_mismatch") {
		t.Fatalf("protocol-incompatible destination was recommended: code=%d destinations=%+v err=%v", code, incompatible.Destinations, err)
	}
	destCached.readMu.Lock()
	destCached.readAt = time.Time{}
	destCached.readRows = nil
	destCached.readMu.Unlock()
	destinationProtocol = "vless"
	remoteReadAt = now.Add(-capacityFreshness - time.Second)
	stale, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now }, "order", 11, destinationPanel, 13)
	if err != nil || code != 200 || len(stale.Destinations) != 1 || stale.Destinations[0].Availability != "temporarily_unavailable" || stale.Destinations[0].Recommended || !containsTransferReason(stale.Destinations[0].BlockingReasons, "panel_snapshot_stale") {
		t.Fatalf("stale capacity was not rejected: code=%d destinations=%+v err=%v", code, stale.Destinations, err)
	}
	remoteReadAt = now
	remoteReadErr = errPanelTransport
	unavailable, code, err := buildTransferPreview(ctx, shop, panels, cache, capacity, func() time.Time { return now }, "order", 11, destinationPanel, 13)
	if err != nil || code != 200 || len(unavailable.Destinations) != 1 || unavailable.Destinations[0].Availability != "temporarily_unavailable" || unavailable.Destinations[0].Recommended {
		t.Fatalf("unavailable capacity was not rejected: code=%d destinations=%+v err=%v", code, unavailable.Destinations, err)
	}
	remoteReadErr = nil
	if mutatingRequests.Load() != 0 {
		t.Fatalf("preview issued remote mutation requests: %d", mutatingRequests.Load())
	}

	security := securityStore{db: admin, key: fixture.Key}
	token, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	var ownerAccount int64
	if err := admin.QueryRow(`SELECT id FROM admin_accounts WHERE username='fixture-owner'`).Scan(&ownerAccount); err != nil {
		t.Fatal(err)
	}
	factorSecret, err := sealFernet(fixture.Key, []byte("JBSWY3DPEHPK3PXP"), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`INSERT INTO account_factors(account_id,secret_enc,last_counter) VALUES(?,?,0)`, ownerAccount, factorSecret); err != nil {
		t.Fatal("enable synthetic TOTP for recent-verification checks", err)
	}
	if _, err := admin.Exec(`UPDATE admin_session_security SET verified_at=? WHERE token_hash=?`, now.Unix(), hashText(token)); err != nil {
		t.Fatal(err)
	}
	const origin = "https://fixture.example.test"
	apiNow := now
	apiDynamicClock := false
	apiClock := func() time.Time {
		if apiDynamicClock {
			return time.Now().UTC()
		}
		return apiNow
	}
	api := applicationRouter(security, appConfig{origin: origin, finance: shop, panelConnect: connect, panelStore: panels, panelCache: cache, capacity: capacity}, apiClock)
	request := func(method, path string, form url.Values, session bool, requestOrigin string) *httptest.ResponseRecorder {
		body := ""
		if form != nil {
			body = form.Encode()
		}
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if requestOrigin != "" {
			req.Header.Set("Origin", requestOrigin)
		}
		if session {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		return w
	}
	if got := request(http.MethodGet, "/api/transfers/capabilities", nil, false, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated capability request status=%d", got.Code)
	}
	capability := request(http.MethodGet, "/api/transfers/capabilities", nil, true, "")
	var capabilityBody transferCapabilityResponse
	if capability.Code != http.StatusOK || json.Unmarshal(capability.Body.Bytes(), &capabilityBody) != nil || capabilityBody.ExecutionEnabled || capabilityBody.ConditionalMutation || capabilityBody.AtomicCrossPanelTransfer {
		t.Fatalf("unsafe capability report: status=%d body=%s", capability.Code, capability.Body.String())
	}
	if _, err := admin.Exec(`INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'panels' FROM admin_accounts WHERE username='fixture-admin' ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal("remove panel permission from synthetic Admin", err)
	}
	adminToken, err := security.login(ctx, "fixture-admin", "fixture-only-admin", "287082", time.Unix(59, 0))
	if err != nil {
		t.Fatal("synthetic Admin login", err)
	}
	previousNow := apiNow
	apiNow = time.Unix(59, 0)
	adminReq := httptest.NewRequest(http.MethodGet, origin+"/api/transfers/capabilities", nil)
	adminReq.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminToken})
	adminRes := httptest.NewRecorder()
	api.ServeHTTP(adminRes, adminReq)
	if adminRes.Code != http.StatusForbidden {
		t.Fatalf("Admin without panel permission accessed transfer capability: status=%d body=%s", adminRes.Code, adminRes.Body.String())
	}
	var adminAccountID int64
	if err := admin.QueryRow(`SELECT id FROM admin_accounts WHERE username='fixture-admin'`).Scan(&adminAccountID); err != nil {
		t.Fatal("find synthetic Admin account", err)
	}
	if _, err := admin.Exec(`DELETE FROM admin_denied_permissions WHERE account_id=? AND permission='panels'`, adminAccountID); err != nil {
		t.Fatal("grant synthetic panels permission", err)
	}
	apiNow = time.Unix(59, 0)
	adminAuthorized := httptest.NewRecorder()
	api.ServeHTTP(adminAuthorized, adminReq)
	if adminAuthorized.Code != http.StatusOK {
		t.Fatalf("authorized Admin could not access transfer capability: status=%d body=%s", adminAuthorized.Code, adminAuthorized.Body.String())
	}
	apiNow = time.Now().UTC()
	if apiNow.Before(previousNow) {
		apiNow = previousNow
	}
	apiDynamicClock = true
	apiPreviewResponse := request(http.MethodGet, fmt.Sprintf("/api/transfers/preview?key_kind=order&key_id=11&destination_panel_id=%d&destination_inbound_id=13", destinationPanel), nil, true, "")
	var apiPreview transferPreview
	if apiPreviewResponse.Code != http.StatusOK || json.Unmarshal(apiPreviewResponse.Body.Bytes(), &apiPreview) != nil || apiPreview.ExecutionEnabled || len(apiPreview.Destinations) != 1 || !apiPreview.Destinations[0].Recommended {
		t.Fatalf("protected API preview failed: status=%d body=%s", apiPreviewResponse.Code, apiPreviewResponse.Body.String())
	}
	form := url.Values{"key_kind": {"order"}, "key_id": {"11"}, "destination_panel_id": {fmt.Sprint(destinationPanel)}, "destination_inbound_id": {"13"}, "preview_revision": {apiPreview.PreviewRevision}, "idempotency_key": {"e09-review-operation-0001"}, "confirm": {"CREATE REVIEW"}}
	if got := request(http.MethodPost, "/api/transfers/reviews", form, true, "https://attacker.example"); got.Code != http.StatusForbidden {
		t.Fatalf("cross-origin review creation accepted: status=%d body=%s", got.Code, got.Body.String())
	}
	if got := request(http.MethodPost, "/api/transfers/reviews", form, true, origin); got.Code != http.StatusForbidden {
		t.Fatalf("write without CSRF accepted: status=%d body=%s", got.Code, got.Body.String())
	}
	form.Set("csrf", csrfValue(token))
	if _, err := admin.Exec(`UPDATE admin_session_security SET verified_at=0 WHERE token_hash=?`, hashText(token)); err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodPost, "/api/transfers/reviews", form, true, origin); got.Code != http.StatusForbidden {
		t.Fatalf("review creation without recent verification accepted: status=%d body=%s", got.Code, got.Body.String())
	}
	if _, err := admin.Exec(`UPDATE admin_session_security SET verified_at=? WHERE token_hash=?`, apiNow.Unix(), hashText(token)); err != nil {
		t.Fatal(err)
	}
	staleForm := url.Values{}
	for key, values := range form {
		staleForm[key] = append([]string(nil), values...)
	}
	staleForm.Set("preview_revision", hashText("stale preview fixture"))
	if got := request(http.MethodPost, "/api/transfers/reviews", staleForm, true, origin); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "preview_stale_refresh_required") {
		t.Fatalf("stale preview revision was not rejected: status=%d body=%s", got.Code, got.Body.String())
	}
	created := request(http.MethodPost, "/api/transfers/reviews", form, true, origin)
	var createdBody struct {
		ReviewID        string `json:"review_id"`
		ExecutionEnable bool   `json:"execution_enabled"`
	}
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &createdBody) != nil || createdBody.ReviewID == "" || createdBody.ExecutionEnable {
		t.Fatalf("protected review creation failed: status=%d body=%s", created.Code, created.Body.String())
	}
	duplicate := request(http.MethodPost, "/api/transfers/reviews", form, true, origin)
	var duplicateBody struct {
		ReviewID string `json:"review_id"`
	}
	if duplicate.Code != http.StatusCreated || json.Unmarshal(duplicate.Body.Bytes(), &duplicateBody) != nil || duplicateBody.ReviewID != createdBody.ReviewID {
		t.Fatalf("duplicate review request was not idempotent: status=%d body=%s", duplicate.Code, duplicate.Body.String())
	}
	reconcile := request(http.MethodPost, "/api/transfers/reviews/"+createdBody.ReviewID+"/reconcile", url.Values{"csrf": {csrfValue(token)}, "confirm": {"RECONCILE READ ONLY"}}, true, origin)
	var reconciliation struct {
		Evidence struct {
			Conclusion string                `json:"conclusion"`
			Source     transferPanelEvidence `json:"source"`
		} `json:"evidence"`
		RemoteMutations bool `json:"remote_mutations_performed"`
		KeyChanged      bool `json:"key_mapping_changed"`
	}
	if reconcile.Code != http.StatusOK || json.Unmarshal(reconcile.Body.Bytes(), &reconciliation) != nil || reconciliation.Evidence.Conclusion != "source_identity_present_destination_not_visible" || reconciliation.Evidence.Source.ExpectedInboundMatches != 1 || reconciliation.RemoteMutations || reconciliation.KeyChanged {
		t.Fatalf("manual reconciliation was not evidence-only: status=%d body=%s", reconcile.Code, reconcile.Body.String())
	}
	decision := request(http.MethodPost, "/api/transfers/reviews/"+createdBody.ReviewID+"/decision", url.Values{
		"csrf": {csrfValue(token)}, "expected_status": {"pending_review"}, "expected_revision": {"2"}, "decision": {"reviewed"}, "confirm": {"REVIEW"},
	}, true, origin)
	if decision.Code != http.StatusNoContent {
		t.Fatalf("manual review decision failed: status=%d body=%s", decision.Code, decision.Body.String())
	}
	duplicateAfterDecision := request(http.MethodPost, "/api/transfers/reviews", form, true, origin)
	var duplicateAfterDecisionBody struct {
		ReviewID string `json:"review_id"`
		Status   string `json:"status"`
		Revision int64  `json:"revision"`
	}
	if duplicateAfterDecision.Code != http.StatusCreated || json.Unmarshal(duplicateAfterDecision.Body.Bytes(), &duplicateAfterDecisionBody) != nil || duplicateAfterDecisionBody.ReviewID != createdBody.ReviewID || duplicateAfterDecisionBody.Status != "reviewed" || duplicateAfterDecisionBody.Revision != 3 {
		t.Fatalf("idempotent review retry returned stale status: status=%d body=%s", duplicateAfterDecision.Code, duplicateAfterDecision.Body.String())
	}
	if got := request(http.MethodPost, "/api/transfers/execute", url.Values{"csrf": {csrfValue(token)}}, true, origin); got.Code != http.StatusNotFound {
		t.Fatalf("remote execution endpoint unexpectedly exists: status=%d body=%s", got.Code, got.Body.String())
	}
	if after := transferBusinessSnapshot(t, shop); before != after {
		t.Fatalf("review changed wallet/key/reservation state: before=%+v after=%+v", before, after)
	}
	var auditCount int
	if err := shop.QueryRow(`SELECT count(*) FROM capacity_audit WHERE action='key_transfer_review_created'`).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("review audit missing or duplicated: count=%d err=%v", auditCount, err)
	}
	if mutatingRequests.Load() != 0 {
		t.Fatalf("review workflow issued remote mutation requests: %d", mutatingRequests.Load())
	}
}

func containsTransferReason(reasons []string, want string) bool {
	for _, reason := range reasons {
		if reason == want {
			return true
		}
	}
	return false
}

func transferBool(value bool) *bool { return &value }

type transferBusinessState struct {
	Balance          int64
	LedgerRows       int64
	RenewalRows      int64
	ClientInfo       string
	PanelID          int64
	InboundID        int64
	CapacityReserves int64
}

func transferBusinessSnapshot(t *testing.T, shop *sql.DB) transferBusinessState {
	t.Helper()
	var state transferBusinessState
	if err := shop.QueryRow(`SELECT balance,(SELECT count(*) FROM ledger WHERE user_id=41) FROM users WHERE id=41`).Scan(&state.Balance, &state.LedgerRows); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT coalesce(client_info,''),panel_id,inbound_id FROM orders WHERE id=11`).Scan(&state.ClientInfo, &state.PanelID, &state.InboundID); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM key_renewals`).Scan(&state.RenewalRows); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM capacity_reservations`).Scan(&state.CapacityReserves); err != nil {
		t.Fatal(err)
	}
	return state
}
