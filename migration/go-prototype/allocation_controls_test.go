package main

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestAllocationControlsMigration(t *testing.T) {
	db, _ := capacityFixture(t)
	if err := migrateAllocationControls(context.Background(), db); err != nil {
		t.Fatal(err)
	}
}

func TestAllocationControlsPreserveExistingReservations(t *testing.T) {
	ctx := context.Background()
	db, _ := capacityFixture(t)
	if err := migrateAllocationControls(ctx, db); err != nil {
		t.Fatal(err)
	}
	var panel, group int64
	if err := db.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&group); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group)
	exec("INSERT INTO inbound_allocation_controls VALUES(?,13,0)", panel)
	service := capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}, 19: {Eligible: true}}}, nil
	}}
	claim := func(_ *sql.Conn, p, i int64) error {
		if p != panel || i != 19 {
			return errInvalid
		}
		return nil
	}
	if err := service.allocateInGroup(ctx, group, "before-drain", "fixture-client", "", claim); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"draining", "maintenance"} {
		exec("INSERT INTO panel_allocation_controls VALUES(?,?) ON CONFLICT(panel_id) DO UPDATE SET mode=excluded.mode", panel, mode)
		if err := service.allocateInGroup(ctx, group, "after-drain", "new-client", "", claim); !errors.Is(err, errCapacityUnavailable) {
			t.Fatal(mode, err)
		}
		if err := service.allocateInGroup(ctx, group, "before-drain", "fixture-client", "", claim); !errors.Is(err, errAllocationExists) {
			t.Fatal(mode, err)
		}
	}
	if err := migrateAllocationControls(ctx, db); err != nil {
		t.Fatal(err)
	}
	var target int64
	var state, mode string
	if err := db.QueryRow("SELECT r.inbound_id,r.state,c.mode FROM capacity_reservations r JOIN panel_allocation_controls c ON r.panel_id=c.panel_id WHERE operation_id='before-drain'").Scan(&target, &state, &mode); err != nil || target != 19 || state != "reserved" || mode != "maintenance" {
		t.Fatal(target, state, mode, err)
	}
}

func TestAllocationRechecksModeAfterRemoteRead(t *testing.T) {
	ctx := context.Background()
	db, _ := capacityFixture(t)
	if err := migrateCapacityAlerts(ctx, db); err != nil {
		t.Fatal(err)
	}
	var panel, group int64
	if err := db.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&group); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	snapshot := remotePanelCapacity{PanelID: panel, ReadAt: at, ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}
	if err := financeTransaction(ctx, db, func(c *sql.Conn) error {
		return reserveCapacityTx(ctx, c, snapshot, "already-held", 13, "fixture-client", "", at)
	}); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	svc := capacityService{shop: db, read: func(_ context.Context, _ int64) (remotePanelCapacity, error) {
		close(entered)
		<-release
		return snapshot, nil
	}}
	done := make(chan error, 1)
	go func() {
		done <- svc.allocateInGroup(ctx, group, "blocked", "other-client", "", func(*sql.Conn, int64, int64) error { return errInvalid })
	}()
	<-entered
	_, err := db.Exec("INSERT INTO panel_allocation_controls VALUES(?,'draining')", panel)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errCapacityUnavailable) {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM capacity_reservations WHERE operation_id='already-held' AND panel_id=? AND inbound_id=13 AND state='reserved'", panel).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM capacity_reservations WHERE operation_id='blocked'").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
