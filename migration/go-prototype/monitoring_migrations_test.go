package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestPanelMonitoringMigrationRegistersV7(t *testing.T) {
	_, dir := copyFixture(t)
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := migrateProvisioningTargets(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := migratePanelMonitoringV6(ctx, db); err != nil {
		t.Fatal(err)
	}
	v6, err := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || v6.version != 6 || !registeredSchemaFingerprint("shop.sqlite3", 6, v6.fingerprint) {
		t.Fatalf("unexpected schema 6: %#v %v", v6, err)
	}
	if err := migratePanelMonitoring(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := migratePanelMonitoring(ctx, db); err != nil {
		t.Fatalf("migration must be idempotent: %v", err)
	}
	version, err := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || version.version != 7 || version.fingerprint != panelAlertShopSchema {
		rows, _ := catalog(ctx, db, "main")
		t.Fatalf("unexpected schema 7: %#v fingerprint=%s %v", version, schemaFingerprint(rows), err)
	}
}
