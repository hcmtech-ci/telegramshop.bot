package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRenewalSchemaMigration(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateBotSettings(ctx, db); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := db.QueryRow("SELECT count(*) FROM key_renewal_events").Scan(&before); err != nil {
		t.Fatal(err)
	}
	// A rolled-back DDL transaction must leave the v27 catalog intact.
	err := financeTransaction(ctx, db, func(c *sql.Conn) error {
		if _, e := c.ExecContext(ctx, "CREATE TABLE interrupted_renewal_test(id INTEGER)"); e != nil {
			return e
		}
		return errConflict
	})
	if !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	v, err := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || v.version != 27 {
		t.Fatal(v, err)
	}
	for i := 0; i < 2; i++ {
		if err = migrateRenewalPlans(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	v, err = identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || v.version != 28 {
		t.Fatal(v, err)
	}
	var after int
	if err = db.QueryRow("SELECT count(*) FROM key_renewal_events").Scan(&after); err != nil || before != after {
		t.Fatal(before, after, err)
	}
	if err = integrity(ctx, db, "main"); err != nil {
		t.Fatal(err)
	}
}

func TestCustomGroupRenewalSettlement(t *testing.T) {
	shop, adminPath := capacityFixture(t)
	ctx, now := context.Background(), time.Now().UTC()
	if err := migrateRenewalPlans(ctx, shop); err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("sqlite", sqliteURI(adminPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	finance := financeStore{shop: shop, security: securityStore{admin, ""}}
	token, err := finance.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) VALUES(1,?,?)", financeReauthEvent(token), now.Unix()); err != nil {
		t.Fatal(err)
	}
	var group, source int64
	if err = shop.QueryRow("SELECT id FROM server_groups WHERE stable_id='sg'").Scan(&group); err != nil {
		t.Fatal(err)
	}
	if err = shop.QueryRow("SELECT id FROM group_plans WHERE group_id=? AND source_plan_id=9", group).Scan(&source); err != nil {
		t.Fatal(err)
	}
	var custom int64
	if err = shop.QueryRow("INSERT INTO group_plans(group_id,code,name,quota_gb,validity_days,price_mmk,device_limit,active,created_at,updated_at) VALUES(?,'custom-test','Custom test','12',21,1500,2,1,'test','test') RETURNING id", group).Scan(&custom); err != nil {
		t.Fatal(err)
	}
	if err = financeTransaction(ctx, shop, func(c *sql.Conn) error { return recordGroupPlanPriceRevision(ctx, c, custom, "test") }); err != nil {
		t.Fatal(err)
	}
	if _, err = shop.Exec("UPDATE users SET balance=10000 WHERE id=41"); err != nil {
		t.Fatal(err)
	}
	for i, plan := range []int64{source, custom} {
		client := issuedClient{ID: "synthetic-renewal", Email: "renewal-test@example.test", QuotaBytes: 10 << 30, ExpiryMS: now.Add(24 * time.Hour).UnixMilli(), DeviceLimit: 2}
		raw, _ := json.Marshal(client)
		result, e := shop.Exec("INSERT INTO orders(user_id,plan,months,devices,amount,status,created,client_info,panel_id,inbound_id,quota_gb,validity_days,price_mmk,device_limit,checkout_token,server_group_id,group_plan_id) VALUES(41,'Synthetic',0,2,3000,'completed',?,?,7,13,'10',30,3000,2,?,?,?)", automationNow(now), string(raw), automationNow(now)+string(rune('a'+i)), group, source)
		if e != nil {
			t.Fatal(e)
		}
		key, _ := result.LastInsertId()
		var price int64
		if e = shop.QueryRow("SELECT price_mmk FROM group_plans WHERE id=?", plan).Scan(&price); e != nil {
			t.Fatal(e)
		}
		id, created, e := requestGroupPlanRenewalRecord(ctx, shop, 41, "order", key, plan, price, now)
		if e != nil || !created {
			t.Fatal(id, created, e)
		}
		again, created, e := requestGroupPlanRenewalRecord(ctx, shop, 41, "order", key, plan, price, now)
		if e != nil || created || again != id {
			t.Fatal(again, created, e)
		}
		var legacy sql.NullInt64
		if e = shop.QueryRow("SELECT plan_id FROM key_renewals WHERE id=?", id).Scan(&legacy); e != nil || legacy.Valid != (i == 0) {
			t.Fatal(legacy, e)
		}
		before, e := walletBalance(ctx, shop, 41)
		if e != nil {
			t.Fatal(e)
		}
		remote := &automationRenewalMock{before: renewalEvidence{Identity: "synthetic-renewal", Snapshot: renewalSnapshot{Quota: 10 << 30, Expiry: now.Add(24 * time.Hour).UnixMilli(), Up: 12, Down: 34}}, outcome: remoteSucceeded}
		if e = finance.processRenewal(ctx, token, id, "add", "add", false, remote, now); e != nil {
			t.Fatal(e)
		}
		if e = finance.processRenewal(ctx, token, id, "add", "add", false, remote, now); e != nil {
			t.Fatal(e)
		}
		after, e := walletBalance(ctx, shop, 41)
		if e != nil || before-after != price || remote.updates != 1 {
			t.Fatal(before, after, price, remote.updates, e)
		}
	}
}

func TestRenewalSchemaEncryptedRestore(t *testing.T) {
	dir, shop, _ := monitoringFixture(t)
	ctx := context.Background()
	source, _ := copyFixture(t)
	raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Key string `json:"backup_key"`
	}
	if json.Unmarshal(raw, &f) != nil {
		t.Fatal("fixture")
	}
	if err = migrateBotSettings(ctx, shop); err != nil {
		t.Fatal(err)
	}
	old := systemTestArchive(t, dir, f.Key)
	if err = migrateRenewalPlans(ctx, shop); err != nil {
		t.Fatal(err)
	}
	current := systemTestArchive(t, dir, f.Key)
	target, err := registeredPair(ctx, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, archive := range []string{old, current} {
		stage := t.TempDir()
		from, err := stageRegisteredBackup(ctx, stage, f.Key, archive, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = advanceStagedPair(ctx, stage, from, target); err != nil {
			t.Fatal(err)
		}
		restored, err := sql.Open("sqlite", sqliteURI(filepath.Join(stage, "shop.sqlite3"), "ro"))
		if err != nil {
			t.Fatal(err)
		}
		v, err := identifySchema(ctx, restored, "shop.sqlite3")
		restored.Close()
		if err != nil || v.version != 28 {
			t.Fatal(v, err)
		}
	}
}
