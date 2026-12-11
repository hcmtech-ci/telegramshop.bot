package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPhaseB(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
	ctx := context.Background()
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	var f struct {
		Key          string
		BackupKey    string `json:"backup_key"`
		RecoveryCode string `json:"recovery_code"`
		Schemas      map[string]string
	}
	if err := json.Unmarshal([]byte(read("phaseb.json")), &f); err != nil {
		t.Fatal(err)
	}
	open := func(name, mode string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, name))+"?mode="+mode+"&_txlock=immediate&_pragma=foreign_keys(1)&_pragma=busy_timeout(3000)")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(2)
		t.Cleanup(func() { db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3", "ro"), open("admin.sqlite3", "rw")
	if _, err := admin.Exec(`DELETE FROM admin_auth_limits`); err != nil {
		t.Fatal("could not reset synthetic rate-limit state", err)
	}
	t.Run("database and encrypted fields", func(t *testing.T) {
		queries := map[string]string{
			"SELECT username FROM users WHERE id=41 AND balance=6000":                                              "sample_customer",
			"SELECT note FROM ledger WHERE user_id=41 AND delta=6000":                                              "sample",
			"SELECT status FROM topups WHERE user_id=41 AND amount=6000":                                           "approved",
			"SELECT name FROM shop_plans WHERE id=9 AND price_mmk=3000 AND device_limit=2":                         "Fixture Plan",
			"SELECT json_extract(client_info,'$.sub_id') FROM orders WHERE id=11 AND panel_id=7 AND inbound_id=13": "fixture-sub",
			"SELECT client_email FROM key_renewals WHERE key_id=11 AND plan_id=9":                                  "fixture-client",
			"SELECT CAST(qr_png AS TEXT) FROM kbzpay_accounts":                                                     "synthetic-qr-bytes",
			"SELECT telegram_file_id FROM support_messages WHERE customer_id=41":                                   "synthetic-file-id",
		}
		for q, want := range queries {
			var got string
			if err := shop.QueryRow(q).Scan(&got); err != nil || got != want {
				t.Fatalf("fixture query failed: %s: %v", q, err)
			}
		}
		var templates int
		if err := shop.QueryRow("SELECT count(*) FROM bot_message_templates").Scan(&templates); err != nil || templates == 0 {
			t.Fatal("templates missing")
		}
		for q, want := range map[string]string{"SELECT password_enc FROM panels WHERE id=7": "synthetic-panel-password", "SELECT token_enc FROM panel_monitoring WHERE panel_id=7": "synthetic-monitor-token"} {
			var enc string
			if err := shop.QueryRow(q).Scan(&enc); err != nil {
				t.Fatal(err)
			}
			value, err := openFernet(f.Key, enc, 4096)
			if err != nil || string(value) != want {
				t.Fatal("credential compatibility")
			}
		}
	})
	t.Run("archive verification", func(t *testing.T) {
		archive := read("backup.enc")
		if err := verifyBackup(f.BackupKey, archive, f.Schemas); err != nil {
			t.Fatal(err)
		}
		for _, candidate := range []string{archive[:len(archive)-3], read("hostile.enc"), strings.Repeat("A", archiveLimit+1)} {
			if verifyBackup(f.BackupKey, candidate, f.Schemas) == nil {
				t.Fatal("invalid archive accepted")
			}
		}
		if verifyBackup(f.Key, archive, f.Schemas) == nil {
			t.Fatal("wrong key accepted")
		}
		sealed, err := sealFernet(f.Key, []byte("phase-b-go-to-python"), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go-token.txt"), []byte(sealed), 0600); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("authentication, permissions and replay", func(t *testing.T) {
		s := securityStore{admin, f.Key}
		now := time.Unix(59, 0)
		token, err := s.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
		if err != nil {
			t.Fatal(err)
		}
		if actor, err := s.session(ctx, token, now); err != nil || !actor.allows("owner") {
			t.Fatal("owner session")
		}
		if err := s.revoke(ctx, token); err != nil {
			t.Fatal(err)
		}
		if _, err := s.session(ctx, token, now); err == nil {
			t.Fatal("revoked session accepted")
		}
		if _, err := s.login(ctx, "fixture-admin", "fixture-only-admin", "", now); err == nil {
			t.Fatal("missing factor accepted")
		}
		token, err = s.login(ctx, "fixture-admin", "fixture-only-admin", "287082", now)
		if err != nil {
			t.Fatal(err)
		}
		if actor, err := s.session(ctx, token, now); err != nil || actor.allows("wallet") || !actor.allows("support") {
			t.Fatal("individual permissions")
		}
		if _, err := s.login(ctx, "fixture-admin", "fixture-only-admin", "287082", now); err == nil {
			t.Fatal("TOTP replay accepted")
		}
		if _, err := s.login(ctx, "fixture-admin", "fixture-only-admin", f.RecoveryCode, now); err != nil {
			t.Fatal(err)
		}
		if _, err := s.login(ctx, "fixture-admin", "fixture-only-admin", f.RecoveryCode, now); err == nil {
			t.Fatal("recovery code reused")
		}
	})
	t.Run("repeatable migration metadata in a separate file", func(t *testing.T) {
		db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "migration.sqlite3"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for i := 0; i < 2; i++ {
			if err := migrateSecurityProbe(ctx, db); err != nil {
				t.Fatal(err)
			}
		}
		var n int
		if err := db.QueryRow("SELECT count(*) FROM go_security_migrations").Scan(&n); err != nil || n != 1 {
			t.Fatal("migration record")
		}
	})
}

func BenchmarkPythonSchemaWallet(b *testing.B) {
	dir := os.Getenv("SHOP_PHASE_B_DIR")
	if dir == "" {
		b.Skip("generate the actual-schema fixture first")
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, "shop.sqlite3"))+"?mode=ro")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var balance int
	query := "SELECT balance FROM users WHERE id=41"
	for i := 0; i < 1000; i++ {
		if err := db.QueryRow(query).Scan(&balance); err != nil || balance != 6000 {
			b.Fatal("wallet fixture unavailable")
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := db.QueryRow(query).Scan(&balance); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPythonSchemaPrepared(b *testing.B) {
	dir := os.Getenv("SHOP_PHASE_B_DIR")
	if dir == "" {
		b.Skip("Python fixture required")
	}
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "ro"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	stmt, err := db.Prepare("SELECT balance FROM users WHERE id=41")
	if err != nil {
		b.Fatal(err)
	}
	defer stmt.Close()
	var balance int
	for i := 0; i < 1000; i++ {
		if err := stmt.QueryRow().Scan(&balance); err != nil || balance != 6000 {
			b.Fatal("fixture unavailable")
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := stmt.QueryRow().Scan(&balance); err != nil {
			b.Fatal(err)
		}
	}
}
