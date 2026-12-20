package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBotSettingsProtectedCredentials(t *testing.T) {
	_, shop, admin := monitoringFixture(t)
	ctx := context.Background()
	if err := migrateBotSettings(ctx, shop); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sec := securityStore{db: admin, key: ""}
	source, _ := copyFixture(t)
	raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Key string `json:"backup_key"`
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	sec.key = f.Key
	owner, err := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); err != nil {
		t.Fatal(err)
	}
	other, err := sec.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if err != nil {
		t.Fatal(err)
	}
	const candidate = "123456789:synthetic_test_credential_1234567890"
	var validations int
	opt := consoleBotOptions{interval: 15, quota: 10, validate: func(_ context.Context, token string) bool { validations++; return token == candidate }}
	mux := http.NewServeMux()
	const origin = "https://fixture.example.test"
	mountConsoleSystem(mux, sec, shop, origin, func() time.Time { return now }, "", opt)
	call := func(method, token, site string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/console/bot-settings", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", site)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if call("GET", other, origin, nil).Code != 403 || call("GET", "", origin, nil).Code != 401 {
		t.Fatal("owner access")
	}
	form := url.Values{"csrf": {csrfValue(owner)}, "token": {candidate}, "reminder_minutes": {"30"}, "low_quota_percent": {"15"}, "revision": {"0"}}
	if call("POST", owner, origin, form).Code != 403 || validations != 0 {
		t.Fatal("recent verification")
	}
	if _, err = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) SELECT account_id,?,? FROM admin_sessions WHERE token_hash=?", financeReauthEvent(owner), now.Unix(), hashText(owner)); err != nil {
		t.Fatal(err)
	}
	if call("POST", owner, "https://other.invalid", form).Code != 403 {
		t.Fatal("origin")
	}
	if call("POST", owner, origin, form).Code != 204 {
		t.Fatal("save")
	}
	var encrypted string
	if err = shop.QueryRow("SELECT token_enc FROM console_bot_settings").Scan(&encrypted); err != nil || strings.Contains(encrypted, candidate) {
		t.Fatal("encrypted storage")
	}
	got, err := loadBotSettings(ctx, shop, sec.key, "fallback", 15, 10)
	if err != nil || got.token != candidate || got.interval != 30 || got.quota != 15 || got.revision != 1 {
		t.Fatal("protected settings load")
	}
	if _, err = loadBotSettings(ctx, shop, "invalid", "fallback", 15, 10); err == nil {
		t.Fatal("invalid key accepted")
	}
	response := call("GET", owner, origin, nil)
	if response.Code != 200 || strings.Contains(response.Body.String(), candidate) || strings.Contains(response.Body.String(), encrypted) {
		t.Fatal("secret disclosure")
	}
	form.Set("revision", "1")
	form.Set("token", "123456789:invalid_test_credential_1234567890")
	if call("POST", owner, origin, form).Code != 400 {
		t.Fatal("invalid credential accepted")
	}
	got, err = loadBotSettings(ctx, shop, sec.key, "fallback", 15, 10)
	if err != nil || got.token != candidate || got.revision != 1 {
		t.Fatal("failed validation changed settings")
	}
	form.Set("token", "")
	form.Set("revision", "0")
	if call("POST", owner, origin, form).Code != 409 {
		t.Fatal("stale revision")
	}
	form.Set("revision", "1")
	if call("POST", owner, origin, form).Code != 204 {
		t.Fatal("settings-only update")
	}
	got, err = loadBotSettings(ctx, shop, sec.key, "fallback", 15, 10)
	if err != nil || got.token != candidate || got.revision != 2 {
		t.Fatal("blank token replaced credential")
	}
	var audit int
	if err = shop.QueryRow("SELECT count(*) FROM console_system_audit WHERE action='bot_settings_updated' AND target='telegram'").Scan(&audit); err != nil || audit != 2 {
		t.Fatal("audit")
	}
}

func TestBotSettingsMigrationAndEncryptedRestore(t *testing.T) {
	dir, shop, _ := monitoringFixture(t)
	ctx := context.Background()
	source, _ := copyFixture(t)
	raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Key string `json:"backup_key"`
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if err = migrateSystemSettings(ctx, shop); err != nil {
		t.Fatal(err)
	}
	old := systemTestArchive(t, dir, f.Key)
	interrupted := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		if _, e := c.ExecContext(ctx, botSettingsDDL); e != nil {
			return e
		}
		return errConflict
	})
	if interrupted != errConflict {
		t.Fatal(interrupted)
	}
	v, err := identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil || v.version != 26 {
		t.Fatal(v, err)
	}
	for i := 0; i < 2; i++ {
		if err = migrateBotSettings(ctx, shop); err != nil {
			t.Fatal(err)
		}
	}
	v, err = identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil || v.version != 27 {
		t.Fatal(v, err)
	}
	const token = "123456789:synthetic_test_credential_1234567890"
	enc, err := sealFernet(f.Key, []byte(botCredentialDomain+token), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = shop.Exec("INSERT INTO console_bot_settings VALUES(1,?,30,15,1,1)", enc); err != nil {
		t.Fatal(err)
	}
	current := systemTestArchive(t, dir, f.Key)
	for _, tc := range []struct {
		archive string
		present bool
	}{{current, true}, {old, false}} {
		if err = runJournaledRestore(ctx, dir, f.Key, tc.archive, filepath.Join(t.TempDir(), "before.enc"), nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		v, err = identifySchema(ctx, shop, "shop.sqlite3")
		if err != nil || v.version != 27 {
			t.Fatal(v, err)
		}
		settings, err := loadBotSettings(ctx, shop, f.Key, "", 15, 10)
		if err != nil {
			t.Fatal(err)
		}
		if tc.present && settings.token != token || !tc.present && settings.token != "" {
			t.Fatal("unexpected restored credential state")
		}
	}
}

func TestBotCredentialVerificationMock(t *testing.T) {
	for _, tc := range []struct {
		response string
		status   int
		want     bool
	}{
		{`{"ok":true,"result":{"id":123,"is_bot":true}}`, 200, true},
		{`{"ok":true,"result":{"id":123,"is_bot":false}}`, 200, false},
		{`{"ok":true,"result":{}}`, 200, false},
		{`{"ok":false}`, 401, false},
		{`invalid`, 200, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/getMe") {
				t.Error("unexpected method")
			}
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.response))
		}))
		api := newTelegramAPI("synthetic")
		api.base = server.URL
		got := verifyTelegramBot(context.Background(), api)
		server.Close()
		if got != tc.want {
			t.Fatal("unexpected verification outcome")
		}
	}
}
