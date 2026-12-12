package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTelegramAPIAndPollingUseMockService(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/botSYNTHETIC_TOKEN/") {
			t.Errorf("token path missing: %s", r.URL.Path)
		}
		calls = append(calls, r.URL.Path)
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
	bot := telegramBot{api: api, offset: func(context.Context) (int64, error) { return offsetSaved, nil }, save: func(_ context.Context, v int64) error { offsetSaved = v; return nil }, handle: func(ctx context.Context, u telegramUpdate) error {
		handled++
		return api.sendText(ctx, u.Message.Chat.ID, "welcome", nil)
	}}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	bot.run(ctx)
	if handled != 1 || offsetSaved != 10 {
		t.Fatalf("handled=%d offset=%d", handled, offsetSaved)
	}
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
	if _, err := db.Exec(`CREATE TABLE shop_plans(id INTEGER PRIMARY KEY,name TEXT,quota_gb TEXT,validity_days INTEGER,price_mmk INTEGER,device_limit INTEGER,active INTEGER);`); err != nil {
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
