package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestVersionAwareArchives(t *testing.T) {
	source, phaseB := copyFixture(t)
	_, phaseC := copyFixture(t)
	var fixture struct {
		Key string `json:"backup_key"`
	}
	blob, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(blob, &fixture) != nil {
		t.Fatal("missing backup fixture")
	}
	ctx := context.Background()
	open := func(dir, name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	for _, dir := range []string{phaseB, phaseC} {
		for name, hash := range map[string]string{"shop.sqlite3": pythonShopSchema, "admin.sqlite3": pythonAdminSchema} {
			if err := migratePythonBaseline(ctx, open(dir, name), hash); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := migrateFinance(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	archive := func(dir, name string) string {
		t.Helper()
		pair, err := registeredPair(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), name)
		if err = writePreRestore(ctx, dir, path, fixture.Key, pairFingerprints(pair)); err != nil {
			t.Fatal(err)
		}
		token, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(token)
	}
	finance := archive(phaseC, "phase-c-finance.enc")
	if err := migrateProvisioning(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	phaseCFinance := financeStore{shop: open(phaseC, "shop.sqlite3")}
	if _, err := phaseCFinance.checkout(ctx, 41, 9, 3000, "archived-reservation", time.Now()); err != nil {
		t.Fatal(err)
	}
	var operationID string
	if err := phaseCFinance.shop.QueryRow("SELECT operation_id FROM go_provisioning_operations WHERE state='reserved'").Scan(&operationID); err != nil {
		t.Fatal(err)
	}
	carbon := archive(phaseC, "phase-c-checkout.enc")
	if err := migratePanelAuth(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	phaseD := archive(phaseC, "phase-d-panels.enc")
	if err := migrateProvisioningTargets(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	phaseDProvisioning := archive(phaseC, "phase-d-provisioning.enc")
	if err := migratePanelMonitoring(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	phaseDMonitoring := archive(phaseC, "phase-d-monitoring.enc")
	if err := migrateTelegram(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	phaseETelegram := archive(phaseC, "phase-e-telegram.enc")
	if err := migrateServerGroups(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	phaseEServerGroups := archive(phaseC, "phase-e-plus-server-groups.enc")
	if err := migrateCapacity(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	dbV12 := open(phaseC, "shop.sqlite3")
	if _, err := dbV12.Exec(`
		INSERT INTO server_groups VALUES(301,'fixture-jp','Fixture Japan','JP',42,'paused','fixture','fixture');
		INSERT INTO panel_group_assignments VALUES(7,301,1,'fixture');
		INSERT INTO panel_capacity_limits VALUES(7,33,1,'fixture');
		INSERT INTO inbound_capacity_limits VALUES(7,13,4,1,'fixture');
		INSERT INTO capacity_reservations VALUES
			('fixture-pending',7,13,'pending','','reserved','fixture','fixture'),
			('fixture-observed',7,13,'observed','','observed','fixture','fixture'),
			('fixture-unknown',7,13,'unknown','','uncertain','fixture','fixture');
	`); err != nil {
		t.Fatal(err)
	}

	phaseEPlusCapacity := archive(phaseC, "phase-e-plus-capacity.enc")
	if err := migrateAllocation(ctx, dbV12); err != nil {
		t.Fatal(err)
	}
	if _, err := dbV12.Exec("INSERT INTO panel_allocation_priorities VALUES(7,17); INSERT INTO inbound_allocation_priorities VALUES(7,13,27); INSERT INTO allocation_decisions VALUES('fixture-pending',301,7,13,'fixture'); INSERT INTO free_keys(id,admin_id,user_id,plan,devices,created,duration_days) VALUES(301,1,0,'SG',1,'fixture',30); INSERT INTO redeem_codes(code,admin_id,free_key_id,batch_id,created,is_active,usage_limit,use_count) VALUES('FREE-0123456789',1,301,'fixture','fixture',1,1,0); INSERT INTO free_key_allocation_groups VALUES(301,301)"); err != nil {
		t.Fatal(err)
	}
	phaseAllocation := archive(phaseC, "phase-e-plus-allocation.enc")
	if err := migrateAllocationControls(ctx, dbV12); err != nil {
		t.Fatal(err)
	}
	if _, err := dbV12.Exec("INSERT INTO panel_allocation_controls VALUES(7,'draining'); INSERT INTO inbound_allocation_controls VALUES(7,13,0)"); err != nil {
		t.Fatal(err)
	}
	phaseControls := archive(phaseC, "phase-e-plus-controls.enc")
	if err := migrateCapacityAlerts(ctx, dbV12); err != nil {
		t.Fatal(err)
	}
	if _, err := dbV12.Exec("INSERT INTO capacity_alert_settings VALUES(7,0,55,720); INSERT INTO capacity_alert_state VALUES(7,0,'full','2026-01-01T00:00:00Z','',4); INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES('capacity:7:0:4',901,'capacity_full','synthetic capacity','2026-01-01T00:00:00Z'),('allocation-mode:17:0',901,'allocation_drain_entered','synthetic mode','2026-01-01T00:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	phaseAlerts := archive(phaseC, "phase-e-plus-alerts.enc")
	if err := migrateKeyRetention(ctx, dbV12); err != nil {
		t.Fatal(err)
	}
	if _, err := dbV12.Exec("UPDATE key_retention_policy SET retention_days=17; INSERT INTO key_cleanup_operations(operation_id,key_kind,key_id,panel_id,inbound_id,provisioning_id,expiry_ms,due_ms,state,updated_at) VALUES('fixture-cleanup','order',11,7,13,'fixture-provision',1000,2000,'uncertain','fixture')"); err != nil {
		t.Fatal(err)
	}
	phaseRetention := archive(phaseC, "phase-e-plus-retention.enc")
	if err := migrateCleanupReview(ctx, dbV12); err != nil {
		t.Fatal(err)
	}
	if _, err := dbV12.Exec("INSERT INTO panel_cleanup_policy VALUES(7,'disabled','v3.12.0'); INSERT INTO key_cleanup_reviews VALUES('order',11,'fixture-provision','awaiting_external_verification',1,'fixture'); INSERT INTO key_cleanup_review_events(key_kind,key_id,prior_state,new_state,actor_account_id,created_at) VALUES('order',11,'reviewed','awaiting_external_verification',1,'fixture')"); err != nil {
		t.Fatal(err)
	}
	if _, err := dbV12.Exec("INSERT INTO key_cleanup_operations(operation_id,key_kind,key_id,panel_id,inbound_id,provisioning_id,expiry_ms,due_ms,state,updated_at) VALUES('fixture-retry','free',301,7,13,'fixture-free',1000,2000,'retry_pending','fixture'); INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES('tg-retention:o:11:2000000000000:fixture:1999999999000',41,'telegram_customer:reminder','synthetic retention','fixture')"); err != nil {
		t.Fatal(err)
	}
	phaseReview := archive(phaseC, "phase-e-plus-cleanup-review.enc")
	if err := migrateGroupPlans(ctx, open(phaseC, "shop.sqlite3")); err != nil {
		t.Fatal(err)
	}
	var groupPlanID int64
	if err := open(phaseC, "shop.sqlite3").QueryRow(`INSERT INTO group_plans(group_id,code,name,quota_gb,validity_days,price_mmk,device_limit,active,created_at,updated_at)
		VALUES(301,'custom-fixture','Custom Fixture','12',21,4500,2,1,'fixture','fixture') RETURNING id`).Scan(&groupPlanID); err != nil {
		t.Fatal(err)
	}
	if _, err := open(phaseC, "shop.sqlite3").Exec(`UPDATE orders SET server_group_id=301,group_plan_id=? WHERE id=11;
		UPDATE key_renewals SET server_group_id=301,group_plan_id=? WHERE key_kind='o' AND key_id=11;
		INSERT INTO group_plan_audit(group_plan_id,group_id,actor_account_id,actor_username,actor_role,action,details,created_at)
		VALUES(?,301,1,'fixture-owner','owner','updated','{"fixture":"preserve"}','fixture')`, groupPlanID, groupPlanID, groupPlanID); err != nil {
		t.Fatal(err)
	}
	phaseGroupPlans := archive(phaseC, "phase-e-plus-group-plans.enc")
	baseline := archive(phaseB, "phase-b.enc")
	python, err := os.ReadFile(filepath.Join(source, "backup.enc"))
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"python": string(python), "phase-b": baseline, "phase-c-finance": finance, "phase-c-checkout": carbon, "phase-d-panels": phaseD, "phase-d-provisioning": phaseDProvisioning, "phase-d-monitoring": phaseDMonitoring, "phase-e-telegram": phaseETelegram, "phase-e-plus-server-groups": phaseEServerGroups, "phase-e-plus-capacity": phaseEPlusCapacity, "phase-e-plus-allocation": phaseAllocation, "phase-e-plus-controls": phaseControls, "phase-e-plus-alerts": phaseAlerts, "phase-e-plus-retention": phaseRetention, "phase-e-plus-cleanup-review": phaseReview, "phase-e-plus-group-plans": phaseGroupPlans} {
		t.Run(name, func(t *testing.T) {
			before := filepath.Join(t.TempDir(), "before.enc")
			halt := errors.New("leave marker after committing the versioned restore")
			if err := runJournaledRestore(ctx, phaseC, fixture.Key, token, before, nil, nil, func() error { return halt }); !errors.Is(err, halt) {
				t.Fatal(err)
			}
			pre, err := os.ReadFile(before)
			if err != nil {
				t.Fatal(err)
			}
			status, err := reconcileRestore(ctx, phaseC, fixture.Key, token, string(pre), false, nil)
			if err != nil || !strings.HasSuffix(status, " committed") && !strings.HasSuffix(status, " unchanged") {
				t.Fatal(status, err)
			}
			if _, err := reconcileRestore(ctx, phaseC, fixture.Key, token, string(pre), true, func(string) bool { return true }); err != nil {
				t.Fatal(err)
			}
			db := open(phaseC, "shop.sqlite3")
			version, err := identifySchema(ctx, db, "shop.sqlite3")
			if err != nil || version.version != 18 || version.fingerprint != groupPlansShopSchema {
				t.Fatal(version, err)
			}
			var wallet, ledger int
			want, operations := 6000, 0
			if name == "phase-c-checkout" || name == "phase-d-panels" || name == "phase-d-provisioning" || name == "phase-d-monitoring" || name == "phase-e-telegram" || name == "phase-e-plus-server-groups" || name == "phase-e-plus-capacity" || (name == "phase-e-plus-allocation" || (name == "phase-e-plus-controls" || (name == "phase-e-plus-alerts" || (name == "phase-e-plus-retention" || name == "phase-e-plus-cleanup-review" || name == "phase-e-plus-group-plans")))) {
				want, operations = 3000, 1
			}
			if err := db.QueryRow("SELECT balance,(SELECT sum(delta) FROM ledger WHERE user_id=41) FROM users WHERE id=41").Scan(&wallet, &ledger); err != nil || wallet != want || ledger != wallet {
				t.Fatal(wallet, ledger, err)
			}
			expect := func(query, want string) {
				t.Helper()
				var got string
				if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
					t.Errorf("restore assertion %q: got %q, want %q (error %v)", query, got, want, err)
				}
			}
			expect("SELECT username FROM users WHERE id=41", "sample_customer")
			expect("SELECT note FROM ledger WHERE user_id=41 AND delta=6000", "sample")
			expect("SELECT json_extract(client_info,'$.sub_id') FROM orders WHERE id=11 AND panel_id=7 AND inbound_id=13", "fixture-sub")
			expect("SELECT client_email FROM key_renewals WHERE key_id=11 AND plan_id=9", "fixture-client")
			if operations == 1 {
				expect("SELECT operation_id FROM go_provisioning_operations WHERE state='reserved'", operationID)
			}
			if name == "phase-e-plus-capacity" || (name == "phase-e-plus-allocation" || (name == "phase-e-plus-controls" || (name == "phase-e-plus-alerts" || (name == "phase-e-plus-retention" || name == "phase-e-plus-cleanup-review" || name == "phase-e-plus-group-plans")))) {
				expect("SELECT display_name||':'||country_code||':'||priority||':'||status FROM server_groups WHERE stable_id='fixture-jp'", "Fixture Japan:JP:42:paused")
				expect("SELECT group_id FROM panel_group_assignments WHERE panel_id=7", "301")
				expect("SELECT max_clients FROM panel_capacity_limits WHERE panel_id=7", "33")
				expect("SELECT max_clients FROM inbound_capacity_limits WHERE panel_id=7 AND inbound_id=13", "4")
				expect("SELECT state||':'||client_id FROM capacity_reservations WHERE operation_id='fixture-pending' AND panel_id=7 AND inbound_id=13", "reserved:pending")
				expect("SELECT state||':'||client_id FROM capacity_reservations WHERE operation_id='fixture-observed' AND panel_id=7 AND inbound_id=13", "observed:observed")
				expect("SELECT state||':'||client_id FROM capacity_reservations WHERE operation_id='fixture-unknown' AND panel_id=7 AND inbound_id=13", "uncertain:unknown")
			}
			if name == "phase-e-plus-allocation" || (name == "phase-e-plus-controls" || (name == "phase-e-plus-alerts" || (name == "phase-e-plus-retention" || name == "phase-e-plus-cleanup-review" || name == "phase-e-plus-group-plans"))) {
				expect("SELECT group_id||':'||panel_id||':'||inbound_id FROM allocation_decisions WHERE operation_id='fixture-pending'", "301:7:13")
				expect("SELECT group_id FROM free_key_allocation_groups g JOIN redeem_codes r ON r.free_key_id=g.free_key_id WHERE r.code='FREE-0123456789' AND r.use_count=0", "301")
				expect("SELECT priority FROM panel_allocation_priorities WHERE panel_id=7", "17")
				expect("SELECT priority FROM inbound_allocation_priorities WHERE panel_id=7 AND inbound_id=13", "27")
			} else {
				expect("SELECT count(*) FROM panel_allocation_priorities", "0")
				expect("SELECT count(*) FROM inbound_allocation_priorities", "0")
			}
			if name == "phase-e-plus-controls" || (name == "phase-e-plus-alerts" || (name == "phase-e-plus-retention" || name == "phase-e-plus-cleanup-review" || name == "phase-e-plus-group-plans")) {
				expect("SELECT mode FROM panel_allocation_controls WHERE panel_id=7", "draining")
				expect("SELECT accept_new FROM inbound_allocation_controls WHERE panel_id=7 AND inbound_id=13", "0")
			} else {
				expect("SELECT count(*) FROM panel_allocation_controls", "0")
				expect("SELECT count(*) FROM inbound_allocation_controls", "0")
			}
			if name == "phase-e-plus-alerts" || (name == "phase-e-plus-retention" || name == "phase-e-plus-cleanup-review" || name == "phase-e-plus-group-plans") {
				expect("SELECT warning_clients||':'||cooldown_seconds FROM capacity_alert_settings WHERE panel_id=7 AND inbound_id=0", "55:720")
				expect("SELECT state||':'||sequence FROM capacity_alert_state WHERE panel_id=7 AND inbound_id=0", "full:4")
				expect("SELECT count(*) FROM go_notification_outbox WHERE delivered_at IS NULL AND id IN ('capacity:7:0:4','allocation-mode:17:0')", "2")
			} else {
				expect("SELECT count(*) FROM capacity_alert_settings", "0")
				expect("SELECT count(*) FROM capacity_alert_state", "0")
			}
			if name == "phase-e-plus-retention" || name == "phase-e-plus-cleanup-review" || name == "phase-e-plus-group-plans" {
				expect("SELECT retention_days FROM key_retention_policy WHERE id=1", "17")
				expect("SELECT state||':'||provisioning_id FROM key_cleanup_operations WHERE operation_id='fixture-cleanup'", "uncertain:fixture-provision")
			} else {
				expect("SELECT retention_days FROM key_retention_policy WHERE id=1", "10")
				expect("SELECT count(*) FROM key_cleanup_operations", "0")
			}
			if name == "phase-e-plus-cleanup-review" || name == "phase-e-plus-group-plans" {
				if _, err := db.Exec("UPDATE panel_cleanup_policy SET mode='automatic' WHERE panel_id=7"); err == nil {
					t.Fatal("restored schema allowed unsafe automatic mode")
				}
				expect("SELECT mode||':'||declared_version FROM panel_cleanup_policy WHERE panel_id=7", "disabled:v3.12.0")
				expect("SELECT state FROM key_cleanup_reviews WHERE key_kind='order' AND key_id=11", "awaiting_external_verification")
				expect("SELECT state FROM key_cleanup_operations WHERE operation_id='fixture-retry'", "retry_pending")
				expect("SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'tg-retention:%' AND delivered_at IS NULL", "1")
				for _, kind := range []struct {
					name string
					id   int64
				}{{"o", 11}, {"f", 301}} {
					if err := financeTransaction(ctx, db, func(c *sql.Conn) error { return guardKeyRenewal(ctx, c, kind.name, kind.id, time.Now()) }); !errors.Is(err, errConflict) {
						t.Fatal(kind, err)
					}
				}
				if err := financeTransaction(ctx, db, func(c *sql.Conn) error {
					return validateCapacitySnapshot(ctx, c, remotePanelCapacity{PanelID: 7, ReadAt: time.Now()})
				}); !errors.Is(err, errCapacityUnavailable) {
					t.Fatal(err)
				}
				expect("SELECT count(*) FROM key_cleanup_review_events WHERE key_id=11", "1")
			}
			if name == "phase-e-plus-group-plans" {
				expect("SELECT code||':'||name||':'||quota_gb||':'||validity_days||':'||price_mmk||':'||device_limit FROM group_plans WHERE id="+strconv.FormatInt(groupPlanID, 10), "custom-fixture:Custom Fixture:12:21:4500:2")
				expect("SELECT server_group_id||':'||group_plan_id FROM orders WHERE id=11", "301:"+strconv.FormatInt(groupPlanID, 10))
				expect("SELECT server_group_id||':'||group_plan_id FROM key_renewals WHERE key_kind='o' AND key_id=11", "301:"+strconv.FormatInt(groupPlanID, 10))
				expect("SELECT actor_username||':'||action||':'||json_extract(details,'$.fixture') FROM group_plan_audit WHERE group_plan_id="+strconv.FormatInt(groupPlanID, 10), "fixture-owner:updated:preserve")
			}
			var count int
			if err := db.QueryRow("SELECT count(*) FROM go_provisioning_operations WHERE state='reserved'").Scan(&count); err != nil || count != operations {
				t.Fatal(count, err)
			}
		})
	}
	if err := runJournaledRestore(ctx, phaseB, fixture.Key, carbon, filepath.Join(t.TempDir(), "absent.enc"), nil, nil, nil); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatal("newer archive accepted by older target", err)
	}
	if _, err := open(phaseC, "shop.sqlite3").Exec("PRAGMA user_version=999"); err != nil {
		t.Fatal(err)
	}
	if _, err := registeredPair(ctx, phaseC, true); err == nil {
		t.Fatal("unknown schema version accepted")
	}
}
