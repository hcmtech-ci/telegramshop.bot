package main

import (
	"context"
	"testing"
)

func TestPanelSyncMigrationV21IsAdditiveAndIdempotent(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	var orders, ledger, keys int
	for query, target := range map[string]*int{
		"SELECT count(*) FROM orders":    &orders,
		"SELECT count(*) FROM ledger":    &ledger,
		"SELECT count(*) FROM free_keys": &keys,
	} {
		if err := shop.QueryRowContext(ctx, query).Scan(target); err != nil {
			t.Fatal(err)
		}
	}
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("migrate to v21", err)
	}
	version, err := identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil || version.version != 21 {
		t.Fatalf("v21 schema not registered: %+v, %v", version, err)
	}
	var enabled, interval, timeout, retries, cooldown, concurrency int
	if err := shop.QueryRowContext(ctx, `SELECT automatic_enabled,interval_seconds,timeout_seconds,retry_limit,retry_cooldown_seconds,max_concurrency FROM go_sync_global_settings WHERE id=1`).Scan(&enabled, &interval, &timeout, &retries, &cooldown, &concurrency); err != nil {
		t.Fatal(err)
	}
	if enabled != 0 || interval != 900 || timeout != 8 || retries != 3 || cooldown != 60 || concurrency != 1 {
		t.Fatalf("unexpected conservative defaults: %d %d %d %d %d %d", enabled, interval, timeout, retries, cooldown, concurrency)
	}
	var panelID int64
	if err := shop.QueryRowContext(ctx, "SELECT id FROM panels LIMIT 1").Scan(&panelID); err != nil {
		t.Fatal("synthetic panel missing", err)
	}
	var panelEnabled int
	if err := shop.QueryRowContext(ctx, "SELECT automatic_enabled FROM go_panel_sync_settings WHERE panel_id=?", panelID).Scan(&panelEnabled); err != nil || panelEnabled != 0 {
		t.Fatalf("existing panel synchronization must default off: %d %v", panelEnabled, err)
	}
	if _, err := shop.ExecContext(ctx, `UPDATE go_sync_global_settings SET automatic_enabled=1,interval_seconds=1800,retry_limit=5 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := migratePanelSync(ctx, shop); err != nil {
		t.Fatal("idempotent migration", err)
	}
	if err := shop.QueryRowContext(ctx, `SELECT automatic_enabled,interval_seconds,retry_limit FROM go_sync_global_settings WHERE id=1`).Scan(&enabled, &interval, &retries); err != nil || enabled != 1 || interval != 1800 || retries != 5 {
		t.Fatalf("rerun overwrote administrator settings: %d %d %d (%v)", enabled, interval, retries, err)
	}
	var ordersAfter, ledgerAfter, keysAfter int
	for query, target := range map[string]*int{
		"SELECT count(*) FROM orders":    &ordersAfter,
		"SELECT count(*) FROM ledger":    &ledgerAfter,
		"SELECT count(*) FROM free_keys": &keysAfter,
	} {
		if err := shop.QueryRowContext(ctx, query).Scan(target); err != nil {
			t.Fatal(err)
		}
	}
	if orders != ordersAfter || ledger != ledgerAfter || keys != keysAfter {
		t.Fatalf("migration changed business row counts: before=%d/%d/%d after=%d/%d/%d", orders, ledger, keys, ordersAfter, ledgerAfter, keysAfter)
	}
}
