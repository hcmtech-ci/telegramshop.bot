package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// migrateRenewalPlans makes the legacy source plan optional. Group-only
// offers retain their real group_plan_id without inventing a source plan.
func migrateRenewalPlans(ctx context.Context, db *sql.DB) error {
	if err := migrateBotSettings(ctx, db); err != nil {
		return err
	}
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	// SQLite requires foreign keys disabled outside the transaction when
	// rebuilding a referenced table. Check all references before committing.
	if _, err = c.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	defer c.ExecContext(context.Background(), "PRAGMA foreign_keys=ON")
	if _, err = c.ExecContext(ctx, "PRAGMA busy_timeout=3000; BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer c.ExecContext(context.Background(), "ROLLBACK")
	v, err := identifySchema(ctx, c, "shop.sqlite3")
	if err != nil {
		return err
	}
	if v.version >= 28 {
		return nil
	}
	if v.version != 27 {
		return errConflict
	}
	var ddl string
	if err = c.QueryRowContext(ctx, "SELECT sql FROM sqlite_schema WHERE type='table' AND name='key_renewals'").Scan(&ddl); err != nil {
		return err
	}
	if strings.Count(ddl, "plan_id INTEGER NOT NULL") != 1 || strings.Count(ddl, "key_renewals") != 1 {
		return errConflict
	}
	rows, err := c.QueryContext(ctx, "SELECT sql FROM sqlite_schema WHERE tbl_name='key_renewals' AND type='index' AND sql IS NOT NULL ORDER BY name")
	if err != nil {
		return err
	}
	var indexes []string
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			rows.Close()
			return err
		}
		indexes = append(indexes, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var seq int64
	if err = c.QueryRowContext(ctx, "SELECT seq FROM sqlite_sequence WHERE name='key_renewals'").Scan(&seq); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ddl = strings.Replace(ddl, "key_renewals", "key_renewals_v28", 1)
	ddl = strings.Replace(ddl, "plan_id INTEGER NOT NULL", "plan_id INTEGER", 1)
	for _, statement := range []string{ddl, "INSERT INTO key_renewals_v28 SELECT * FROM key_renewals", "DROP TABLE key_renewals", "ALTER TABLE key_renewals_v28 RENAME TO key_renewals"} {
		if _, err = c.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if _, err = c.ExecContext(ctx, "UPDATE sqlite_sequence SET seq=max(seq,?) WHERE name='key_renewals'", seq); err != nil {
		return err
	}
	for _, index := range indexes {
		if _, err = c.ExecContext(ctx, index); err != nil {
			return err
		}
	}
	if _, err = c.ExecContext(ctx, "PRAGMA user_version=28"); err != nil {
		return err
	}
	if err = integrity(ctx, c, "main"); err != nil {
		return err
	}
	if _, err = identifySchema(ctx, c, "shop.sqlite3"); err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, "COMMIT")
	return err
}
