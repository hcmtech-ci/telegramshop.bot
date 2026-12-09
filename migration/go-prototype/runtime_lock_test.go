package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeGuardCompatibility(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	release, err := holdRuntime(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, ".shop-runtime.sqlite3"), "rw"))
	if err != nil {
		release()
		t.Fatal(err)
	}
	defer legacy.Close()
	var rows int
	err = legacy.QueryRow("SELECT count(*) FROM guard").Scan(&rows)
	release()
	if err == nil {
		t.Fatal("Python-compatible read lock got through Go ownership")
	}
	tx, err := legacy.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := tx.QueryRow("SELECT count(*) FROM guard").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if release, err := holdRuntime(ctx, dir); err == nil {
		release()
		t.Fatal("Go acquired ownership while Python-compatible lock was held")
	}
}

func TestStartupRejectsPendingRestore(t *testing.T) {
	dir := t.TempDir()
	if err := beginRestoreActivation(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_PATH", filepath.Join(dir, "shop.sqlite3"))
	t.Setenv("ADMIN_DB_PATH", filepath.Join(dir, "admin.sqlite3"))
	t.Setenv("ADMIN_WEB_ORIGIN", "https://fixture.example.test")
	t.Setenv("FERNET_KEY", strings.Repeat("A", 43)+"=")
	if err := runApplication(); err == nil || !strings.Contains(err.Error(), "offline restore requires recovery") {
		t.Fatal("application did not stop for pending restore", err)
	}
}
