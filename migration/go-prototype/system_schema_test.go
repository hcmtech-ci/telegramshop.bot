package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSystemSchemaAtomic(t *testing.T) {
	_, db, _ := monitoringFixture(t)
	ctx := context.Background()
	if e := migrateConsoleHistory(ctx, db); e != nil {
		t.Fatal(e)
	}
	stopped := errors.New("synthetic interruption")
	e := financeTransaction(ctx, db, func(c *sql.Conn) error {
		if _, e := c.ExecContext(ctx, systemSettingsDDL); e != nil {
			return e
		}
		return stopped
	})
	if !errors.Is(e, stopped) {
		t.Fatal(e)
	}
	v, e := identifySchema(ctx, db, "shop.sqlite3")
	if e != nil || v.version != 25 {
		t.Fatal(v, e)
	}
	for i := 0; i < 2; i++ {
		if e = migrateSystemSettings(ctx, db); e != nil {
			t.Fatal(e)
		}
	}
	v, e = identifySchema(ctx, db, "shop.sqlite3")
	if e != nil || v.version != 26 {
		t.Fatal(v, e)
	}
	if _, e = db.Exec("UPDATE console_system_settings SET timezone='Asia/Yangon' WHERE id=1"); e != nil {
		t.Fatal(e)
	}
	if e = migrateSystemSettings(ctx, db); e != nil {
		t.Fatal(e)
	}
	var zone string
	if e = db.QueryRow("SELECT timezone FROM console_system_settings WHERE id=1").Scan(&zone); e != nil || zone != "Asia/Yangon" {
		t.Fatal(zone, e)
	}
}

// Construct encrypted synthetic archives without changing production activation semantics.
func systemTestArchive(t *testing.T, dir, key string) string {
	t.Helper()
	ctx := context.Background()
	pair, e := registeredPair(ctx, dir, true)
	if e != nil {
		t.Fatal(e)
	}
	m := backupMetadata{Format: 1, Kind: "pre-restore", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Databases: map[string]struct{ Schema, SHA256 string }{}}
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, name := range databaseNames {
		snapshot := filepath.Join(t.TempDir(), name)
		db, e := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "ro"))
		if e != nil {
			t.Fatal(e)
		}
		_, e = db.ExecContext(ctx, "VACUUM INTO ?", snapshot)
		db.Close()
		if e != nil {
			t.Fatal(e)
		}
		raw, e := os.ReadFile(snapshot)
		if e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(raw)
		m.Databases[name] = struct{ Schema, SHA256 string }{pair[name].fingerprint, hex.EncodeToString(sum[:])}
		w, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write(raw); e != nil {
			t.Fatal(e)
		}
	}
	w, e := z.Create("manifest.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.NewEncoder(w).Encode(m); e != nil {
		t.Fatal(e)
	}
	if e = z.Close(); e != nil {
		t.Fatal(e)
	}
	token, e := sealFernet(key, data.Bytes(), time.Now())
	if e != nil {
		t.Fatal(e)
	}
	return token
}

func TestSystemEncryptedCompatibility(t *testing.T) {
	dir, db, _ := monitoringFixture(t)
	ctx := context.Background()
	source, _ := copyFixture(t)
	raw, e := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		Key string `json:"backup_key"`
	}
	if json.Unmarshal(raw, &f) != nil {
		t.Fatal("fixture metadata")
	}
	if e = migrateConsoleHistory(ctx, db); e != nil {
		t.Fatal(e)
	}
	old := systemTestArchive(t, dir, f.Key)
	if e = migrateSystemSettings(ctx, db); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO console_account_profiles(account_id,display_name,updated_at) VALUES(1,'Synthetic profile',1); UPDATE console_system_settings SET timezone='Asia/Yangon'"); e != nil {
		t.Fatal(e)
	}
	current := systemTestArchive(t, dir, f.Key)
	target, e := registeredPair(ctx, dir, true)
	if e != nil {
		t.Fatal(e)
	}
	for _, token := range []string{old, current} {
		stage := t.TempDir()
		from, e := stageRegisteredBackup(ctx, stage, f.Key, token, nil)
		if e != nil {
			t.Fatal(e)
		}
		if e = advanceStagedPair(ctx, stage, from, target); e != nil {
			t.Fatal(e)
		}
		restored, e := sql.Open("sqlite", sqliteURI(filepath.Join(stage, "shop.sqlite3"), "ro"))
		if e != nil {
			t.Fatal(e)
		}
		var count int
		e = restored.QueryRow("SELECT count(*) FROM console_account_profiles WHERE display_name='Synthetic profile'").Scan(&count)
		restored.Close()
		want := 0
		if token == current {
			want = 1
		}
		if e != nil || count != want {
			t.Fatal(count, want, e)
		}
	}
}

func TestSystemConsolePermissions(t *testing.T) {
	dir, shop, admin := monitoringFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if e := migrateSystemSettings(ctx, shop); e != nil {
		t.Fatal(e)
	}
	if _, e := admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); e != nil {
		t.Fatal(e)
	}
	sec := securityStore{db: admin}
	owner, e := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if e != nil {
		t.Fatal(e)
	}
	other, e := sec.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if e != nil {
		t.Fatal(e)
	}
	for _, token := range []string{owner, other} {
		if _, e = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) SELECT account_id,?,? FROM admin_sessions WHERE token_hash=?", financeReauthEvent(token), now.Unix(), hashText(token)); e != nil {
			t.Fatal(e)
		}
	}
	mux := http.NewServeMux()
	const origin = "https://fixture.example.test"
	mountConsoleSystem(mux, sec, shop, origin, func() time.Time { return now }, "")
	call := func(method, path, token, site string, form url.Values) *httptest.ResponseRecorder {
		if form == nil {
			form = url.Values{}
		}
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", site)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		token string
		want  int
	}{{"", 401}, {other, 403}, {owner, 200}} {
		w := call("GET", "/api/console/system-settings", tc.token, origin, nil)
		if w.Code != tc.want {
			t.Fatal(w.Code, tc.want)
		}
	}
	var pic bytes.Buffer
	if e = png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 8, 8))); e != nil {
		t.Fatal(e)
	}
	form := url.Values{"csrf": {csrfValue(owner)}, "display_name": {"Synthetic Owner"}, "avatar_mode": {"replace"}, "avatar": {base64.StdEncoding.EncodeToString(pic.Bytes())}}
	if w := call("POST", "/api/console/profile", owner, "https://other.invalid", form); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/api/console/profile", owner, origin, form); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	form.Set("avatar", base64.StdEncoding.EncodeToString([]byte("<svg></svg>")))
	if w := call("POST", "/api/console/profile", owner, origin, form); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := call("GET", "/api/console/profile/avatar", other, origin, nil); w.Code != 404 {
		t.Fatal("cross-account avatar", w.Code)
	}
	if w := call("GET", "/api/console/profile/avatar", owner, origin, nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/api/console/system-settings", other, origin, url.Values{"csrf": {csrfValue(other)}, "timezone": {"UTC"}, "backup_schedule": {"manual"}, "backup_retention": {"30"}}); w.Code != 403 {
		t.Fatal(w.Code)
	}
	settings := url.Values{"csrf": {csrfValue(owner)}, "timezone": {"Asia/Yangon"}}
	if w := call("POST", "/api/console/system-settings", owner, origin, settings); w.Code != 204 {
		t.Fatal("timezone", w.Code)
	}
	settings.Set("backup_retention", "30")
	if w := call("POST", "/api/console/system-settings", owner, origin, settings); w.Code != 400 {
		t.Fatal("backup policy must not be changed", w.Code)
	}
	create := url.Values{"csrf": {csrfValue(owner)}, "username": {"synthetic-new-admin"}, "password": {"synthetic-test-password-123"}}
	if w := call("POST", "/api/console/admins", other, origin, url.Values{"csrf": {csrfValue(other)}, "username": {"synthetic-new-admin"}, "password": {"synthetic-test-password-123"}}); w.Code != 403 {
		t.Fatal("admin creation permission", w.Code)
	}
	if w := call("POST", "/api/console/admins", owner, origin, create); w.Code != 204 {
		t.Fatal("owner creation", w.Code)
	}
	var otherID int64
	if e = admin.QueryRow("SELECT id FROM admin_accounts WHERE username='fixture-admin'").Scan(&otherID); e != nil {
		t.Fatal(e)
	}
	update := url.Values{"csrf": {csrfValue(owner)}, "username": {"fixture-admin"}, "active": {"0"}}
	if w := call("POST", "/api/console/admins/"+strconv.FormatInt(otherID, 10), owner, origin, update); w.Code != 204 {
		t.Fatal("deactivate", w.Code)
	}
	if w := call("GET", "/api/console/profile", other, origin, nil); w.Code != 403 && w.Code != 401 {
		t.Fatal("revoked session", w.Code)
	}
	source, _ := copyFixture(t)
	raw, e := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Key string `json:"backup_key"`
	}
	if json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("fixture")
	}
	backupDir := t.TempDir()
	if e = os.WriteFile(filepath.Join(backupDir, "backup-interval-1.backup.enc"), []byte(systemTestArchive(t, dir, fixture.Key)), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("BACKUP_DIR", backupDir)
	t.Setenv("BACKUP_ENCRYPTION_KEY", fixture.Key)
	ref := hashText("backup-interval-1.backup.enc")
	if w := call("GET", "/api/console/backups", other, origin, nil); w.Code != 403 {
		t.Fatal("backup permissions", w.Code)
	}
	if w := call("POST", "/api/console/backups/verify", owner, origin, url.Values{"csrf": {csrfValue(owner)}, "reference": {ref}}); w.Code != 200 {
		t.Fatal("backup verification", w.Code)
	}
	if w := call("POST", "/api/console/backups/verify", owner, origin, url.Values{"csrf": {"invalid"}, "reference": {ref}}); w.Code != 403 {
		t.Fatal("backup csrf", w.Code)
	}
	if !validConsoleTemplate("welcome", "{shop_name} {customer_name} {balance}") || validConsoleTemplate("welcome", "{shop_name} {unknown}") {
		t.Fatal("placeholder validation")
	}
}

func TestSystemSettingsJournaledRestore(t *testing.T) {
	dir, db, admin := monitoringFixture(t)
	ctx := context.Background()
	source, _ := copyFixture(t)
	raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Key string `json:"backup_key"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if err = migrateConsoleHistory(ctx, db); err != nil {
		t.Fatal(err)
	}
	historical := systemTestArchive(t, dir, fixture.Key)
	if err = migrateSystemSettings(ctx, db); err != nil {
		t.Fatal(err)
	}
	var ownerID int64
	if err = admin.QueryRow("SELECT id FROM admin_accounts WHERE role='owner'").Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO console_account_profiles(account_id,display_name,updated_at) VALUES(?, 'Archived owner',1); UPDATE console_system_settings SET timezone='Asia/Yangon'", ownerID); err != nil {
		t.Fatal(err)
	}
	current := systemTestArchive(t, dir, fixture.Key)
	if _, err = db.Exec("UPDATE console_account_profiles SET display_name='Local owner' WHERE account_id=?", ownerID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ token, zone string }{{current, "Asia/Yangon"}, {historical, "UTC"}} {
		if err = runJournaledRestore(ctx, dir, fixture.Key, tc.token, filepath.Join(t.TempDir(), "before.enc"), nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		v, err := identifySchema(ctx, db, "shop.sqlite3")
		if err != nil || v.version != 26 {
			t.Fatal(v, err)
		}
		var name, zone string
		if err = db.QueryRow("SELECT display_name FROM console_account_profiles WHERE account_id=?", ownerID).Scan(&name); err != nil || name != "Local owner" {
			t.Fatal(name, err)
		}
		if err = db.QueryRow("SELECT timezone FROM console_system_settings WHERE id=1").Scan(&zone); err != nil || zone != tc.zone {
			t.Fatal(zone, err)
		}
	}
}

func TestSystemBackupDeliveryIsolation(t *testing.T) {
	_, _, admin := monitoringFixture(t)
	var ownerID int64
	if err := admin.QueryRow("SELECT id FROM admin_accounts WHERE role='owner'").Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=123456 WHERE id=?", ownerID); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "delivery-state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("CREATE TABLE deliveries(owner_id INTEGER,kind TEXT,slot INTEGER,message_id INTEGER,bucket INTEGER,filename TEXT); INSERT INTO deliveries VALUES(123456,'interval',0,1,10,'synthetic'),(999999,'daily',0,2,20,'synthetic')")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	result := consoleBackupDelivery(context.Background(), dir, admin, ownerID)
	receipts, ok := result["last_recorded"].(map[string]int64)
	if !ok || len(receipts) != 1 || receipts["interval"] != 9000 {
		t.Fatal("unexpected receipt scope", result["state"])
	}
	if got := consoleBackupDelivery(context.Background(), dir, admin, -1); got["state"] != "unavailable" {
		t.Fatal("unauthorized receipt access")
	}
}

func TestSystemAvatarBounds(t *testing.T) {
	for _, size := range []int{8, 4097} {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, size, 8))); err != nil {
			t.Fatal(err)
		}
		out, err := normalizeAvatar(base64.StdEncoding.EncodeToString(buf.Bytes()))
		if size == 8 {
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(out))
			if err != nil || cfg.Width != 512 || cfg.Height != 512 {
				t.Fatal("unexpected normalized dimensions", err)
			}
		} else if err == nil {
			t.Fatal("oversized dimensions accepted")
		}
	}
	for _, value := range []string{"invalid-base64!", base64.StdEncoding.EncodeToString([]byte("<svg/>")), strings.Repeat("A", 1400001)} {
		if _, err := normalizeAvatar(value); err == nil {
			t.Fatal("invalid avatar accepted")
		}
	}
}

func TestSystemWebSupportReply(t *testing.T) {
	_, shop, admin := monitoringFixture(t)
	ctx := context.Background()
	if err := migrateSystemSettings(ctx, shop); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sec := securityStore{db: admin}
	owner, err := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) SELECT account_id,?,? FROM admin_sessions WHERE token_hash=?", financeReauthEvent(owner), now.Unix(), hashText(owner)); err != nil {
		t.Fatal(err)
	}
	if _, err = shop.Exec("INSERT INTO users(id,name,created) VALUES(424242,'Synthetic customer','fixture'); INSERT INTO support_conversations(customer_id,created_at,last_message_id,last_incoming_id) VALUES(424242,'fixture',1,1)"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var fail atomic.Bool
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail.Load() {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer remote.Close()
	api := newTelegramAPI("synthetic")
	api.base = remote.URL
	mux := http.NewServeMux()
	const origin = "https://fixture.example.test"
	mountConsoleSystem(mux, sec, shop, origin, func() time.Time { return now }, "synthetic", consoleBotOptions{api: api})
	call := func(token, site string, form url.Values) int {
		req := httptest.NewRequest("POST", "/api/console/support/424242/reply", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", site)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	if _, err = admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); err != nil {
		t.Fatal(err)
	}
	other, err := sec.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'support' FROM admin_accounts WHERE username='fixture-admin'"); err != nil {
		t.Fatal(err)
	}
	if call(other, origin, url.Values{"csrf": {csrfValue(other)}, "body": {"Synthetic reply"}, "request_id": {"00000000-0000-4000-8000-000000000001"}}) != 403 {
		t.Fatal("revoked support permission")
	}
	if call(owner, origin, url.Values{"csrf": {"invalid"}, "body": {"Synthetic reply"}, "request_id": {"00000000-0000-4000-8000-000000000001"}}) != 403 {
		t.Fatal("csrf")
	}
	form := url.Values{"csrf": {csrfValue(owner)}, "body": {"Synthetic reply"}, "request_id": {"00000000-0000-4000-8000-000000000001"}}
	if call("", origin, form) != 401 || call(owner, "https://other.invalid", form) != 403 {
		t.Fatal("access protection")
	}
	form.Set("attachment", "untrusted")
	if call(owner, origin, form) != 400 {
		t.Fatal("untrusted attachment accepted")
	}
	form.Del("attachment")
	if call(owner, origin, form) != 200 || calls.Load() != 1 {
		t.Fatal("send failed")
	}
	if call(owner, origin, form) != 409 || calls.Load() != 1 {
		t.Fatal("duplicate send")
	}
	fail.Store(true)
	form.Set("request_id", "00000000-0000-4000-8000-000000000002")
	if call(owner, origin, form) != 200 || calls.Load() != 2 {
		t.Fatal("ambiguous send")
	}
	if call(owner, origin, form) != 409 || calls.Load() != 2 {
		t.Fatal("ambiguous resend")
	}
	form.Set("request_id", "00000000-0000-4000-8000-000000000003")
	if call(owner, origin, form) != 409 || calls.Load() != 2 {
		t.Fatal("identical uncertain reply was resent")
	}
	var sent, uncertain, events int
	if err = shop.QueryRow("SELECT (SELECT count(*) FROM support_messages WHERE delivery='sent'),(SELECT count(*) FROM support_messages WHERE delivery='unconfirmed'),(SELECT count(*) FROM support_events)").Scan(&sent, &uncertain, &events); err != nil || sent != 1 || uncertain != 1 || events != 2 {
		t.Fatal(sent, uncertain, events, err)
	}
}
