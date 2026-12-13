package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const groupPlansDDL = `CREATE TABLE IF NOT EXISTS group_plans (
	id INTEGER PRIMARY KEY,
	group_id INTEGER NOT NULL REFERENCES server_groups(id) ON DELETE RESTRICT,
	source_plan_id INTEGER REFERENCES shop_plans(id) ON DELETE RESTRICT,
	code TEXT NOT NULL CHECK(length(code) BETWEEN 1 AND 40),
	name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 120),
	quota_gb TEXT NOT NULL,
	validity_days INTEGER NOT NULL CHECK(validity_days BETWEEN 1 AND 3650),
	price_mmk INTEGER NOT NULL CHECK(price_mmk BETWEEN 1 AND 1000000000000),
	device_limit INTEGER NOT NULL CHECK(device_limit BETWEEN 1 AND 10000),
	active INTEGER NOT NULL CHECK(active IN (0,1)),
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	UNIQUE(group_id,code),
	UNIQUE(group_id,source_plan_id));
CREATE INDEX IF NOT EXISTS idx_group_plans_active ON group_plans(group_id,active,code,id);
CREATE TABLE IF NOT EXISTS group_plan_audit (
	id INTEGER PRIMARY KEY,
	group_plan_id INTEGER NOT NULL,
	group_id INTEGER NOT NULL,
	actor_account_id INTEGER NOT NULL,
	actor_username TEXT NOT NULL,
	actor_role TEXT NOT NULL CHECK(actor_role IN ('owner','admin')),
	action TEXT NOT NULL,
	details TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_group_plan_audit_scope ON group_plan_audit(group_id,group_plan_id,id);
ALTER TABLE orders ADD COLUMN server_group_id INTEGER REFERENCES server_groups(id) ON DELETE RESTRICT;
ALTER TABLE orders ADD COLUMN group_plan_id INTEGER REFERENCES group_plans(id) ON DELETE RESTRICT;
ALTER TABLE key_renewals ADD COLUMN server_group_id INTEGER REFERENCES server_groups(id) ON DELETE RESTRICT;
ALTER TABLE key_renewals ADD COLUMN group_plan_id INTEGER REFERENCES group_plans(id) ON DELETE RESTRICT;`

// migrateGroupPlans clones configured legacy catalog entries into each existing
// server group. The copy preserves current behavior and source values; no
// default plan or price is invented. All later edits are group-scoped.
func migrateGroupPlans(ctx context.Context, shop *sql.DB) error {
	if err := migrateCleanupReview(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version >= 18 {
			return nil
		}
		if version.version != 17 {
			return fmt.Errorf("group plan migration requires shop schema 17, found %d", version.version)
		}
		if _, err := c.ExecContext(ctx, groupPlansDDL); err != nil {
			return err
		}
		stamp := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO group_plans
			(group_id,source_plan_id,code,name,quota_gb,validity_days,price_mmk,device_limit,active,created_at,updated_at)
			SELECT g.id,p.id,'legacy-'||p.id,p.name,p.quota_gb,p.validity_days,p.price_mmk,p.device_limit,p.active,?,?
			FROM server_groups g CROSS JOIN shop_plans p`, stamp, stamp); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE orders
			SET server_group_id=(SELECT d.group_id FROM allocation_decisions d WHERE d.operation_id=orders.checkout_token)
			WHERE server_group_id IS NULL AND checkout_token IS NOT NULL
			AND EXISTS(SELECT 1 FROM allocation_decisions d WHERE d.operation_id=orders.checkout_token)`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE orders SET group_plan_id=(
			SELECT gp.id FROM group_plans gp WHERE gp.group_id=orders.server_group_id AND gp.source_plan_id=orders.plan_id)
			WHERE server_group_id IS NOT NULL AND plan_id IS NOT NULL
			AND EXISTS(SELECT 1 FROM group_plans gp WHERE gp.group_id=orders.server_group_id AND gp.source_plan_id=orders.plan_id)`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE key_renewals SET server_group_id=coalesce(
			(SELECT o.server_group_id FROM orders o WHERE key_renewals.key_kind='o' AND o.id=key_renewals.key_id),
			(SELECT g.group_id FROM free_key_allocation_groups g WHERE key_renewals.key_kind='f' AND g.free_key_id=key_renewals.key_id),
			(SELECT a.group_id FROM panel_group_assignments a WHERE a.panel_id=key_renewals.panel_id))
			WHERE server_group_id IS NULL`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE key_renewals SET group_plan_id=(
			SELECT gp.id FROM group_plans gp WHERE gp.group_id=key_renewals.server_group_id AND gp.source_plan_id=key_renewals.plan_id)
			WHERE server_group_id IS NOT NULL AND plan_id IS NOT NULL
			AND EXISTS(SELECT 1 FROM group_plans gp WHERE gp.group_id=key_renewals.server_group_id AND gp.source_plan_id=key_renewals.plan_id)`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "PRAGMA user_version=18"); err != nil {
			return err
		}
		updated, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return fmt.Errorf("group plan schema verification failed: %w", err)
		}
		if updated.version != 18 {
			return errors.New("group plan migration did not advance schema")
		}
		return integrity(ctx, c, "main")
	})
}
