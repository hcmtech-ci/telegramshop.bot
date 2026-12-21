package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBootstrapFreshDatabases(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new-data")
	const password = "synthetic long test password"
	if err := bootstrapDatabases(dir, "fixture-owner", password, 901); err != nil {
		t.Fatal(err)
	}
	if err := bootstrapDatabases(dir, "fixture-owner", password, 901); err == nil {
		t.Fatal("existing directory overwritten")
	}
	ctx := context.Background()
	admin, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	store := securityStore{db: admin}
	token, err := store.login(ctx, "fixture-owner", password, "", time.Now())
	if err != nil || token == "" {
		t.Fatal("fresh Owner login failed", err)
	}
	shop, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()
	for _, migrate := range []func(context.Context, *sql.DB) error{migratePanelMonitoring, migrateGroupPlans, migrateUnlimitedTerms, migratePanelSync} {
		if err := migrate(ctx, shop); err != nil {
			t.Fatal(err)
		}
	}
	for _, db := range []*sql.DB{admin, shop} {
		var result string
		if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
			t.Fatal("integrity", result, err)
		}
	}
	if st, err := os.Stat(filepath.Join(dir, "shop.sqlite3")); err != nil || st.Size() == 0 {
		t.Fatal("missing shop database")
	}
}

func TestBootstrapRejectsUnsafeInput(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new-data")
	if err := bootstrapDatabases(dir, "bad name", "synthetic long password", 0); err == nil {
		t.Fatal("invalid owner accepted")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("invalid input created directory")
	}
}
