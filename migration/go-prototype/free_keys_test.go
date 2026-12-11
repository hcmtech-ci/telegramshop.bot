package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type redeemProvisionMock struct{ calls atomic.Int32 }

func (m *redeemProvisionMock) ValidateTarget(_ context.Context, panel, inbound int64) error {
	if panel != 8 || inbound != 13 {
		return errInvalid
	}
	return nil
}
func (m *redeemProvisionMock) Create(_ context.Context, op provisionOperation) (provisionResult, issuedClient) {
	m.calls.Add(1)
	return remoteSucceeded, issuedClient{ID: op.ClientID, Email: op.Email, SubID: op.SubID, URI: "vless://fixture", QuotaBytes: op.QuotaBytes, ExpiryMS: op.ExpiryMS, DeviceLimit: op.DeviceLimit}
}
func (m *redeemProvisionMock) Reconcile(ctx context.Context, op provisionOperation) (provisionResult, issuedClient) {
	return m.Create(ctx, op)
}

func TestRedeemBatchClaimIsAtomicRestartSafeAndOneUse(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(4)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	if err := migrateTelegram(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=901 WHERE id=1 AND active=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO panels(id,name,base_url,username,password_enc,share_host,created,enabled) VALUES(8,'fixture','https://panel.fixture.test','','','vpn.fixture.test','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO users(id,name,created) VALUES(41,'Customer','fixture') ON CONFLICT(id) DO UPDATE SET name=excluded.name`); err != nil {
		t.Fatal(err)
	}
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"ok":true,"result":{}}`)) }))
	defer apiServer.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = apiServer.URL
	bot := goTelegramBot{shop: shop, admin: securityStore{db: admin}, api: api, now: func() time.Time { return now }}
	provider := &redeemProvisionMock{}
	codes, err := bot.createRedeemBatch(ctx, 901, "jp", 30, 8, 13, provider)
	if err != nil || len(codes) != 5 {
		t.Fatalf("codes=%v err=%v", codes, err)
	}
	var count int
	if err := shop.QueryRow("SELECT count(*) FROM redeem_codes WHERE batch_id=(SELECT batch_id FROM redeem_codes WHERE code=?)", codes[0]).Scan(&count); err != nil || count != 5 {
		t.Fatalf("batch count=%d err=%v", count, err)
	}
	if err := bot.setRedeemCodePolicy(ctx, 901, codes[0], 1, "2026-12-12T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	var active int
	if err := shop.QueryRow("SELECT is_active FROM redeem_codes WHERE code=?", codes[0]).Scan(&active); err != nil || active != 1 {
		t.Fatal("expiry configuration changed active state", active, err)
	}
	var keyID int64
	if err := shop.QueryRow("SELECT free_key_id FROM redeem_codes WHERE code=?", codes[0]).Scan(&keyID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := bot.redeemCode(ctx, 41, codes[0], false, provider); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if provider.calls.Load() != 1 {
		t.Fatalf("remote create count=%d", provider.calls.Load())
	}
	var used int64
	var state string
	var raw string
	if err := shop.QueryRow(`SELECT r.use_count,o.state,f.client_info FROM redeem_codes r JOIN go_free_key_operations o ON o.code=r.code JOIN free_keys f ON f.id=r.free_key_id WHERE r.code=?`, codes[0]).Scan(&used, &state, &raw); err != nil || used != 1 || state != "completed" {
		t.Fatalf("used=%d state=%s err=%v", used, state, err)
	}
	var issued issuedClient
	if err := json.Unmarshal([]byte(raw), &issued); err != nil || issued.ID == "" {
		t.Fatalf("issued key not persisted: %v", err)
	}
	var owner int64
	if err := shop.QueryRow("SELECT user_id FROM free_keys WHERE id=?", keyID).Scan(&owner); err != nil || owner != 41 {
		t.Fatalf("key owner=%d err=%v", owner, err)
	}
	var notices int
	if err := shop.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'tg-free:%' AND recipient_telegram_id=41").Scan(&notices); err != nil || notices != 1 {
		t.Fatalf("durable delivery notices=%d err=%v", notices, err)
	}
	if _, err := shop.Exec("UPDATE go_free_key_operations SET state='working' WHERE code=?", codes[0]); err != nil {
		t.Fatal(err)
	}
	if err := recoverInterruptedRedeems(ctx, shop, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT state FROM go_free_key_operations WHERE code=?", codes[0]).Scan(&state); err != nil || state != "unknown" {
		t.Fatalf("restart state=%s err=%v", state, err)
	}
	if err := bot.redeemCode(ctx, 41, codes[0], true, provider); err != nil {
		t.Fatal(err)
	}
	if provider.calls.Load() != 2 {
		t.Fatalf("expected one reconciliation after restart; calls=%d", provider.calls.Load())
	}
	if err := bot.setRedeemCodeActive(ctx, 901, codes[1], false); err != nil {
		t.Fatal(err)
	}
	if err := bot.redeemCode(ctx, 41, codes[1], false, provider); err != nil {
		t.Fatal(err)
	}
	if err := bot.redeemCode(ctx, 42, codes[0], false, provider); err != nil {
		t.Fatal(err)
	}
	if provider.calls.Load() != 2 {
		t.Fatalf("invalid/inactive redemption called panel: %d", provider.calls.Load())
	}
	var secondUse int
	if err := shop.QueryRow("SELECT use_count FROM redeem_codes WHERE code=?", codes[1]).Scan(&secondUse); err != nil || secondUse != 0 {
		t.Fatalf("inactive code use count=%d err=%v", secondUse, err)
	}
	if err := bot.setRedeemCodePolicy(ctx, 999999999, codes[2], 1, "none"); err == nil {
		t.Fatal("unlinked Admin changed code policy")
	}
}
