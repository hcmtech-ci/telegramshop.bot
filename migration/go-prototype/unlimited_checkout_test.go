package main

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func TestUnlimitedCheckoutModes(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := migrateUnlimitedTerms(ctx, db); err != nil {
		t.Fatal(err)
	}
	var group, panel int64
	if err := db.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&group); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM panels WHERE name='Capacity fixture'").Scan(&panel); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO panel_group_assignments VALUES(?,?,1,'fixture')", panel, group); err != nil {
		t.Fatal(err)
	}
	store := financeStore{shop: db, capacity: &capacityService{shop: db, read: func(_ context.Context, id int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{PanelID: id, ReadAt: now, ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
	}}}
	for i, m := range []unlimitedTerms{{}, {UnlimitedData: true}, {UnlimitedValidity: true}, {true, true}} {
		var plan int64
		err := financeTransaction(ctx, db, func(c *sql.Conn) error {
			stamp := now.Format(time.RFC3339Nano)
			r, e := c.ExecContext(ctx, "INSERT INTO group_plans(group_id,code,name,quota_gb,validity_days,price_mmk,device_limit,active,created_at,updated_at) VALUES(?,?,?,'10',30,1000,1,1,?,?)", group, fmt.Sprintf("test-mode-%d", i), fmt.Sprintf("Mode %d", i), stamp, stamp)
			if e != nil {
				return e
			}
			plan, e = r.LastInsertId()
			if e != nil {
				return e
			}
			if e = setUnlimitedTerms(ctx, c, "group_plans", plan, m); e != nil {
				return e
			}
			return recordGroupPlanPriceRevision(ctx, c, plan, stamp)
		})
		if err != nil {
			t.Fatal(err)
		}
		id, err := store.checkoutGroupPlan(ctx, 41, plan, group, 1000, fmt.Sprintf("unlimited-test-%d", i), now)
		if err != nil {
			t.Fatal(err)
		}
		again, err := store.checkoutGroupPlan(ctx, 41, plan, group, 1000, fmt.Sprintf("unlimited-test-%d", i), now)
		if err != nil || again != id {
			t.Fatal("replay", err)
		}
		got, err := readUnlimitedTerms(ctx, db, "orders", id)
		if err != nil || got != m {
			t.Fatal(got, m, err)
		}
	}
	bal, err := walletBalance(ctx, db, 41)
	if err != nil || bal != 2000 {
		t.Fatal(bal, err)
	}
}
