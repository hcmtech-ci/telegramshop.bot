package main

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func monitoringFixture(t *testing.T) (string, *sql.DB, *sql.DB) {
	t.Helper()
	_, dir := copyFixture(t)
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
	if err := migratePanelMonitoring(context.Background(), shop); err != nil {
		t.Fatal(err)
	}
	return dir, shop, admin
}

func TestMonitoringAlertCooldownRecoveryAndOutboxRetry(t *testing.T) {
	_, shop, admin := monitoringFixture(t)
	c := panelMonitoringConfig{id: 7, name: "fixture", failures: 3, cooldown: 30, alerts: true}
	start := time.Now().UTC().Truncate(time.Second)
	w := monitoringWorker{shop: shop, admin: admin}
	for i := 0; i < 2; i++ {
		if err := w.transition(context.Background(), c, "panel_unreachable", true, start.Add(time.Duration(i)*15*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	var pending int
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox`).Scan(&pending); err != nil || pending != 0 {
		t.Fatal("alert fired before configured consecutive failures", pending, err)
	}
	if err := w.transition(context.Background(), c, "panel_unreachable", true, start.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := w.transition(context.Background(), c, "panel_unreachable", true, start.Add(45*time.Second)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox`).Scan(&count); err != nil || count != 1 {
		t.Fatal("threshold alert missing or duplicated", count, err)
	}
	// A new worker process sees the persisted active event and does not re-alert during cooldown.
	w2 := monitoringWorker{shop: shop, admin: admin}
	if err := w2.transition(context.Background(), c, "panel_unreachable", true, start.Add(60*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox`).Scan(&count); err != nil || count != 1 {
		t.Fatal("cooldown did not survive restart", count, err)
	}
	var sends atomic.Int32
	w2.send = func(context.Context, string, int64, string) error {
		sends.Add(1)
		return errors.New("synthetic send failure")
	}
	w2.drainOutbox(context.Background(), start.Add(time.Minute))
	var attempts int
	var delivered sql.NullString
	if err := shop.QueryRow(`SELECT attempt_count,delivered_at FROM go_notification_outbox`).Scan(&attempts, &delivered); err != nil || attempts != 1 || delivered.Valid {
		t.Fatal("failed send was not retained for retry", attempts, delivered, err)
	}
	w2.send = func(_ context.Context, _ string, recipient int64, body string) error {
		if recipient != 901 || body == "" {
			t.Fatal("outbox sent to a non-Owner or empty alert")
		}
		sends.Add(1)
		return nil
	}
	w2.drainOutbox(context.Background(), start.Add(time.Minute+2*time.Second))
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox WHERE delivered_at IS NOT NULL`).Scan(&count); err != nil || count != 1 || sends.Load() != 2 {
		t.Fatal("outbox retry did not deliver", count, sends.Load(), err)
	}
	if err := w2.transition(context.Background(), c, "panel_unreachable", false, start.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox WHERE kind='monitoring_recovery'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("recovery notice missing", count, err)
	}
	if err := w2.transition(context.Background(), c, "panel_unreachable", false, start.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox WHERE kind='monitoring_recovery'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate recovery notice", count, err)
	}
}

func TestMonitoringPollerHasBoundedWorkersAndSkipsInflightPanels(t *testing.T) {
	_, shop, admin := monitoringFixture(t)
	for _, id := range []int{8, 9} {
		if _, err := shop.Exec(`INSERT INTO panels(id,name,base_url,username,password_enc,share_host,created,enabled) VALUES(?,?,'https://panel.invalid','','','vpn.invalid','fixture',1)`, id, "fixture"); err != nil {
			t.Fatal(err)
		}
		if _, err := shop.Exec(`INSERT INTO panel_monitoring(panel_id,endpoint,token_enc,token_hash,alerts_enabled,cpu_limit,memory_limit,disk_limit,cooldown_minutes,poll_interval_sec,failure_threshold,version) VALUES(?,'https://monitor.invalid/metrics','encrypted',?,0,90,90,90,30,15,3,1)`, id, "hash-"+string(rune('0'+id))); err != nil {
			t.Fatal(err)
		}
	}
	var seconds atomic.Int64
	base := time.Now().UTC()
	var mu sync.Mutex
	active, maxActive := 0, 0
	calls := map[int64]int{}
	started := make(chan struct{}, 8)
	release := make(chan struct{})
	w := monitoringWorker{shop: shop, admin: admin, now: func() time.Time { return base.Add(time.Duration(seconds.Load()) * time.Second) }, pollPanel: func(ctx context.Context, c panelMonitoringConfig) pollResult {
		mu.Lock()
		active++
		calls[c.id]++
		if active > maxActive {
			maxActive = active
		}
		mu.Unlock()
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		mu.Lock()
		active--
		mu.Unlock()
		return pollResult{config: c, panelReachable: true}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.run(ctx) }()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(4 * time.Second):
			cancel()
			close(release)
			<-done
			t.Fatal("poll workers did not start")
		}
	}
	seconds.Store(30)
	time.Sleep(1300 * time.Millisecond)
	mu.Lock()
	gotMax := maxActive
	gotCalls := map[int64]int{}
	for id, n := range calls {
		gotCalls[id] = n
	}
	mu.Unlock()
	cancel()
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("poll workers did not stop after cancellation")
	}
	if gotMax > 2 || gotMax < 1 {
		t.Fatal("worker concurrency exceeded bound", gotMax)
	}
	for id, n := range gotCalls {
		if n > 1 {
			t.Fatal("same panel was polled concurrently", id, n)
		}
	}
}
