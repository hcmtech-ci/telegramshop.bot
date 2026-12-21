package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTelegramAPIAndPollingUseMockService(t *testing.T) {
	var calls []string
	var callsMu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/botSYNTHETIC_TOKEN/") {
			t.Errorf("token path missing: %s", r.URL.Path)
		}
		callsMu.Lock()
		calls = append(calls, r.URL.Path)
		callsMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:] {
		case "getUpdates":
			var request struct {
				Offset int64 `json:"offset"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			if request.Offset >= 10 {
				_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
			} else {
				_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":9,"message":{"message_id":1,"chat":{"id":41,"type":"private"},"from":{"id":41,"first_name":"Aye"},"text":"/start"}}]}`))
			}
		case "sendMessage":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":3}}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"ok":false,"description":"do not leak token or body"}`))
		}
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	var offsetSaved int64
	handled := 0
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bot := telegramBot{api: api, offset: func(context.Context) (int64, error) { return offsetSaved, nil }, save: func(_ context.Context, v int64) error { offsetSaved = v; cancel(); return nil }, handle: func(ctx context.Context, u telegramUpdate) error {
		handled++
		return api.sendText(ctx, u.Message.Chat.ID, "welcome", nil)
	}}
	bot.run(ctx)
	if handled != 1 || offsetSaved != 10 {
		t.Fatalf("handled=%d offset=%d", handled, offsetSaved)
	}
	callsMu.Lock()
	defer callsMu.Unlock()
	if len(calls) < 2 || calls[0] != "/botSYNTHETIC_TOKEN/getUpdates" || calls[1] != "/botSYNTHETIC_TOKEN/sendMessage" {
		t.Fatalf("calls=%v", calls)
	}
}

func TestTelegramAPIFailureDoesNotReturnProviderBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte("secret provider diagnostic"))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	err := api.call(context.Background(), "sendMessage", map[string]any{"chat_id": 1, "text": "x"}, nil)
	if err == nil || strings.Contains(err.Error(), "secret provider diagnostic") || strings.Contains(err.Error(), "SYNTHETIC_TOKEN") {
		t.Fatalf("unsafe provider error: %v", err)
	}
}

func TestTelegramNameFallbackAndUnicodeTruncation(t *testing.T) {
	if got := tgName(telegramUser{ID: 73}); got != "TG-73" {
		t.Fatalf("missing display name fallback=%q", got)
	}
	got := tgName(telegramUser{ID: 73, FirstName: strings.Repeat("က", 201)})
	if len([]rune(got)) != 200 || !utf8.ValidString(got) {
		t.Fatalf("display name was not safely truncated: runes=%d valid=%t", len([]rune(got)), utf8.ValidString(got))
	}
}

func TestTelegramCallbackActionPrecedesAcknowledgement(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE shop_plans(id INTEGER PRIMARY KEY,name TEXT,quota_gb TEXT,validity_days INTEGER,price_mmk INTEGER,device_limit INTEGER,active INTEGER,unlimited_data INTEGER DEFAULT 0,unlimited_validity INTEGER DEFAULT 0);`); err != nil {
		t.Fatal(err)
	}
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	bot := goTelegramBot{shop: db, api: api}
	callback := telegramCallback{ID: "callback-1", From: telegramUser{ID: 41}, Data: "buy", Message: &telegramMessage{Chat: struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	}{ID: 41, Type: "private"}}}
	if err := bot.handleCallback(context.Background(), 10, callback); err != nil {
		t.Fatal(err)
	}
	if len(methods) != 2 || methods[0] != "sendMessage" || methods[1] != "answerCallbackQuery" {
		t.Fatalf("callback was acknowledged before action: %v", methods)
	}
}

func TestTelegramTemplateFallsBackWhenRequiredPlaceholderIsMissing(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE bot_message_templates(template_key TEXT PRIMARY KEY,body TEXT NOT NULL);INSERT INTO bot_message_templates VALUES('order_placed','Custom text without required fields')`); err != nil {
		t.Fatal(err)
	}
	bot := goTelegramBot{shop: db}
	fallback := "Order {order_id}: {plan}, {payment}, wallet {balance}"
	got := bot.template(context.Background(), "order_placed", fallback, map[string]string{"order_id": "12", "plan": "Plan A", "payment": "100 MMK", "balance": "500 MMK"})
	if got != "Order 12: Plan A, 100 MMK, wallet 500 MMK" {
		t.Fatalf("invalid custom template did not safely fall back: %q", got)
	}
}

func TestTelegramSupportMediaDeduplicatesByMessageID(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE users(id INTEGER PRIMARY KEY,name TEXT,created TEXT,username TEXT,first_name TEXT,last_name TEXT);` + telegramShopDDL); err != nil {
		t.Fatal(err)
	}
	bot := goTelegramBot{shop: db, now: time.Now}
	user := telegramUser{ID: 41, FirstName: "Aye"}
	m := telegramMessage{ID: 77, From: &user, Text: "Please help", Chat: struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	}{41, "private"}}
	if err := bot.recordSupport(context.Background(), 1, m); err != nil {
		t.Fatal(err)
	}
	if err := bot.recordSupport(context.Background(), 1, m); err != nil {
		t.Fatal(err)
	}
	var count int
	var body, kind string
	if err := db.QueryRow("SELECT count(*),max(body),max(kind) FROM support_messages WHERE customer_id=41").Scan(&count, &body, &kind); err != nil || count != 1 || body != "Please help" || kind != "text" {
		t.Fatalf("count=%d body=%q kind=%q err=%v", count, body, kind, err)
	}
}

func TestTelegramKeyListIsScopedToValidatedUser(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, ddl := range []string{`CREATE TABLE users(id INTEGER PRIMARY KEY,name TEXT);CREATE TABLE panels(id INTEGER PRIMARY KEY,name TEXT);CREATE TABLE orders(id INTEGER PRIMARY KEY,user_id INTEGER,plan TEXT,status TEXT,deleted_at TEXT,client_info TEXT,panel_id INTEGER,inbound_id INTEGER,quota_gb TEXT,validity_days INTEGER);CREATE TABLE free_keys(id INTEGER PRIMARY KEY,user_id INTEGER,plan TEXT,deleted_at TEXT,client_info TEXT,panel_id INTEGER,inbound_id INTEGER,duration_days INTEGER);`,
		`INSERT INTO users VALUES(10,'Owner A'),(20,'Owner B');INSERT INTO panels VALUES(1,'Panel Alpha');`,
		`INSERT INTO orders(id,user_id,plan,status,client_info,panel_id,quota_gb,validity_days) VALUES(1,10,'Plan A','completed','{"uri":"vless://only-user-10","subscription_url":"https://example.invalid/a","expiry_ms":1893456000000,"quota_bytes":1073741824}',1,'1',30),(2,20,'Plan B','completed','{"uri":"vless://only-user-20","subscription_url":"https://example.invalid/b","expiry_ms":1893456000000,"quota_bytes":1073741824}',1,'1',30);`} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		sent = append(sent, request.Text)
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	bot := goTelegramBot{shop: db, api: api}
	if err := bot.showKeys(context.Background(), 10, 10); err != nil {
		t.Fatal(err)
	}
	if err := bot.showKeys(context.Background(), 20, 20); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || !strings.Contains(sent[0], "vless://only-user-10") || strings.Contains(sent[0], "only-user-20") || !strings.Contains(sent[1], "vless://only-user-20") || strings.Contains(sent[1], "only-user-10") {
		t.Fatalf("customer keys were not isolated: %q", sent)
	}
}

func TestTelegramTopupApprovalIsIdempotentAndPermissionChecked(t *testing.T) {
	shop, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()
	shop.SetMaxOpenConns(1)
	admin, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	admin.SetMaxOpenConns(1)
	_, err = shop.Exec(`CREATE TABLE users(id INTEGER PRIMARY KEY,balance INTEGER NOT NULL);INSERT INTO users VALUES(41,500);CREATE TABLE ledger(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER,delta INTEGER,note TEXT,admin_id INTEGER,created TEXT);CREATE TABLE topups(id INTEGER PRIMARY KEY,user_id INTEGER,amount INTEGER,status TEXT);INSERT INTO topups VALUES(5,41,1000,'pending');CREATE TABLE go_financial_actions(id TEXT PRIMARY KEY,kind TEXT,target_id INTEGER,admin_id INTEGER,amount_mmk INTEGER,reason TEXT,created_at TEXT,ledger_id INTEGER);CREATE TABLE go_financial_notifications(action_id TEXT,customer_id INTEGER,kind TEXT,created_at TEXT,delivered_at TEXT)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = admin.Exec(`CREATE TABLE admin_accounts(id INTEGER PRIMARY KEY,role TEXT,telegram_id INTEGER,active INTEGER);INSERT INTO admin_accounts VALUES(1,'owner',901,1);CREATE TABLE account_factors(account_id INTEGER,secret_enc TEXT,last_counter INTEGER);CREATE TABLE admin_security_policy(id INTEGER,require_admin_totp INTEGER);CREATE TABLE admin_denied_permissions(account_id INTEGER,permission TEXT)`)
	if err != nil {
		t.Fatal(err)
	}
	bot := goTelegramBot{shop: shop, admin: securityStore{db: admin}, now: time.Now}
	if err := bot.resolveTopupTelegram(context.Background(), 901, 901, 5, true); err != nil {
		t.Fatal(err)
	}
	if err := bot.resolveTopupTelegram(context.Background(), 901, 901, 5, true); err != nil {
		t.Fatal(err)
	}
	var balance int
	var ledger int
	if err := shop.QueryRow("SELECT balance,(SELECT count(*) FROM ledger WHERE user_id=41) FROM users WHERE id=41").Scan(&balance, &ledger); err != nil || balance != 1500 || ledger != 1 {
		t.Fatalf("balance=%d ledger=%d err=%v", balance, ledger, err)
	}
	var denied int
	_, _ = admin.Exec("INSERT INTO admin_accounts VALUES(2,'admin',902,0)")
	if _, err := bot.admin.authorizeTelegram(context.Background(), 902, "payments"); err == nil {
		denied = 0
	} else {
		denied = 1
	}
	if denied != 1 {
		t.Fatal("deactivated Telegram admin retained payment permission")
	}
}

func TestTelegramAdminWalletAndManualIssueUseDurableServices(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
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
	// The restored synthetic archive predates an explicit admin policy.
	// This test exercises the explicitly permitted password-only policy.
	if _, err := admin.Exec("INSERT INTO admin_security_policy(id,require_admin_totp) VALUES(1,0) ON CONFLICT(id) DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	if err := migrateTelegram(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=901 WHERE id=1 AND active=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO panels(id,name,base_url,username,password_enc,share_host,created,enabled) VALUES(8,'fixture','https://panel.fixture.test','','','vpn.fixture.test','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	store := financeStore{shop: shop, security: securityStore{db: admin}}
	if err := store.adjustWallet(ctx, "", "tg-adjust-1", 41, 125, "verified fixture adjustment", now, 901); err != nil {
		t.Fatal(err)
	}
	if err := store.adjustWallet(ctx, "", "tg-adjust-1", 41, 125, "verified fixture adjustment", now, 901); err != nil {
		t.Fatal(err)
	}
	var balance, ledger, notices int64
	if err := shop.QueryRow("SELECT balance,(SELECT count(*) FROM ledger WHERE user_id=41 AND admin_id=901),(SELECT count(*) FROM go_financial_notifications WHERE kind='wallet-adjusted') FROM users WHERE id=41").Scan(&balance, &ledger, &notices); err != nil || balance != 6125 || ledger != 1 || notices != 1 {
		t.Fatalf("balance=%d ledger=%d notifications=%d err=%v", balance, ledger, notices, err)
	}
	quote := manualIssueQuote{Nonce: "telegram-manual-fixture", UserID: 41, Name: "Fixture Customer", Plan: "Custom", QuotaGB: "1", Days: 30, Devices: 1, Price: 1000, Amount: 1000, PanelID: 8, Inbound: 13}
	issueID, err := store.previewManualIssue(ctx, "", quote, now, 901)
	if err != nil {
		t.Fatal(err)
	}
	_, orderID, _, err := store.reserveManualIssue(ctx, "", issueID, now, 901)
	if err != nil {
		t.Fatal(err)
	}
	provider := &manualProvision{}
	if err := store.processProvision(ctx, "", orderID, 8, 13, false, provider, now, 901); err != nil {
		t.Fatal(err)
	}
	if err := store.syncManualIssue(ctx, orderID, now); err != nil {
		t.Fatal(err)
	}
	if err := store.processProvision(ctx, "", orderID, 8, 13, false, provider, now, 901); err != nil {
		t.Fatal(err)
	}
	if provider.calls != 1 {
		t.Fatalf("duplicate remote issue attempts=%d", provider.calls)
	}
	if err := shop.QueryRow("SELECT balance FROM users WHERE id=41").Scan(&balance); err != nil || balance != 5125 {
		t.Fatalf("manual charge not applied exactly once: balance=%d err=%v", balance, err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET active=0 WHERE telegram_id=901"); err != nil {
		t.Fatal(err)
	}
	if err := store.adjustWallet(ctx, "", "tg-adjust-revoked", 41, 1, "must reject", now, 901); err == nil {
		t.Fatal("deactivated Telegram Admin retained wallet permission")
	}
	if _, err := admin.Exec(`INSERT INTO admin_accounts(username,password_hash,telegram_id,role,active,created_at,updated_at)
	 SELECT 'tg-fixture-admin',password_hash,987650902,'admin',1,created_at,updated_at FROM admin_accounts WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := store.adjustWallet(ctx, "", "tg-adjust-admin-active", 41, 1, "active Admin accepted", now, 987650902); err != nil {
		t.Fatalf("active linked Admin denied: %v", err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=NULL WHERE username='tg-fixture-admin'"); err != nil {
		t.Fatal(err)
	}
	if err := store.adjustWallet(ctx, "", "tg-adjust-unlinked", 41, 1, "must reject", now, 987650902); err == nil {
		t.Fatal("unlinked Telegram account retained wallet permission")
	}
}

func TestTelegramMigrationRegistersV10(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := migratePanelMonitoring(ctx, db); err != nil {
		t.Fatal(err)
	}
	err = migrateTelegram(ctx, db)
	version, inspectErr := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil {
		if _, seedErr := db.ExecContext(ctx, telegramShopDDL+" PRAGMA user_version=8"); seedErr == nil {
			if catalogRows, catalogErr := catalog(ctx, db, "main"); catalogErr == nil {
				version.fingerprint = schemaFingerprint(catalogRows)
				_, _ = db.ExecContext(ctx, "PRAGMA user_version=7")
				_, _ = db.ExecContext(ctx, "DROP TABLE go_telegram_runtime; DROP TABLE go_telegram_flows; DROP TABLE support_messages; DROP TABLE support_events; DROP TABLE support_conversations")
			}
		}
	}
	if inspectErr != nil {
		t.Fatalf("fingerprint=%s, migration=%v, inspect=%v", version.fingerprint, err, inspectErr)
	}
	if err != nil {
		t.Fatalf("migration=%v fingerprint=%s", err, version.fingerprint)
	}
	if version.version != 10 {
		t.Fatalf("shop schema version=%d", version.version)
	}
	if _, err := db.Exec("UPDATE go_telegram_runtime SET update_offset=123 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	var offset int64
	if err := db.QueryRow("SELECT update_offset FROM go_telegram_runtime WHERE id=1").Scan(&offset); err != nil || offset != 123 {
		t.Fatalf("offset=%d err=%v", offset, err)
	}
}

func TestTelegramCheckoutGroupCallbacks(t *testing.T) {
	ctx := context.Background()
	db, adminPath := capacityFixture(t)
	if err := migrateAllocation(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var active, inactive, panel int64
	for query, dest := range map[string]*int64{
		"SELECT id FROM server_groups WHERE stable_id='sg'":   &active,
		"SELECT id FROM server_groups WHERE stable_id='us'":   &inactive,
		"SELECT id FROM panels WHERE name='Capacity fixture'": &panel,
	} {
		if err := db.QueryRow(query).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("UPDATE server_groups SET status='paused' WHERE id=?", inactive); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, active); err != nil {
		t.Fatal(err)
	}
	payloads := make(chan string, 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&payload); err == nil {
			payloads <- string(payload)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	reads, unavailable := 0, false
	bot := goTelegramBot{shop: db, admin: securityStore{db: admin}, api: api, now: time.Now, capacity: &capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
		reads++
		if unavailable {
			return remotePanelCapacity{}, errPanelTransport
		}
		return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
	}}}
	click := func(message, update int64, data string) {
		t.Helper()
		msg := &telegramMessage{ID: message}
		msg.Chat.ID, msg.Chat.Type = 41, "private"
		if err := bot.handleCallback(ctx, update, telegramCallback{ID: fmt.Sprint(update), From: telegramUser{ID: 41}, Data: data, Message: msg}); err != nil {
			t.Fatal(err)
		}
	}
	click(11, 100, "target:9:123:456")
	var output string
	for len(payloads) > 0 {
		output += <-payloads
	}
	if !strings.Contains(output, fmt.Sprintf("checkout-group:9:%d", active)) || strings.Contains(output, fmt.Sprintf("checkout-group:9:%d", inactive)) || reads != 0 {
		t.Fatal("legacy selection did not display only active groups")
	}
	assertBalance := func(want int64) {
		t.Helper()
		var balance int64
		if err := db.QueryRow("SELECT balance FROM users WHERE id=41").Scan(&balance); err != nil || balance != want {
			t.Fatal(balance, err)
		}
	}
	click(12, 101, fmt.Sprintf("checkout-group:9:%d", inactive))
	assertBalance(6000)
	if reads != 0 {
		t.Fatal("inactive group attempted a panel read")
	}
	unavailable = true
	click(13, 102, fmt.Sprintf("checkout-group:9:%d", active))
	assertBalance(6000)
	unavailable = false
	click(13, 103, fmt.Sprintf("checkout-group:9:%d", active))
	click(13, 104, fmt.Sprintf("checkout-group:9:%d", active))
	assertBalance(3000)
	var decisions int
	if err := db.QueryRow("SELECT count(*) FROM allocation_decisions").Scan(&decisions); err != nil || decisions != 1 || reads != 2 {
		t.Fatal(decisions, reads, err)
	}
}

func TestTelegramGroupPlanPurchaseSnapshotsServerPriceAndReplays(t *testing.T) {
	ctx := context.Background()
	db, adminPath := capacityFixture(t)
	if err := migrateUnlimitedTerms(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var group, panel, offer int64
	for query, dest := range map[string]*int64{
		"SELECT id FROM server_groups WHERE stable_id='sg'":   &group,
		"SELECT id FROM panels WHERE name='Capacity fixture'": &panel,
	} {
		if err := db.QueryRow(query).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM group_plans WHERE group_id=? AND source_plan_id=9 AND active=1", group).Scan(&offer); err != nil {
		t.Fatal(err)
	}
	var payloads []struct {
		Text   string `json:"text"`
		Markup struct {
			Inline [][]struct {
				Text string `json:"text"`
				Data string `json:"callback_data"`
			} `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Text   string `json:"text"`
			Markup struct {
				Inline [][]struct {
					Text string `json:"text"`
					Data string `json:"callback_data"`
				} `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		payloads = append(payloads, payload)
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":15}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	now := time.Now().UTC()
	bot := goTelegramBot{shop: db, admin: securityStore{db: admin}, api: api, now: func() time.Time { return now }, capacity: &capacityService{shop: db, now: func() time.Time { return now }, read: func(_ context.Context, panelID int64) (remotePanelCapacity, error) {
		return syntheticCapacityRead(panelID, 13, 0, now)(context.Background(), panelID)
	}}}
	if err := bot.showPlans(ctx, 41); err != nil {
		t.Fatal(err)
	}
	click := func(data string, message int64) {
		t.Helper()
		msg := &telegramMessage{ID: message}
		msg.Chat.ID, msg.Chat.Type = 41, "private"
		if err := bot.handleCallback(ctx, message, telegramCallback{ID: fmt.Sprintf("purchase-%d", message), From: telegramUser{ID: 41}, Data: data, Message: msg}); err != nil {
			t.Fatal(err)
		}
	}
	click(fmt.Sprintf("shop-group:%d", group), 11)
	click(fmt.Sprintf("group-plan:%d:%d", group, offer), 12)
	confirm := fmt.Sprintf("group-confirm:%d:%d:3000", group, offer)
	click(confirm, 13)
	click(confirm, 13)
	var count int
	var savedOffer, savedGroup, amount int64
	if err := db.QueryRow("SELECT count(*),max(group_plan_id),max(server_group_id),max(amount) FROM orders WHERE user_id=41 AND checkout_token LIKE 'checkout:41:telegram-group-plan:%'").Scan(&count, &savedOffer, &savedGroup, &amount); err != nil || count != 1 || savedOffer != offer || savedGroup != group || amount != 3000 {
		t.Fatal("group purchase was not durably price/group snapshotted exactly once", count, savedOffer, savedGroup, amount, err)
	}
	if balance, err := walletBalance(ctx, db, 41); err != nil || balance != 3000 {
		t.Fatal("duplicate Telegram confirmation changed wallet twice", balance, err)
	}
	var confirms int
	for _, payload := range payloads {
		for _, row := range payload.Markup.Inline {
			for _, button := range row {
				if button.Data == confirm {
					confirms++
				}
			}
		}
	}
	if confirms != 1 {
		t.Fatalf("purchase confirmation callback was not stable: %d occurrences", confirms)
	}
	var racePlan int64
	if err := db.QueryRow(`INSERT INTO group_plans(group_id,code,name,quota_gb,validity_days,price_mmk,device_limit,active,created_at,updated_at)
		VALUES(?, 'price-race','Price Race','1',10,2000,1,1,'fixture','fixture') RETURNING id`, group).Scan(&racePlan); err != nil {
		t.Fatal(err)
	}
	click(fmt.Sprintf("group-plan:%d:%d", group, racePlan), 16)
	staleConfirmation := fmt.Sprintf("group-confirm:%d:%d:2000", group, racePlan)
	if _, err := db.Exec("UPDATE group_plans SET price_mmk=3500 WHERE id=?", racePlan); err != nil {
		t.Fatal(err)
	}
	click(staleConfirmation, 17)
	if err := db.QueryRow("SELECT count(*) FROM orders WHERE user_id=41 AND checkout_token LIKE 'checkout:41:telegram-group-plan:%'").Scan(&count); err != nil || count != 1 {
		t.Fatal("stale confirmation created another order", count, err)
	}
	if balance, err := walletBalance(ctx, db, 41); err != nil || balance != 3000 {
		t.Fatal("stale confirmation charged the wallet", balance, err)
	}
}

func TestTelegramRenewalOffersRemainBoundToExistingKeyGroup(t *testing.T) {
	ctx := context.Background()
	db, adminPath := capacityFixture(t)
	if err := migrateGroupPlans(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := migrateUnlimitedTerms(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var group, otherGroup, panel, offer, otherOffer int64
	for query, dest := range map[string]*int64{
		"SELECT id FROM server_groups WHERE stable_id='sg'":   &group,
		"SELECT id FROM server_groups WHERE stable_id='us'":   &otherGroup,
		"SELECT id FROM panels WHERE name='Capacity fixture'": &panel,
	} {
		if err := db.QueryRow(query).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("INSERT OR REPLACE INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM group_plans WHERE group_id=? AND source_plan_id=9 AND active=1", group).Scan(&offer); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM group_plans WHERE group_id=? AND source_plan_id=9 AND active=1", otherGroup).Scan(&otherOffer); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE orders SET user_id=41,status='completed',deleted_at=NULL,client_info='{"email":"renewal-fixture"}',panel_id=?,inbound_id=13,server_group_id=? WHERE id=11`, panel, group); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE key_renewals SET status='complete' WHERE key_kind='o' AND key_id=11 AND status IN ('pending','reserved','recovery')"); err != nil {
		t.Fatal(err)
	}
	var callbacks []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Markup struct {
				Inline [][]struct {
					Data string `json:"callback_data"`
				} `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		for _, row := range payload.Markup.Inline {
			for _, button := range row {
				callbacks = append(callbacks, button.Data)
			}
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":22}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	bot := goTelegramBot{shop: db, admin: securityStore{db: admin}, api: api, now: time.Now, capacity: &capacityService{shop: db}}
	if err := bot.showRenewalPlans(ctx, 41, 41, "order", 11); err != nil {
		t.Fatal(err)
	}
	selected := fmt.Sprintf("renew-group-plan:order:11:%d:3000", offer)
	foundSelected := false
	for _, callback := range callbacks {
		if callback == selected {
			foundSelected = true
		}
		if strings.HasPrefix(callback, fmt.Sprintf("renew-group-plan:order:11:%d:", otherOffer)) {
			t.Fatal("renewal offered a plan from a different group", callback)
		}
	}
	if !foundSelected {
		t.Fatal("renewal did not offer a plan from the key's own group", callbacks)
	}
	msg := &telegramMessage{ID: 23}
	msg.Chat.ID, msg.Chat.Type = 41, "private"
	if err := bot.handleCallback(ctx, 23, telegramCallback{ID: "renew-group-plan", From: telegramUser{ID: 41}, Data: selected, Message: msg}); err != nil {
		t.Fatal(err)
	}
	if err := bot.handleCallback(ctx, 24, telegramCallback{ID: "renew-group-plan-replay", From: telegramUser{ID: 41}, Data: selected, Message: msg}); err != nil {
		t.Fatal(err)
	}
	var count, snapGroup, snapOffer, snapPrice, snapDays int64
	if err := db.QueryRow("SELECT count(*),max(server_group_id),max(group_plan_id),max(price_mmk),max(duration_days) FROM key_renewals WHERE key_kind='o' AND key_id=11 AND status='pending'").Scan(&count, &snapGroup, &snapOffer, &snapPrice, &snapDays); err != nil || count != 1 || snapGroup != group || snapOffer != offer || snapPrice != 3000 || snapDays != 30 {
		t.Fatal("renewal did not preserve key group or offer snapshot", count, snapGroup, snapOffer, snapPrice, snapDays, err)
	}
	if _, err := db.Exec("UPDATE group_plans SET price_mmk=9900,quota_gb='50',validity_days=90 WHERE id=?", offer); err != nil {
		t.Fatal(err)
	}
	var snapshot string
	if err := db.QueryRow("SELECT price_mmk||':'||purchased_bytes||':'||duration_days FROM key_renewals WHERE key_kind='o' AND key_id=11 AND status='pending'").Scan(&snapshot); err != nil || snapshot != fmt.Sprintf("3000:%d:30", 12<<30) {
		t.Fatal("changing catalog terms altered pending renewal snapshot", snapshot, err)
	}
}

func TestTelegramAdminGroupIssueCallbacks(t *testing.T) {
	ctx := context.Background()
	db, adminPath := capacityFixture(t)
	if err := migrateBotSettings(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	exec := func(db *sql.DB, query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	number := func(query string, args ...any) int64 {
		t.Helper()
		var value int64
		if err := db.QueryRow(query, args...).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	exec(admin, "UPDATE admin_accounts SET telegram_id=901 WHERE id=1")
	panel := number("SELECT id FROM panels WHERE name='Capacity fixture'")
	group := number("SELECT id FROM server_groups WHERE stable_id='sg'")
	exec(db, "INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group)
	exec(db, "INSERT OR REPLACE INTO bot_message_templates(template_key,body) VALUES('issue_group_confirm',?)", "စိတ်ကြိုက်အတည်ပြုချက် {name} {customer_id} {plan} {quota} {days} {devices} {group} {amount}")
	payloads := make(chan string, 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&payload); err == nil {
			payloads <- string(payload)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	reads := 0
	blockCapacity := false
	bot := goTelegramBot{shop: db, admin: securityStore{db: admin}, panels: panelStore{db: db}, cache: &panelReadCache{}, api: api, now: time.Now,
		capacity: &capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
			reads++
			if blockCapacity {
				return remotePanelCapacity{}, errPanelTransport
			}
			return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
		}}}
	click := func(actor int64, data string) {
		t.Helper()
		msg := &telegramMessage{ID: 10}
		msg.Chat.ID, msg.Chat.Type = actor, "private"
		if err := bot.handleCallback(ctx, 1, telegramCallback{ID: "fixture", From: telegramUser{ID: actor}, Data: data, Message: msg}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		token        string
		user, amount int64
	}{{"free-fixture", 99001, 0}, {"paid-fixture", 41, 1000}} {
		flow := telegramTopupFlow{Token: tc.token, CustomerID: tc.user, Name: "Fixture Customer", PlanName: "Custom", QuotaGB: "1", Days: 30, Devices: 1, Price: 1000, Amount: tc.amount}
		if err := bot.saveFlow(ctx, 901, "issue-target", flow); err != nil {
			t.Fatal(err)
		}
		selectGroup := fmt.Sprintf("admin-issue-group:%s:%d", tc.token, group)
		click(902, selectGroup)
		exec(db, "UPDATE server_groups SET status='paused' WHERE id=?", group)
		click(901, selectGroup)
		if number("SELECT count(*) FROM manual_key_issues WHERE nonce=?", tc.token) != 0 {
			t.Fatal("unauthorized or paused selection created draft")
		}
		exec(db, "UPDATE server_groups SET status='active' WHERE id=?", group)
		click(901, selectGroup)
		var output string
		for len(payloads) > 0 {
			output += <-payloads
		}
		if !strings.Contains(output, "စိတ်ကြိုက်အတည်ပြုချက်") {
			t.Fatal("editable template was not rendered")
		}
		issue := number("SELECT id FROM manual_key_issues WHERE nonce=?", tc.token)
		confirm := fmt.Sprintf("admin-issue-confirm:%d", issue)
		exec(admin, "UPDATE admin_accounts SET telegram_id=903 WHERE id=1")
		click(901, confirm)
		exec(admin, "UPDATE admin_accounts SET telegram_id=901 WHERE id=1")
		blockCapacity = true
		click(901, confirm)
		if number("SELECT coalesce(order_id,0) FROM manual_key_issues WHERE id=?", issue) != 0 {
			t.Fatal("revoked or unavailable confirmation created order")
		}
		blockCapacity = false
		click(901, confirm)
		order := number("SELECT order_id FROM manual_key_issues WHERE id=?", issue)
		if number("SELECT count(*) FROM go_provisioning_operations WHERE order_id=? AND panel_id=? AND inbound_id=13 AND state='unknown'", order, panel) != 1 {
			t.Fatal("expected the original target to retain an uncertain provisioning result")
		}
		before := reads
		click(901, confirm)
		if reads != before || number("SELECT order_id FROM manual_key_issues WHERE id=?", issue) != order {
			t.Fatal("duplicate confirmation selected a new target")
		}
	}
	if number("SELECT balance FROM users WHERE id=41") != 5000 || number("SELECT balance FROM users WHERE id=99001") != 0 {
		t.Fatal("unexpected wallet effect")
	}
}
