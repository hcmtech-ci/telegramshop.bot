package main

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestCapacityAlertTransitions(t *testing.T) {
	ctx := context.Background()
	shop, adminPath := capacityFixture(t)
	if err := migrateCapacityAlerts(ctx, shop); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var panel int64
	if err := shop.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	observe := func(used int, offset time.Duration, fresh bool) {
		t.Helper()
		at := now.Add(offset)
		view := capacityView{PanelID: panel, Fresh: fresh, LastSuccessfulSync: at.Format(time.RFC3339Nano), ActualClients: used, EffectivePanelMaximum: 85}
		worker := monitoringWorker{shop: shop, admin: admin}
		if err := worker.observeCapacity(ctx, view, at); err != nil {
			t.Fatal(err)
		}
	}
	observe(70, 0, true)
	observe(70, time.Second, true)
	observe(85, 2*time.Second, true)
	observe(0, 3*time.Second, false)
	observe(0, time.Second, true)
	observe(0, 4*time.Second, true)
	observe(70, 5*time.Second, true)
	for _, event := range []string{"capacity_warning", "capacity_full", "capacity_recovered"} {
		var count int
		if err := shop.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE kind=?", event).Scan(&count); err != nil || count != 1 {
			t.Fatal(event, count, err)
		}
	}
}

func TestOwnerModeNoticesAndCapacityRestartDelivery(t *testing.T) {
	ctx := context.Background()
	shop, adminPath := capacityFixture(t)
	if err := migrateCapacityAlerts(ctx, shop); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var panel, owner int64
	if err := shop.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow("SELECT telegram_id FROM admin_accounts WHERE role='owner'").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	security := securityStore{db: admin}
	token, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"draining", "draining", "maintenance", "active", "active"} {
		if err := writeAllocationControl(ctx, shop, security, token, panel, 0, mode, now); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string) int {
		t.Helper()
		var n int
		if err := shop.QueryRow(query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'allocation-mode:%'"); n != 4 {
		t.Fatal(n)
	}
	var sends int
	worker := monitoringWorker{shop: shop, admin: admin, started: now.Add(time.Second), send: func(_ context.Context, _ string, id int64, _ string) error {
		if id != owner {
			t.Fatal("unexpected notification recipient")
		}
		sends++
		if sends <= 4 {
			return errPanelTransport
		}
		return nil
	}}
	view := capacityView{PanelID: panel, Fresh: true, LastSuccessfulSync: now.Format(time.RFC3339Nano), ActualClients: 85, EffectivePanelMaximum: 85}
	if err := worker.observeCapacity(ctx, view, now); err != nil {
		t.Fatal(err)
	}
	worker.drainOutbox(ctx, now.Add(2*time.Second))
	if sends != 4 || count("SELECT count(*) FROM go_notification_outbox WHERE attempt_count=1 AND delivered_at IS NULL") != 4 {
		t.Fatal("mode retry or restart hold failure", sends)
	}
	worker.drainOutbox(ctx, now.Add(4*time.Second))
	if sends != 8 || count("SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'allocation-mode:%' AND delivered_at IS NOT NULL") != 4 {
		t.Fatal("mode notices did not survive failed delivery", sends)
	}
	fresh := now.Add(5 * time.Second)
	view.LastSuccessfulSync = fresh.Format(time.RFC3339Nano)
	if err := worker.observeCapacity(ctx, view, fresh); err != nil {
		t.Fatal(err)
	}
	worker.drainOutbox(ctx, fresh)
	if sends != 9 || count("SELECT count(*) FROM go_notification_outbox WHERE kind='capacity_full' AND delivered_at IS NOT NULL") != 1 {
		t.Fatal("fresh observation did not revalidate pending capacity notice", sends)
	}
}

func TestConcurrentCapacityObservationsDeduplicate(t *testing.T) {
	ctx := context.Background()
	shop, adminPath := capacityFixture(t)
	if err := migrateCapacityAlerts(ctx, shop); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var panel int64
	if err := shop.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	view := capacityView{PanelID: panel, Fresh: true, LastSuccessfulSync: now.Format(time.RFC3339Nano), ActualClients: 70, EffectivePanelMaximum: 85}
	start := make(chan struct{})
	results := make(chan error, 8)
	for range 8 {
		go func() {
			<-start
			results <- (monitoringWorker{shop: shop, admin: admin}).observeCapacity(ctx, view, now)
		}()
	}
	close(start)
	for range 8 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	var notices int
	if err := shop.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE kind='capacity_warning'").Scan(&notices); err != nil || notices != 1 {
		t.Fatal(notices, err)
	}
}
