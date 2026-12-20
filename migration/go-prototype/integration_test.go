package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func copyFixture(t *testing.T) (string, string) {
	t.Helper()
	source := os.Getenv("SHOP_PHASE_B_DIR")
	if source == "" {
		t.Skip("generate the Python schema fixture")
	}
	dest := t.TempDir()
	for _, name := range databaseNames {
		data, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dest, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// The synthetic fixture explicitly permits password-only admin sessions
	// where tests remove the enrolled factor. Missing policy remains fail-closed.
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dest, "admin.sqlite3"), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO admin_security_policy(id,require_admin_totp) VALUES(1,0) ON CONFLICT(id) DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	return source, dest
}

func restoreFixtureFromPythonArchive(t *testing.T, source, dest string) {
	t.Helper()
	var fixture struct {
		Key       string            `json:"key"`
		BackupKey string            `json:"backup_key"`
		Schemas   map[string]string `json:"schemas"`
	}
	metadata, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(metadata, &fixture) != nil || fixture.BackupKey == "" || len(fixture.Schemas) != 2 {
		t.Fatal("synthetic backup fixture metadata unavailable")
	}
	archive, err := os.ReadFile(filepath.Join(source, "backup.enc"))
	if err != nil {
		t.Fatal("synthetic backup fixture unavailable")
	}
	for _, name := range databaseNames {
		if err := os.Remove(filepath.Join(dest, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := readBackup(fixture.BackupKey, string(archive), fixture.Schemas, dest, nil); err != nil {
		t.Fatal("could not restore clean synthetic fixture", err)
	}
}
func TestHTTPAuthentication(t *testing.T) {
	_, dir := copyFixture(t)
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	const origin = "https://admin.example.test"
	store := securityStore{db, ""}
	var recipient int64
	if err := db.QueryRow("SELECT telegram_id FROM admin_accounts WHERE role='owner'").Scan(&recipient); err != nil || recipient == 0 {
		t.Fatal("fixture missing alert recipient", err)
	}
	for i := 0; i < 4; i++ {
		if _, err := store.failedVerification(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}
	var delivered []int64
	api := applicationRouter(store, appConfig{origin: origin}, func() time.Time { return now }, func(_ context.Context, id int64) error {
		delivered = append(delivered, id)
		return nil
	})
	call := func(method, path, from string, fields url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(fields.Encode()))
		req.Header.Set("Origin", from)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		api.ServeHTTP(out, req)
		return out
	}
	if call("GET", "/api/owner", origin, nil, nil).Code != 401 {
		t.Fatal("unauthenticated API")
	}
	values := url.Values{"username": {"fixture-owner"}, "password": {"fixture-only-owner"}}
	if call("POST", "/login", "https://untrusted.test", values, nil).Code != 403 {
		t.Fatal("cross-origin login")
	}
	bad := url.Values{"username": {"fixture-owner"}, "password": {"wrong-fixture-password"}}
	for i := 0; i < 2; i++ {
		if call("POST", "/login", origin, bad, nil).Code != 401 {
			t.Fatal("incorrect password was accepted")
		}
	}
	if len(delivered) != 1 || delivered[0] != recipient {
		t.Fatal("expected a single alert to the Owner during cooldown")
	}
	response := call("POST", "/login", origin, values, nil)
	if response.Code != 204 || len(response.Result().Cookies()) != 1 {
		t.Fatalf("login failed: %d", response.Code)
	}
	cookie := response.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("insecure cookie")
	}
	if call("GET", "/api/owner", origin, nil, cookie).Code != 200 {
		t.Fatal("owner denied")
	}
	if call("POST", "/logout", origin, nil, cookie).Code != 403 {
		t.Fatal("CSRF bypass")
	}
	mac := hmac.New(sha256.New, []byte(cookie.Value))
	mac.Write([]byte("shop-settings-write-v1"))
	fields := url.Values{"csrf": {hex.EncodeToString(mac.Sum(nil))}}
	second := call("POST", "/login", origin, values, nil).Result().Cookies()[0]
	list := call("GET", "/api/sessions", origin, nil, cookie)
	var sessions []sessionSummary
	if list.Code != 200 || json.Unmarshal(list.Body.Bytes(), &sessions) != nil || len(sessions) != 2 {
		t.Fatal("expected two sessions")
	}
	for _, session := range sessions {
		if !session.Current {
			fields.Set("session", session.Reference)
		}
	}
	if call("POST", "/api/sessions/revoke", origin, fields, cookie).Code != 204 || call("GET", "/api/owner", origin, nil, second).Code != 401 {
		t.Fatal("individual session survived revocation")
	}
	third := call("POST", "/login", origin, values, nil).Result().Cookies()[0]
	if call("POST", "/api/sessions/revoke-others", origin, fields, cookie).Code != 204 || call("GET", "/api/owner", origin, nil, third).Code != 401 || call("GET", "/api/owner", origin, nil, cookie).Code != 200 {
		t.Fatal("bulk revocation did not keep only the current session")
	}
	if call("POST", "/logout", origin, fields, cookie).Code != 204 || call("GET", "/api/owner", origin, nil, cookie).Code != 401 {
		t.Fatal("session survived logout")
	}
}

func TestGoRestoreActivationAndRollback(t *testing.T) {
	source, dir := copyFixture(t)
	var f struct {
		BackupKey string `json:"backup_key"`
		Schemas   map[string]string
	}
	data, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(data, &f) != nil {
		t.Fatal("fixture metadata")
	}
	encrypted, err := os.ReadFile(filepath.Join(source, "backup.enc"))
	if err != nil {
		t.Fatal(err)
	}
	change, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := change.Exec("UPDATE users SET balance=123 WHERE id=41"); err != nil {
		t.Fatal(err)
	}
	change.Close()
	balance := func() int {
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "ro"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var value int
		if err := db.QueryRow("SELECT balance FROM users WHERE id=41").Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	ctx := context.Background()
	injected := errors.New("injected interruption before commit")
	if err := restoreFixture(ctx, dir, f.BackupKey, string(encrypted), f.Schemas, func() error { return injected }); !errors.Is(err, injected) {
		t.Fatalf("expected injected failure: %v", err)
	}
	if balance() != 123 {
		t.Fatal("interrupted restore altered data")
	}
	child := exec.Command(os.Args[0], "-test.run=^TestRestoreCrashChild$")
	child.Env = append(os.Environ(), "SHOP_RESTORE_TEST_TARGET="+dir)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Process.Kill()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "between-databases")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("restore child did not get to the interruption point")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil {
		t.Fatal("restore child unexpectedly exited successfully")
	}
	if checkRestoreState(dir) == nil {
		t.Fatal("startup did not reject the interrupted restore marker")
	}
	// SQLite may need write access to roll back a hot journal on first open.
	recovered, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	var recoveredBalance int
	err = recovered.QueryRow("SELECT balance FROM users WHERE id=41").Scan(&recoveredBalance)
	recovered.Close()
	if err != nil || recoveredBalance != 123 {
		t.Fatalf("recovery after process termination failed: %v", err)
	}
	if err := finishRestoreActivation(dir); err != nil || checkRestoreState(dir) != nil {
		t.Fatal("the verified rollback could not clear the restore marker", err)
	}
	rollbackArchive := filepath.Join(t.TempDir(), "pre-restore.enc")
	if err := restorePairWithBackup(ctx, dir, f.BackupKey, string(encrypted), f.Schemas, func() error {
		return writePreRestore(ctx, dir, rollbackArchive, f.BackupKey, f.Schemas)
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	rollbackToken, err := os.ReadFile(rollbackArchive)
	if err != nil {
		t.Fatal(err)
	}
	stage := t.TempDir()
	if err := inspectBackup(f.BackupKey, string(rollbackToken), f.Schemas, stage); err != nil {
		t.Fatal(err)
	}
	preRestoreDB, err := sql.Open("sqlite", sqliteURI(filepath.Join(stage, "shop.sqlite3"), "ro"))
	if err != nil {
		t.Fatal(err)
	}
	var previousBalance int
	err = preRestoreDB.QueryRow("SELECT balance FROM users WHERE id=41").Scan(&previousBalance)
	preRestoreDB.Close()
	if err != nil || previousBalance != 123 {
		t.Fatal("pre-restore snapshot did not preserve the previous balance", err)
	}
	if balance() != 6000 {
		t.Fatal("restored balance differs")
	}
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var delta, inbound int
	if err := db.QueryRow("SELECT delta FROM ledger WHERE user_id=41").Scan(&delta); err != nil || delta != 6000 {
		t.Fatal("ledger mismatch")
	}
	if err := db.QueryRow("SELECT inbound_id FROM orders WHERE id=11 AND panel_id=7").Scan(&inbound); err != nil || inbound != 13 {
		t.Fatal("key mapping mismatch")
	}
}

func TestRestoreCrashChild(t *testing.T) {
	dir := os.Getenv("SHOP_RESTORE_TEST_TARGET")
	if dir == "" {
		return
	}
	source := os.Getenv("SHOP_PHASE_B_DIR")
	var f struct {
		BackupKey string `json:"backup_key"`
		Schemas   map[string]string
	}
	data, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(data, &f) != nil {
		t.Fatal("fixture metadata")
	}
	encrypted, err := os.ReadFile(filepath.Join(source, "backup.enc"))
	if err != nil {
		t.Fatal(err)
	}
	err = restorePairWithBackup(context.Background(), dir, f.BackupKey, string(encrypted), f.Schemas, func() error {
		return beginRestoreActivation(dir)
	}, func() error {
		if err := os.WriteFile(filepath.Join(dir, "between-databases"), nil, 0600); err != nil {
			return err
		}
		time.Sleep(30 * time.Second)
		return errors.New("parent did not terminate restore")
	}, nil)
	t.Fatalf("restore child should have been terminated: %v", err)
}

func TestPythonBaselineMigrations(t *testing.T) {
	_, dir := copyFixture(t)
	for name, schema := range map[string]string{"shop.sqlite3": pythonShopSchema, "admin.sqlite3": pythonAdminSchema} {
		t.Run(name, func(t *testing.T) {
			db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx := context.Background()
			if migratePythonBaseline(ctx, db, "unrecognized") == nil {
				t.Fatal("unknown baseline accepted")
			}
			var version int
			if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 0 {
				t.Fatal("failed migration changed version", err)
			}
			for i := 0; i < 2; i++ {
				if err := migratePythonBaseline(ctx, db, schema); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
				t.Fatal("baseline version was not recorded", err)
			}
		})
	}
}
