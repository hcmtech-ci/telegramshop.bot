package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	phaseEPlusCapacity := archive(phaseC, "phase-e-plus-capacity.enc")
	baseline := archive(phaseB, "phase-b.enc")
	python, err := os.ReadFile(filepath.Join(source, "backup.enc"))
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"python": string(python), "phase-b": baseline, "phase-c-finance": finance, "phase-c-checkout": carbon, "phase-d-panels": phaseD, "phase-d-provisioning": phaseDProvisioning, "phase-d-monitoring": phaseDMonitoring, "phase-e-telegram": phaseETelegram, "phase-e-plus-server-groups": phaseEServerGroups, "phase-e-plus-capacity": phaseEPlusCapacity} {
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
			if err != nil || version.version != 12 || version.fingerprint != capacityShopSchema {
				t.Fatal(version, err)
			}
			var wallet, ledger int
			want, operations := 6000, 0
			if name == "phase-c-checkout" || name == "phase-d-panels" || name == "phase-d-provisioning" || name == "phase-d-monitoring" || name == "phase-e-telegram" || name == "phase-e-plus-server-groups" || name == "phase-e-plus-capacity" {
				want, operations = 3000, 1
			}
			if err := db.QueryRow("SELECT balance,(SELECT sum(delta) FROM ledger WHERE user_id=41) FROM users WHERE id=41").Scan(&wallet, &ledger); err != nil || wallet != want || ledger != wallet {
				t.Fatal(wallet, ledger, err)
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
