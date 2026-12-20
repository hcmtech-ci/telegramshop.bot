package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestUnlimitedEncryptedRestore(t *testing.T) {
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
	if err = migrateRenewalPlans(ctx, shop); err != nil {
		t.Fatal(err)
	}
	old := systemTestArchive(t, dir, f.Key)
	if err = migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err = shop.Exec("UPDATE group_plans SET unlimited_data=1,unlimited_validity=1 WHERE id=(SELECT min(id) FROM group_plans)"); err != nil {
		t.Fatal(err)
	}
	current := systemTestArchive(t, dir, f.Key)
	target, err := registeredPair(ctx, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		archive string
		mode    bool
	}{{old, false}, {current, true}} {
		stage := t.TempDir()
		from, err := stageRegisteredBackup(ctx, stage, f.Key, tc.archive, nil)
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
		if err != nil || v.version != 29 {
			restored.Close()
			t.Fatal(v, err)
		}
		var n int
		err = restored.QueryRow("SELECT count(*) FROM group_plans WHERE unlimited_data=1 AND unlimited_validity=1").Scan(&n)
		restored.Close()
		if err != nil || (tc.mode && n < 1) || (!tc.mode && n != 0) {
			t.Fatal(n, err)
		}
	}
}
