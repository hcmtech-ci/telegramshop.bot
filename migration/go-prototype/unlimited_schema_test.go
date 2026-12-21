package main

import (
	"context"
	"database/sql"
	"testing"
)

func TestUnlimitedSchemaMigration(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateRenewalPlans(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := migrateUnlimitedTerms(ctx, db); err != nil {
		t.Fatal(err)
	}
	v, err := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || v.version != 29 {
		t.Fatal(v, err)
	}
	if err = migrateUnlimitedTerms(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err = integrity(ctx, db, "main"); err != nil {
		t.Fatal(err)
	}
}

func TestUnlimitedSchemaFingerprint(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateRenewalPlans(ctx, db); err != nil {
		t.Fatal(err)
	}
	err := financeTransaction(ctx, db, func(c *sql.Conn) error {
		for _, table := range []string{"shop_plans", "group_plans", "group_plan_price_revisions", "orders", "free_keys", "key_renewals", "go_automation_mandates"} {
			for _, column := range []string{"unlimited_data", "unlimited_validity"} {
				if _, err := c.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+column+" INTEGER NOT NULL DEFAULT 0 CHECK("+column+" IN (0,1))"); err != nil {
					return err
				}
			}
		}
		rows, err := catalog(ctx, c, "main")
		if err != nil {
			return err
		}
		t.Log("proposed v29 catalog fingerprint", schemaFingerprint(rows))
		return errConflict
	})
	if err != errConflict {
		t.Fatal(err)
	}
}
