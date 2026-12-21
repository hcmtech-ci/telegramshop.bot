package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestGroupPlansMigrationV18IsAdditiveAndIdempotent(t *testing.T) {
	shop, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateGroupPlans(ctx, shop); err != nil {
		t.Fatal(err)
	}
	version, err := identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil || version.version != 18 || version.fingerprint != groupPlansShopSchema {
		t.Fatal("v18 group-plan fingerprint not registered", version, err)
	}
	var legacyPlans, groups, offers int
	if err := shop.QueryRow("SELECT count(*) FROM shop_plans").Scan(&legacyPlans); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM server_groups").Scan(&groups); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM group_plans").Scan(&offers); err != nil || offers != legacyPlans*groups {
		t.Fatal("legacy offers were not copied once into each group", offers, legacyPlans, groups, err)
	}
	var id int64
	var name, quota string
	var days, price, devices int64
	var active bool
	if err := shop.QueryRow(`SELECT gp.id,gp.name,gp.quota_gb,gp.validity_days,gp.price_mmk,gp.device_limit,gp.active
		FROM group_plans gp JOIN shop_plans p ON p.id=gp.source_plan_id WHERE p.id=9 ORDER BY gp.group_id LIMIT 1`).
		Scan(&id, &name, &quota, &days, &price, &devices, &active); err != nil {
		t.Fatal(err)
	}
	var oldName, oldQuota string
	var oldDays, oldPrice, oldDevices int64
	if err := shop.QueryRow("SELECT name,quota_gb,validity_days,price_mmk,device_limit FROM shop_plans WHERE id=9").Scan(&oldName, &oldQuota, &oldDays, &oldPrice, &oldDevices); err != nil {
		t.Fatal(err)
	}
	if name != oldName || quota != oldQuota || days != oldDays || price != oldPrice || devices != oldDevices {
		t.Fatal("migration changed or invented a legacy plan", name, quota, days, price, devices)
	}
	if _, err := shop.Exec("UPDATE group_plans SET name='Group custom',price_mmk=7777 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if err := migrateGroupPlans(ctx, shop); err != nil {
		t.Fatal("repeated migration failed", err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM group_plans").Scan(&offers); err != nil || offers != legacyPlans*groups {
		t.Fatal("repeated migration duplicated offers", offers, err)
	}
	if err := shop.QueryRow("SELECT name||':'||price_mmk FROM group_plans WHERE id=?", id).Scan(&name); err != nil || name != "Group custom:7777" {
		t.Fatal("repeated migration overwrote group customization", name, err)
	}
}

func TestHistoricalV17StageAdvancesToGroupPlansV18(t *testing.T) {
	_, dir := copyFixture(t)
	ctx := context.Background()
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrateCleanupReview(ctx, db); err != nil {
		t.Fatal(err)
	}
	shopBefore, err := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || shopBefore.version != 17 {
		t.Fatal("fixture is not historical v17", shopBefore, err)
	}
	adminDB, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "ro"))
	if err != nil {
		t.Fatal(err)
	}
	adminVersion, err := identifySchema(ctx, adminDB, "admin.sqlite3")
	_ = adminDB.Close()
	if err != nil {
		t.Fatal(err)
	}
	from := map[string]schemaVersion{"shop.sqlite3": shopBefore, "admin.sqlite3": adminVersion}
	target := map[string]schemaVersion{"shop.sqlite3": {version: 18, fingerprint: groupPlansShopSchema}, "admin.sqlite3": adminVersion}
	if err := advanceStagedPair(ctx, dir, from, target); err != nil {
		t.Fatal("historical staged archive did not migrate", err)
	}
	after, err := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || after.version != 18 || after.fingerprint != groupPlansShopSchema {
		t.Fatal("historical staged archive has wrong v18 fingerprint", after, err)
	}
	var cloned int
	if err := db.QueryRow("SELECT count(*) FROM group_plans").Scan(&cloned); err != nil || cloned < 1 {
		t.Fatal("configured legacy plans were not migrated into group scope", cloned, err)
	}
}
