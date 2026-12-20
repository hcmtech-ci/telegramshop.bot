package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAllocateInGroupOverflowAndReplay(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateAllocation(ctx, db); err != nil {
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
	if _, err := db.Exec("UPDATE capacity_defaults SET max_inbound_clients=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO inbound_allocation_priorities VALUES(?,19,1)", panel); err != nil {
		t.Fatal(err)
	}
	if err := migrateAllocation(ctx, db); err != nil {
		t.Fatal(err)
	}
	service := &capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
		if id != panel {
			t.Fatalf("unexpected panel %d", id)
		}
		return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{
			19: {Eligible: true}, 13: {Eligible: true},
		}}, nil
	}}
	claim := func(want int64) func(*sql.Conn, int64, int64) error {
		return func(_ *sql.Conn, gotPanel, inbound int64) error {
			if gotPanel != panel || inbound != want {
				return errInvalid
			}
			return nil
		}
	}
	calls := 0
	err := service.allocateInGroup(ctx, group, "one", "one", "", func(*sql.Conn, int64, int64) error {
		calls++
		return errCapacityFull
	})
	if !errors.Is(err, errCapacityFull) || calls != 1 {
		t.Fatalf("claim failure returned %v after %d calls", err, calls)
	}
	if err := service.allocateInGroup(ctx, group, "one", "one", "", claim(19)); err != nil {
		t.Fatal(err)
	}
	if err := service.allocateInGroup(ctx, group, "two", "two", "", claim(13)); err != nil {
		t.Fatal(err)
	}
	if err := service.allocateInGroup(ctx, group, "one", "one", "", claim(19)); !errors.Is(err, errAllocationExists) {
		t.Fatalf("duplicate returned %v", err)
	}
	if err := service.allocateInGroup(ctx, group, "three", "three", "", claim(19)); !errors.Is(err, errCapacityFull) {
		t.Fatalf("full group returned %v", err)
	}
}

func TestAllocateInGroupPanelPriorityAndIsolation(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateAllocation(ctx, db); err != nil {
		t.Fatal(err)
	}
	var first, group int64
	if err := db.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&first); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&group); err != nil {
		t.Fatal(err)
	}
	addPanel := func(name, stable string) int64 {
		res, err := db.Exec("INSERT INTO panels(name,base_url,username,password_enc,share_host,created,enabled) VALUES(?,'https://fixture.test','','','fixture.test','fixture',1)", name)
		if err != nil {
			t.Fatal(err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO panel_group_assignments SELECT ?,id,1,'fixture' FROM server_groups WHERE stable_id=?", id, stable); err != nil {
			t.Fatal(err)
		}
		return id
	}
	second := addPanel("overflow fixture", "sg")
	outside := addPanel("outside fixture", "us")
	if _, err := db.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture');", first, group); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO panel_allocation_priorities VALUES(?,1)", second); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE capacity_defaults SET max_panel_clients=1"); err != nil {
		t.Fatal(err)
	}
	service := capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
		if id == outside {
			t.Fatal("allocator crossed server groups")
		}
		return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}, 19: {Eligible: true}}}, nil
	}}
	for _, tc := range []struct {
		op    string
		panel int64
	}{{"preferred", second}, {"overflow", first}} {
		if err := service.allocateInGroup(ctx, group, tc.op, tc.op, "", func(_ *sql.Conn, panel, inbound int64) error {
			if panel != tc.panel || inbound != 13 {
				return errInvalid
			}
			return nil
		}); err != nil {
			t.Fatal(tc.op, err)
		}
	}
	if err := service.allocateInGroup(ctx, group, "full", "full", "", func(*sql.Conn, int64, int64) error {
		t.Fatal("full group invoked claim")
		return nil
	}); !errors.Is(err, errCapacityFull) {
		t.Fatal(err)
	}
	snapshot := func() string {
		t.Helper()
		var evidence string
		if err := db.QueryRow(`SELECT o.client_info||':'||o.panel_id||':'||o.inbound_id||':'||
			r.client_email||':'||r.status||':'||d.panel_id||':'||d.inbound_id
			FROM orders o JOIN key_renewals r ON r.key_id=o.id
			JOIN allocation_decisions d ON d.operation_id='preferred' WHERE o.id=11`).Scan(&evidence); err != nil {
			t.Fatal(err)
		}
		return evidence
	}
	before := snapshot()
	if _, err := db.Exec("INSERT INTO panel_allocation_priorities VALUES(?,0);", first); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO inbound_allocation_priorities VALUES(?,19,0);", first); err != nil {
		t.Fatal(err)
	}
	if err := service.allocateInGroup(ctx, group, "still-full", "still-full", "", func(*sql.Conn, int64, int64) error {
		t.Fatal("priority bypassed the full group")
		return nil
	}); !errors.Is(err, errCapacityFull) {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE capacity_defaults SET max_panel_clients=2"); err != nil {
		t.Fatal(err)
	}
	if err := service.allocateInGroup(ctx, group, "priority-changed", "priority-changed", "", func(_ *sql.Conn, panel, inbound int64) error {
		if panel != first || inbound != 19 {
			return errInvalid
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(); after != before {
		t.Fatal("priority update changed existing target, key, or renewal")
	}
}

func TestCheckoutGroupReservesOnce(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateAllocation(ctx, db); err != nil {
		t.Fatal(err)
	}
	var panel, group, other int64
	for query, dest := range map[string]*int64{
		"SELECT id FROM panels WHERE name='Capacity fixture'": &panel,
		"SELECT id FROM server_groups WHERE stable_id='sg'":   &group,
		"SELECT id FROM server_groups WHERE stable_id='us'":   &other,
	} {
		if err := db.QueryRow(query).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE capacity_defaults SET max_inbound_clients=1"); err != nil {
		t.Fatal(err)
	}
	service := &capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
	}}
	store := financeStore{shop: db, capacity: service}
	checkout := func(group int64, key string) (int64, error) {
		return store.checkoutGroup(ctx, 41, 9, 3000, group, key, time.Now())
	}
	order, err := checkout(group, "group-checkout")
	if err != nil || order < 1 {
		t.Fatal(order, err)
	}
	if again, err := checkout(group, "group-checkout"); err != nil || again != order {
		t.Fatal(again, err)
	}
	if _, err := checkout(other, "group-checkout"); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	if _, err := checkout(group, "sold-out"); !errors.Is(err, errCapacityFull) {
		t.Fatal(err)
	}
	var balance, holds int
	if err := db.QueryRow("SELECT balance FROM users WHERE id=41").Scan(&balance); err != nil || balance != 3000 {
		t.Fatal(balance, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM capacity_reservations WHERE panel_id=? AND inbound_id=13 AND state='reserved'", panel).Scan(&holds); err != nil || holds != 1 {
		t.Fatal(holds, err)
	}
}

func TestManualIssueGroupReservesFreeAndPaid(t *testing.T) {
	ctx := context.Background()
	db, adminPath := capacityFixture(t)
	if err := migrateBotSettings(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec("UPDATE admin_accounts SET telegram_id=901 WHERE id=1 AND active=1"); err != nil {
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
	store := financeStore{shop: db, security: securityStore{db: admin}, capacity: &capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
	}}}
	for _, tc := range []struct {
		nonce        string
		user, amount int64
	}{{"group-free", 99001, 0}, {"group-paid", 41, 1000}} {
		now := time.Now()
		q := manualIssueQuote{Nonce: tc.nonce, GroupID: group, UserID: tc.user, Name: "Fixture Customer", Plan: "Custom", QuotaGB: "1", Days: 30, Devices: 1, Price: 1000, Amount: tc.amount}
		issue, err := store.previewManualIssue(ctx, "", q, now, 901)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := store.reserveManualIssue(ctx, "", issue, now, 902); err == nil {
			t.Fatal("unauthorized actor reserved grouped issuance")
		}
		var first int64
		for i := 0; i < 2; i++ {
			got, order, _, err := store.reserveManualIssue(ctx, "", issue, now, 901)
			if err != nil || order < 1 || got.PanelID != panel || got.Inbound != 13 || i == 1 && first != order {
				t.Fatal(got.PanelID, got.Inbound, order, err)
			}
			first = order
		}
	}
	for id, want := range map[int64]int{99001: 0, 41: 5000} {
		var balance int
		if err := db.QueryRow("SELECT balance FROM users WHERE id=?", id).Scan(&balance); err != nil || balance != want {
			t.Fatal(id, balance, err)
		}
	}
}

func TestAllocationPreviewReadOnly(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateAllocation(ctx, db); err != nil {
		t.Fatal(err)
	}
	num := func(query string) int64 {
		t.Helper()
		var n int64
		if err := db.QueryRow(query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	panel := num("SELECT id FROM panels WHERE name='Capacity fixture'")
	group := num("SELECT id FROM server_groups WHERE stable_id='sg'")
	for _, cmd := range []struct {
		query string
		args  []any
	}{
		{"INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", []any{panel, group}},
		{"INSERT INTO inbound_allocation_priorities VALUES(?,19,1)", []any{panel}},
		{"INSERT INTO capacity_reservations VALUES('preview-held',?,19,'fixture-client','','confirmed','fixture','fixture')", []any{panel}},
	} {
		if _, err := db.Exec(cmd.query, cmd.args...); err != nil {
			t.Fatal(err)
		}
	}
	var stale bool
	svc := &capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
		at := time.Now()
		if stale {
			at = at.Add(-time.Minute)
		}
		return remotePanelCapacity{PanelID: id, ReadAt: at, PanelIDs: map[string]bool{"fixture-client": true},
			ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}, 19: {Eligible: true, Count: 1, IDs: map[string]bool{"fixture-client": true}}}}, nil
	}}
	view, err := svc.groupCapacity(ctx, group)
	if err != nil || view.State != "available" || !view.Fresh || view.Candidate == nil || view.Candidate.PanelID != panel || view.Candidate.InboundID != 19 || view.Existing != 1 || view.Pending != 0 || view.PanelLimit != 85 || view.InboundLimit != 16 || view.Effective != 16 || view.Available != 15 {
		t.Fatalf("unexpected preview: %+v (%v)", view, err)
	}
	if num("SELECT count(*) FROM capacity_reservations WHERE state='confirmed'") != 1 || num("SELECT count(*) FROM capacity_reservations") != 1 || num("SELECT count(*) FROM panel_capacity_sync") != 0 || num("SELECT count(*) FROM allocation_decisions") != 0 || num("SELECT balance FROM users WHERE id=41") != 6000 {
		t.Fatal("preview changed durable state")
	}
	stale = true
	view, err = svc.groupCapacity(ctx, group)
	if err != nil || view.State != "temporarily_unavailable" || view.Fresh || view.Available != 0 || view.Candidate != nil {
		t.Fatalf("stale capacity was offered: %+v (%v)", view, err)
	}
	if _, err := db.Exec("UPDATE server_groups SET status='paused' WHERE id=?", group); err != nil {
		t.Fatal(err)
	}
	view, err = svc.groupCapacity(ctx, group)
	if err != nil || view.State != "paused" || view.Candidate != nil {
		t.Fatalf("paused capacity was offered: %+v (%v)", view, err)
	}
}

func TestCrossFlowGroupCapacityContention(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	db, adminPath := capacityFixture(t)
	if err := migrateBotSettings(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	exec := func(conn *sql.DB, query string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	num := func(query string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := db.QueryRow(query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec(admin, "UPDATE admin_accounts SET telegram_id=901 WHERE id=1")
	panel := num("SELECT id FROM panels WHERE name='Capacity fixture'")
	group := num("SELECT id FROM server_groups WHERE stable_id='sg'")
	exec(db, "INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group)
	exec(db, "UPDATE capacity_defaults SET max_panel_clients=2,max_inbound_clients=2")
	reached := make(chan struct{}, 4)
	release := make(chan struct{})
	at := time.Now()
	capacity := &capacityService{shop: db, read: func(ctx context.Context, id int64) (remotePanelCapacity, error) {
		reached <- struct{}{}
		select {
		case <-ctx.Done():
			return remotePanelCapacity{}, ctx.Err()
		case <-release:
			return remotePanelCapacity{PanelID: id, ReadAt: at, ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
		}
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	security := securityStore{db: admin}
	store := financeStore{shop: db, security: security, capacity: capacity}
	bot := goTelegramBot{shop: db, admin: security, capacity: capacity, api: api, now: time.Now}
	codes, err := bot.createRedeemBatchTarget(ctx, 901, "sg", 30, 0, 0, group)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(ops string, user, amount int64) int64 {
		t.Helper()
		q := manualIssueQuote{Nonce: ops, GroupID: group, UserID: user, Name: "Fixture Customer", Plan: "Custom", QuotaGB: "1", Days: 30, Devices: 1, Price: 1000, Amount: amount}
		id, err := store.previewManualIssue(ctx, "", q, time.Now(), 901)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	freeID, paidID := issue("cross-free", 99001, 0), issue("cross-paid", 41, 1000)
	mock := &redeemProvisionMock{}
	results := make(chan struct {
		name string
		err  error
	}, 4)
	run := func(name string, fn func() error) {
		go func() {
			results <- struct {
				name string
				err  error
			}{name, fn()}
		}()
	}
	run("checkout", func() error {
		_, err := store.checkoutGroup(ctx, 41, 9, 3000, group, "cross-checkout", time.Now())
		return err
	})
	run("free", func() error { _, _, _, err := store.reserveManualIssue(ctx, "", freeID, time.Now(), 901); return err })
	run("paid", func() error { _, _, _, err := store.reserveManualIssue(ctx, "", paidID, time.Now(), 901); return err })
	run("redeem", func() error { return bot.redeemCode(ctx, 41, codes[0], false, mock) })
	for range 4 {
		select {
		case <-reached:
		case <-ctx.Done():
			t.Fatal("not all flows reached the shared capacity read", ctx.Err())
		}
	}
	close(release)
	winners := map[string]bool{}
	for range 4 {
		r := <-results
		if r.err == nil {
			winners[r.name] = true
		} else if !errors.Is(r.err, errCapacityFull) {
			t.Fatal(r.name, r.err)
		}
	}
	if len(winners) != 2 || num("SELECT count(*) FROM capacity_reservations WHERE panel_id=? AND inbound_id=13 AND state IN ('reserved','confirmed')", panel) != 2 ||
		num("SELECT count(*) FROM allocation_decisions") != 2 {
		t.Fatal(winners)
	}
	balance := int64(6000)
	if winners["checkout"] {
		balance -= 3000
	}
	if winners["paid"] {
		balance -= 1000
	}
	if got := num("SELECT balance FROM users WHERE id=41"); got != balance {
		t.Fatal(got, balance, winners)
	}
	var uses int64
	if winners["redeem"] {
		uses = 1
		if err := bot.redeemCode(ctx, 41, codes[0], false, mock); err != nil {
			t.Fatal(err)
		}
	}
	if got := num("SELECT use_count FROM redeem_codes WHERE code=?", codes[0]); got != uses || int64(mock.calls.Load()) != uses {
		t.Fatal(got, mock.calls.Load(), winners)
	}
}

func TestGroupedCheckoutRestartSettlesOriginalTarget(t *testing.T) {
	for _, outcome := range []provisionResult{remoteSucceeded, remoteFailed, remoteUnknown} {
		t.Run(string(outcome), func(t *testing.T) {
			ctx := context.Background()
			db, adminPath := capacityFixture(t)
			if err := migrateAllocation(ctx, db); err != nil {
				t.Fatal(err)
			}
			admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
			if err != nil {
				t.Fatal(err)
			}
			defer admin.Close()
			now := time.Now()
			security := securityStore{db: admin}
			token, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
			if err != nil {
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
			reads := 0
			capacity := &capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
				reads++
				return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
			}}
			store := financeStore{shop: db, security: security, capacity: capacity}
			order, err := store.checkoutGroup(ctx, 41, 9, 3000, group, "restart-group", now)
			if err != nil {
				t.Fatal(err)
			}
			remote := &mockProvision{result: outcome}
			if err := store.processProvision(ctx, token, order, panel, 13, false, remote, now); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE go_provisioning_operations SET state='working' WHERE order_id=?", order); err != nil {
				t.Fatal(err)
			}
			if err := recoverInterruptedProvisioning(ctx, db, now); err != nil {
				t.Fatal(err)
			}
			if again, err := store.checkoutGroup(ctx, 41, 9, 3000, group, "restart-group", now); err != nil || again != order {
				t.Fatal(again, err)
			}
			if err := store.processProvision(ctx, token, order, panel+10, 99, false, remote, now); err == nil {
				t.Fatal("uncertain operation accepted a replacement target")
			}
			if err := store.processProvision(ctx, token, order, 0, 0, true, remote, now); err != nil {
				t.Fatal(err)
			}
			wantState, wantHold, wantBalance := "unknown", "uncertain", int64(3000)
			switch outcome {
			case remoteSucceeded:
				wantState, wantHold = "completed", "confirmed"
			case remoteFailed:
				wantState, wantHold, wantBalance = "refunded", "released", 6000
			}
			var state, hold, id, client string
			var gotGroup, gotPanel, gotInbound int64
			if err := db.QueryRow(`SELECT o.state,r.state,o.operation_id,o.client_id,d.group_id,o.panel_id,o.inbound_id
				FROM go_provisioning_operations o JOIN allocation_decisions d ON d.operation_id=o.operation_id
				JOIN capacity_reservations r ON r.operation_id=o.operation_id WHERE o.order_id=?`, order).
				Scan(&state, &hold, &id, &client, &gotGroup, &gotPanel, &gotInbound); err != nil {
				t.Fatal(err)
			}
			if state != wantState || hold != wantHold || id != remote.seen.ID || client != remote.seen.ClientID || gotGroup != group || gotPanel != panel || gotInbound != 13 {
				t.Fatal(state, hold, gotGroup, gotPanel, gotInbound)
			}
			if balance, err := walletBalance(ctx, db, 41); err != nil || balance != wantBalance {
				t.Fatal(balance, err)
			}
			if reads != 1 || remote.creates != 1 || remote.reconciles != 1 {
				t.Fatal(reads, remote.creates, remote.reconciles)
			}
		})
	}
}
