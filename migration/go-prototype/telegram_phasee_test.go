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
	"sync/atomic"
	"testing"
	"time"
)

func TestLiveKeyUsageFormattingAndMiniAppButton(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	current := xuiClientSnapshot{Quota: 1 << 30, Expiry: now.Add(25 * time.Hour).UnixMilli(), Up: 1 << 28, Down: 1 << 28}
	saved := issuedClient{ID: "uuid-a", Email: "tg-customer", SubID: "sub-a"}
	current.ID, current.Email, current.SubID = "uuid-a", "tg-customer", "sub-a"
	current.InboundIDs = []int64{13}
	if !keyMatchesPanelClient(current, 8, 13, saved) || keyMatchesPanelClient(current, 8, 14, saved) {
		t.Fatal("panel key was not mapped to the exact owner, panel and inbound")
	}
	current.ID = "uuid-other"
	if keyMatchesPanelClient(current, 8, 13, saved) {
		t.Fatal("different XUI client identity was treated as owned")
	}
	current.ID = "uuid-a"
	usage := keyUsageFromSnapshot(current, now)
	if usage.Usage != "512.00 MB" && usage.Usage != "0.50 GB" {
		t.Fatalf("unexpected used display: %q", usage.Usage)
	}
	if !strings.Contains(usage.Quota, "0.50 GB") || usage.Days != "2" {
		t.Fatalf("remaining quota/days=%+v", usage)
	}
	current.Quota = 0
	current.Expiry = 0
	usage = keyUsageFromSnapshot(current, now)
	if usage.Quota != "Unlimited" || usage.Expiry != "Unlimited" || usage.Days != "Unlimited" {
		t.Fatalf("unlimited state=%+v", usage)
	}
	current.Quota = 1
	current.Expiry = now.Add(-time.Minute).UnixMilli()
	usage = keyUsageFromSnapshot(current, now)
	if usage.Days != "0" || usage.Expiry == "Unavailable" {
		t.Fatalf("expired state=%+v", usage)
	}
	encoded, err := json.Marshal(&telegramMarkup{Inline: [][]telegramButton{{{"Open Shop", ""}}}, WebAppURL: "https://mini.example.test/mini"})
	if err != nil || !strings.Contains(string(encoded), `"web_app":{"url":"https://mini.example.test/mini"}`) || strings.Contains(string(encoded), "callback_data") {
		t.Fatalf("Mini App button=%s err=%v", encoded, err)
	}
}

func TestTelegramLabelDefaultsPreserveCustomizationAndCallbackIDs(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := migrateTelegram(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE bot_message_templates SET body='Custom plans' WHERE template_key='button_buy'"); err != nil {
		t.Fatal(err)
	}
	if err := seedTelegramTemplateDefaults(ctx, db); err != nil {
		t.Fatal(err)
	}
	var label string
	if err := db.QueryRow("SELECT body FROM bot_message_templates WHERE template_key='button_buy'").Scan(&label); err != nil || label != "Custom plans" {
		t.Fatalf("custom label=%q err=%v", label, err)
	}
	if _, err := db.Exec("UPDATE bot_message_templates SET body='Order queue custom' WHERE template_key='admin_orders_prompt'"); err != nil {
		t.Fatal(err)
	}
	if err := seedTelegramTemplateDefaults(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT body FROM bot_message_templates WHERE template_key='admin_orders_prompt'").Scan(&label); err != nil || label != "Order queue custom" {
		t.Fatalf("custom message=%q err=%v", label, err)
	}
	if got := renderTelegramTemplate("admin_order_details", "Order #{order_id}", "Fallback Burmese message", map[string]string{"order_id": "2"}); got != "Fallback Burmese message" {
		t.Fatalf("invalid required-placeholder template was not replaced by fallback: %q", got)
	}
	receiptFallback := "{message}\nCustomer: {customer}\nPanel: {panel}\nQuota: {days}\nExpiry: {expiry}\nSubscription: {subscription}\nConfig: {config}"
	receiptValues := map[string]string{"message": "Done", "customer": "Example", "panel": "JP", "days": "30", "expiry": "2030-01-01", "subscription": "https://example.test/sub", "config": "vless://fixture"}
	wantReceipt := renderTelegramTemplate("free_key_receipt", receiptFallback, receiptFallback, receiptValues)
	if got := renderTelegramTemplate("free_key_receipt", "custom copy with no locked fields", receiptFallback, receiptValues); got != wantReceipt {
		t.Fatalf("free-key receipt missing its required detail fields was not replaced: got=%q want=%q", got, wantReceipt)
	}
	if err := db.QueryRow("SELECT body FROM bot_message_templates WHERE template_key='free_key_receipt'").Scan(&label); err != nil || !strings.Contains(label, "{config}") {
		t.Fatalf("required free-key receipt template was not seeded: %q err=%v", label, err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	bot := goTelegramBot{shop: db, admin: securityStore{db: admin}}
	if got := bot.orderStatusLabel(ctx, "awaiting_admin"); got != "စောင့်ဆိုင်းနေသည်" {
		t.Fatalf("order status leaked its internal state: %q", got)
	}
	if got := bot.broadcastStatusLabel(ctx, "queued"); got != "စောင့်ဆိုင်းနေသည်" {
		t.Fatalf("broadcast status leaked its internal state: %q", got)
	}
	markup := bot.keyboard(ctx, 900000001)
	if len(markup.Inline) == 0 || len(markup.Inline[0]) == 0 || markup.Inline[0][0].Text != "Custom plans" || markup.Inline[0][0].Data != "buy" {
		t.Fatalf("custom label changed callback binding: %#v", markup.Inline)
	}
}

func TestTelegramWalletInteractionPreviewConfirmReplayAndRevocation(t *testing.T) {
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
	ctx := context.Background()
	if err := migrateTelegram(ctx, shop); err != nil {
		t.Fatal(err)
	}
	const adminTelegramID = int64(987650901)
	var testAdminID int64
	if err := admin.QueryRow("SELECT id FROM admin_accounts WHERE role='admin' AND active=1 LIMIT 1").Scan(&testAdminID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=? WHERE id=?", adminTelegramID, testAdminID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("DELETE FROM admin_denied_permissions WHERE account_id=? AND permission='wallet'", testAdminID); err != nil {
		t.Fatal(err)
	}
	var callbackData string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var request struct {
				Markup struct {
					Inline [][]struct {
						Data string `json:"callback_data"`
					} `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			} else if len(request.Markup.Inline) > 0 && len(request.Markup.Inline[0]) > 0 {
				callbackData = request.Markup.Inline[0][0].Data
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":10}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	bot := goTelegramBot{shop: shop, admin: securityStore{db: admin}, api: api, now: time.Now}
	user := telegramUser{ID: adminTelegramID, FirstName: "Fixture Admin"}
	message := telegramMessage{From: &user, Text: "/wallet_adjust 41 275 test bonus"}
	message.Chat.ID, message.Chat.Type = adminTelegramID, "private"
	if err := bot.handleMessage(ctx, 50, message); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(callbackData, "admin-wallet-confirm:") {
		t.Fatalf("preview did not return the wallet confirmation callback: %q", callbackData)
	}
	before, err := walletBalance(ctx, shop, 41)
	if err != nil || before <= 0 {
		t.Fatalf("preview changed wallet: balance=%d err=%v", before, err)
	}
	callbackMessage := message
	callbackMessage.Text = ""
	query := telegramCallback{ID: "callback-synthetic-1", From: user, Data: callbackData, Message: &callbackMessage}
	var callbacks sync.WaitGroup
	callbackErrors := make(chan error, 2)
	for i := 0; i < 2; i++ {
		callbacks.Add(1)
		go func(update int64) {
			defer callbacks.Done()
			copyQuery := query
			copyQuery.ID = fmt.Sprintf("callback-synthetic-%d", update)
			callbackErrors <- bot.handleCallback(ctx, update, copyQuery)
		}(int64(51 + i))
	}
	callbacks.Wait()
	close(callbackErrors)
	for err := range callbackErrors {
		if err != nil {
			t.Fatal(err)
		}
	}
	after, err := walletBalance(ctx, shop, 41)
	var ledgerCount int
	if err := shop.QueryRow("SELECT count(*) FROM ledger WHERE user_id=41 AND admin_id=?", adminTelegramID).Scan(&ledgerCount); err != nil {
		t.Fatal(err)
	}
	if err != nil || after != before+275 || ledgerCount != 1 {
		t.Fatalf("callback replay duplicated or lost adjustment: balance=%d ledger=%d err=%v", after, ledgerCount, err)
	}
	query.ID = "callback-sequential-replay"
	if err := bot.handleCallback(ctx, 60, query); err != nil {
		t.Fatal(err)
	}
	if replayed, err := walletBalance(ctx, shop, 41); err != nil || replayed != after {
		t.Fatalf("sequential confirmation replay changed wallet: balance=%d err=%v", replayed, err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET active=0 WHERE telegram_id=?", adminTelegramID); err != nil {
		t.Fatal(err)
	}
	message.Text = "/wallet_adjust 41 1 after revocation"
	if err := bot.handleMessage(ctx, 53, message); err != nil {
		t.Fatal(err)
	}
	final, err := walletBalance(ctx, shop, 41)
	if err != nil || final != after {
		t.Fatalf("deactivated Admin performed wallet action: balance=%d err=%v", final, err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET active=1,telegram_id=NULL WHERE id=?", testAdminID); err != nil {
		t.Fatal(err)
	}
	message.Text = "/wallet_adjust 41 1 after unlink"
	if err := bot.handleMessage(ctx, 54, message); err != nil {
		t.Fatal(err)
	}
	final, err = walletBalance(ctx, shop, 41)
	if err != nil || final != after {
		t.Fatalf("unlinked Admin performed wallet action: balance=%d err=%v", final, err)
	}
}

func TestBroadcastDurabilityRateLimitMediaCancelAndRecovery(t *testing.T) {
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
	if err := migrateTelegram(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=901 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO users(id,name,created) VALUES(41,'A','fixture'),(42,'B','fixture') ON CONFLICT(id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendPhoto") {
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if payload["photo"] != "synthetic-photo" {
				t.Errorf("media not forwarded: %v", payload)
			}
		}
		if sent.Add(1) == 1 {
			w.WriteHeader(429)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"parameters":{"retry_after":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	bot := goTelegramBot{shop: shop, admin: securityStore{db: admin}, api: api, now: func() time.Time { return now }}
	flow := telegramTopupFlow{Token: "broadcast-rate-limit-test", Audience: "41,42", MediaKind: "photo", Name: "caption", FileID: "synthetic-photo"}
	if err := bot.createBroadcast(ctx, 901, flow, now); err != nil {
		t.Fatal(err)
	}
	if err := bot.deliverBroadcastBatch(ctx, now); err != nil {
		t.Fatal(err)
	}
	var pending, sentCount int
	if err := shop.QueryRow("SELECT sum(state='pending'),sum(state='sent') FROM go_telegram_broadcast_recipients WHERE broadcast_id=?", flow.Token).Scan(&pending, &sentCount); err != nil || pending != 1 || sentCount != 1 {
		t.Fatalf("rate-limit states pending=%d sent=%d err=%v", pending, sentCount, err)
	}
	if err := bot.deliverBroadcastBatch(ctx, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM go_telegram_broadcast_recipients WHERE broadcast_id=? AND state='sent'", flow.Token).Scan(&sentCount); err != nil || sentCount != 2 {
		t.Fatalf("retry did not deliver: sent=%d err=%v", sentCount, err)
	}
	var status string
	if err := shop.QueryRow("SELECT status FROM go_telegram_broadcasts WHERE id=?", flow.Token).Scan(&status); err != nil || status != "completed" {
		t.Fatalf("job status=%q err=%v", status, err)
	}
	cancelFlow := telegramTopupFlow{Token: "broadcast-cancel-test", Audience: "41,42", MediaKind: "text", Name: "queued"}
	if err := bot.createBroadcast(ctx, 901, cancelFlow, now); err != nil {
		t.Fatal(err)
	}
	if err := bot.cancelBroadcast(ctx, 901, cancelFlow.Token); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM go_telegram_broadcast_recipients WHERE broadcast_id=? AND state='cancelled'", cancelFlow.Token).Scan(&pending); err != nil || pending != 2 {
		t.Fatalf("cancelled recipients=%d err=%v", pending, err)
	}
	crashFlow := telegramTopupFlow{Token: "broadcast-restart-test", Audience: "41", MediaKind: "text", Name: "pending"}
	if err := bot.createBroadcast(ctx, 901, crashFlow, now); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec("UPDATE go_telegram_broadcast_recipients SET state='sending' WHERE broadcast_id=?", crashFlow.Token); err != nil {
		t.Fatal(err)
	}
	if err := bot.recoverBroadcasts(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT state FROM go_telegram_broadcast_recipients WHERE broadcast_id=?", crashFlow.Token).Scan(&status); err != nil || status != "unconfirmed" {
		t.Fatalf("crash recovery state=%q err=%v", status, err)
	}
	before := sent.Load()
	if err := bot.deliverBroadcastBatch(ctx, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if sent.Load() != before {
		t.Fatal("unconfirmed recipient was resent after restart")
	}
}

func TestCustomerGateMaintenancePauseAndSpamWindow(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(2)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx := context.Background()
	if err := migrateTelegram(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=901 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO users(id,name,created) VALUES(41,'Customer','fixture') ON CONFLICT(id) DO UPDATE SET name=excluded.name;INSERT INTO settings(key,value) VALUES('maintenance_mode','1') ON CONFLICT(key) DO UPDATE SET value=excluded.value`); err != nil {
		t.Fatal(err)
	}
	var methods int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods++
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	bot := goTelegramBot{shop: shop, admin: securityStore{db: admin}, api: api, now: func() time.Time { return now }}
	blocked, err := bot.customerGate(ctx, 41, 41, false)
	if err != nil || !blocked || methods != 1 {
		t.Fatalf("maintenance blocked=%t messages=%d err=%v", blocked, methods, err)
	}
	blocked, err = bot.customerGate(ctx, 901, 901, false)
	if err != nil || blocked {
		t.Fatalf("Admin was blocked during maintenance: %t %v", blocked, err)
	}
	if _, err := shop.Exec("UPDATE settings SET value='0' WHERE key='maintenance_mode'"); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec("UPDATE users SET blocked_until=? WHERE id=41", now.Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	blocked, err = bot.customerGate(ctx, 41, 41, false)
	if err != nil || !blocked {
		t.Fatalf("manual customer pause blocked=%t err=%v", blocked, err)
	}
	if _, err := shop.Exec("UPDATE users SET blocked_until=NULL WHERE id=41"); err != nil {
		t.Fatal(err)
	}
	customerGateMu.Lock()
	delete(customerMessageWindows, 41)
	delete(customerGateNotices, 41)
	customerGateMu.Unlock()
	for i := 0; i < 8; i++ {
		blocked, err = bot.customerGate(ctx, 41, 41, true)
		if err != nil || blocked {
			t.Fatalf("message %d blocked=%t err=%v", i+1, blocked, err)
		}
	}
	blocked, err = bot.customerGate(ctx, 41, 41, true)
	if err != nil || !blocked {
		t.Fatalf("spam threshold did not pause customer: %t %v", blocked, err)
	}
	var until sql.NullString
	if err := shop.QueryRow("SELECT blocked_until FROM users WHERE id=41").Scan(&until); err != nil || !until.Valid {
		t.Fatalf("spam pause was not persisted: %v %v", until, err)
	}
}

func TestReminderOutboxDeduplicatesAndHonorsMaintenanceAndPause(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	ctx := context.Background()
	if err := migrateTelegram(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO users(id,name,created) VALUES(987654321,'Customer','fixture') ON CONFLICT(id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO settings(key,value) VALUES('maintenance_mode','0') ON CONFLICT(key) DO UPDATE SET value='0'"); err != nil {
		t.Fatal(err)
	}
	bot := goTelegramBot{shop: db, now: time.Now}
	key := reminderKey{Kind: "o", ID: 7, Customer: 987654321, Plan: "Plan"}
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	allowed, allowErr := customerHTTPAllowed(ctx, db, key.Customer, now)
	if !allowed || allowErr != nil {
		t.Fatalf("customer gate: allowed=%v err=%v", allowed, allowErr)
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := bot.queueReminder(ctx, key, "low_quota", "Low data", now, 24*time.Hour); err != nil {
				allowed, gateErr := customerHTTPAllowed(ctx, db, key.Customer, now)
				t.Errorf("queue reminder: %v; customer gate allowed=%v err=%v", err, allowed, gateErr)
			}
		}()
	}
	wg.Wait()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE kind='telegram_customer:reminder'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("initial notice count=%d err=%v", count, err)
	}
	if err := bot.queueReminder(ctx, key, "low_quota", "Low data", now.Add(23*time.Hour), 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE kind='telegram_customer:reminder'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("cooldown notice count=%d err=%v", count, err)
	}
	if err := bot.queueReminder(ctx, key, "low_quota", "Low data", now.Add(25*time.Hour), 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE kind='telegram_customer:reminder'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("next-day notice count=%d err=%v", count, err)
	}
	if _, err := db.Exec("INSERT INTO settings(key,value) VALUES('maintenance_mode','1') ON CONFLICT(key) DO UPDATE SET value='1'"); err != nil {
		t.Fatal(err)
	}
	if err := bot.queueReminder(ctx, key, "expired", "Expired", now.Add(26*time.Hour), 0); err == nil {
		t.Fatal("maintenance did not suppress a reminder")
	}
	if _, err := db.Exec("INSERT INTO settings(key,value) VALUES('maintenance_mode','0') ON CONFLICT(key) DO UPDATE SET value='0';UPDATE users SET blocked_until=? WHERE id=987654321", now.Add(2*time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := bot.queueReminder(ctx, key, "expired", "Expired", now.Add(time.Hour), 0); err == nil {
		t.Fatal("paused customer received reminder")
	}
}

func TestTelegramSupportReplyTextAndMediaAreStoredIdempotently(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(3)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx := context.Background()
	if err := migrateTelegram(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=901 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO users(id,name,created) VALUES(41,'Customer','fixture') ON CONFLICT(id) DO UPDATE SET name=excluded.name;INSERT INTO support_conversations(customer_id,created_at,last_message_id,last_incoming_id) VALUES(41,'fixture',1,1) ON CONFLICT(customer_id) DO UPDATE SET last_message_id=1,last_incoming_id=1;INSERT INTO support_messages(customer_id,direction,kind,body,telegram_message_id,created_at,delivery) VALUES(41,'incoming','text','Question',987654,'fixture','received')`); err != nil {
		t.Fatal(err)
	}
	var methods, targets []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.URL.Path)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		targets = append(targets, fmt.Sprint(body["chat_id"]))
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	bot := goTelegramBot{shop: shop, admin: securityStore{db: admin}, api: api, now: time.Now}
	adminChat := int64(901)
	if err := bot.replySupportCommand(ctx, adminChat, adminChat, 101, "/reply 41 Text answer"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := shop.QueryRow("SELECT count(*) FROM support_messages WHERE direction='outgoing' AND customer_id=41 AND body='Text answer' AND delivery='sent'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("text reply count=%d err=%v", count, err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM support_events WHERE customer_id=41 AND action='reply_sent' AND actor_id=1").Scan(&count); err != nil || count != 1 {
		t.Fatalf("reply audit=%d err=%v", count, err)
	}
	if err := bot.replySupportCommand(ctx, adminChat, adminChat, 102, "/reply 41"); err != nil {
		t.Fatal(err)
	}
	m := telegramMessage{From: &telegramUser{ID: 901}, Text: "caption", Photo: []telegramFile{{ID: "synthetic-file", Size: 20}}, Chat: struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	}{ID: 901, Type: "private"}}
	if consumed, err := bot.handleCustomerFlow(ctx, 103, m); err != nil || !consumed {
		t.Fatalf("media reply consumed=%t err=%v", consumed, err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM support_messages WHERE direction='outgoing' AND kind='photo' AND telegram_file_id='synthetic-file' AND delivery='sent'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("photo reply count=%d err=%v", count, err)
	}
	photoSent := false
	for i, method := range methods {
		if method == "/botSYNTHETIC_TOKEN/sendPhoto" && targets[i] == "41" {
			photoSent = true
		}
	}
	if len(methods) < 4 || methods[0] != "/botSYNTHETIC_TOKEN/sendMessage" || targets[0] != "41" || !photoSent {
		t.Fatalf("support delivery calls=%v targets=%v", methods, targets)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET active=0 WHERE telegram_id=901"); err != nil {
		t.Fatal(err)
	}
	if err := bot.replySupportCommand(ctx, adminChat, adminChat, 104, "/reply 41 must not send"); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM support_messages WHERE body='must not send'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("revoked Admin reply was stored/sent: %d err=%v", count, err)
	}
}
