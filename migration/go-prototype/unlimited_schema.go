package main

import (
	"context"
	"database/sql"
)

// migrateUnlimitedTerms adds explicit modes. Finite values in existing rows
// retain their meaning. Legacy numeric fields remain valid finite defaults.
func migrateUnlimitedTerms(ctx context.Context, db *sql.DB) error {
	if err := migrateRenewalPlans(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version == 29 {
			return nil
		}
		if version.version != 28 {
			return errConflict
		}
		for _, table := range []string{"shop_plans", "group_plans", "group_plan_price_revisions", "orders", "free_keys", "key_renewals", "go_automation_mandates"} {
			for _, column := range []string{"unlimited_data", "unlimited_validity"} {
				if _, err = c.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+column+" INTEGER NOT NULL DEFAULT 0 CHECK("+column+" IN (0,1))"); err != nil {
					return err
				}
			}
		}
		if _, err = c.ExecContext(ctx, "PRAGMA user_version=29"); err != nil {
			return err
		}
		if err = integrity(ctx, c, "main"); err != nil {
			return err
		}
		_, err = identifySchema(ctx, c, "shop.sqlite3")
		return err
	})
}
