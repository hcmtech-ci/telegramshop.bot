package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

var databaseNames = []string{"shop.sqlite3", "admin.sqlite3"}

func sqliteURI(path, mode string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p, RawQuery: "mode=" + mode}).String()
}

type schemaRow struct {
	Kind, Name, Table string
	SQL               sql.NullString
}
type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func catalog(ctx context.Context, db queryer, schema string) ([]schemaRow, error) {
	rows, err := db.QueryContext(ctx, "SELECT type,name,tbl_name,sql FROM "+schema+".sqlite_schema WHERE substr(name,1,7) != 'sqlite_' ORDER BY type,name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []schemaRow
	for rows.Next() {
		var row schemaRow
		if err := rows.Scan(&row.Kind, &row.Name, &row.Table, &row.SQL); err != nil {
			return nil, err
		}
		allowedTrigger := row.Kind == "trigger" && (row.Name == "capacity_reservation_event_insert" || row.Name == "capacity_reservation_event_update") && row.Table == "capacity_reservations"
		if (row.Kind != "table" && row.Kind != "index" && !allowedTrigger) || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(row.SQL.String)), "CREATE VIRTUAL") {
			return nil, errInvalid
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func integrity(ctx context.Context, db queryer, alias string) error {
	for _, check := range []string{"integrity_check", "foreign_key_check"} {
		rows, err := db.QueryContext(ctx, "PRAGMA "+alias+"."+check)
		if err != nil {
			return err
		}
		next := rows.Next()
		var value string
		if check == "integrity_check" {
			if !next || rows.Scan(&value) != nil || value != "ok" || rows.Next() {
				rows.Close()
				return errInvalid
			}
		} else if next {
			rows.Close()
			return errInvalid
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func validatePair(ctx context.Context, live, stage string) error {
	for _, name := range databaseNames {
		left, err := sql.Open("sqlite", sqliteURI(filepath.Join(live, name), "ro"))
		if err != nil {
			return err
		}
		right, err := sql.Open("sqlite", sqliteURI(filepath.Join(stage, name), "ro"))
		if err != nil {
			left.Close()
			return err
		}
		expected, e1 := catalog(ctx, left, "main")
		actual, e2 := catalog(ctx, right, "main")
		err = integrity(ctx, right, "main")
		left.Close()
		right.Close()
		if e1 != nil || e2 != nil || err != nil || len(expected) == 0 || !reflect.DeepEqual(expected, actual) {
			return errInvalid
		}
	}
	return nil
}

// restoreFixture is offline-only code. Its callers must provide a disposable,
// exclusively owned fixture directory. It is intentionally not an HTTP route or CLI.
func restoreFixture(ctx context.Context, live, key, token string, expected map[string]string,
	beforeCommit func() error) error {
	return restorePair(ctx, live, key, token, expected, nil, beforeCommit)
}

func restorePair(ctx context.Context, live, key, token string, expected map[string]string,
	betweenDatabases, beforeCommit func() error) error {
	return restorePairWithBackup(ctx, live, key, token, expected, nil, betweenDatabases, beforeCommit)
}

func restorePairWithBackup(ctx context.Context, live, key, token string, expected map[string]string,
	preBackup, betweenDatabases, beforeCommit func() error) error {
	return restoreTransaction(ctx, live, key, token, expected, preBackup, betweenDatabases, beforeCommit, false, nil, nil)
}

func restoreTransaction(ctx context.Context, live, key, token string, expected map[string]string,
	preBackup, betweenDatabases, beforeCommit func() error, exact bool, beforeWrite, evidence func(*sql.Conn) error) error {
	stage, err := os.MkdirTemp(filepath.Dir(live), "shop-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	archivePair, err := stageRegisteredBackup(ctx, stage, key, token, expected)
	if err != nil {
		return err
	}
	livePair, err := registeredPair(ctx, live, true)
	if err != nil {
		return err
	}
	if exact {
		if !reflect.DeepEqual(archivePair, livePair) {
			return errors.New("pre-restore backup schema differs from live recovery pair")
		}
	} else if err := advanceStagedPair(ctx, stage, archivePair, livePair); err != nil {
		return err
	}
	if livePair["shop.sqlite3"].version >= 19 {
		if err := prepareAutomationAfterRestore(ctx, stage, time.Now().UTC()); err != nil {
			return fmt.Errorf("could not quarantine automation for fresh restore validation: %w", err)
		}
	}
	if livePair["shop.sqlite3"].version >= 21 {
		if err := preparePanelSyncAfterRestore(ctx, stage, time.Now().UTC()); err != nil {
			return fmt.Errorf("could not invalidate restored panel synchronization evidence: %w", err)
		}
	}
	if err := validatePair(ctx, live, stage); err != nil {
		return err
	}
	if preBackup != nil {
		if err := preBackup(); err != nil {
			return fmt.Errorf("pre-restore backup failed: %w", err)
		}
	}
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(live, "shop.sqlite3"), "rw"))
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	for _, attachment := range []struct{ alias, path, mode string }{
		{"accounts", filepath.Join(live, "admin.sqlite3"), "rw"},
		{"incoming_shop", filepath.Join(stage, "shop.sqlite3"), "ro"},
		{"incoming_admin", filepath.Join(stage, "admin.sqlite3"), "ro"},
	} {
		if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS "+attachment.alias, sqliteURI(attachment.path, attachment.mode)); err != nil {
			return err
		}
	}
	for _, alias := range []string{"main", "accounts"} {
		var mode string
		if err := conn.QueryRowContext(ctx, "PRAGMA "+alias+".journal_mode=DELETE").Scan(&mode); err != nil || mode != "delete" {
			return errors.New("offline rollback journals required")
		}
		if _, err := conn.ExecContext(ctx, "PRAGMA "+alias+".synchronous=FULL"); err != nil {
			return err
		}
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF; PRAGMA trusted_schema=OFF; BEGIN EXCLUSIVE"); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	if !exact && livePair["shop.sqlite3"].version >= 23 {
		// A normal restore must never implicitly release a live restriction.
		var removed bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM main.emergency_events e
 WHERE e.active=1 AND e.id=(SELECT max(id) FROM main.emergency_events WHERE scope=e.scope)
 AND coalesce((SELECT active FROM incoming_shop.emergency_events WHERE scope=e.scope ORDER BY id DESC LIMIT 1),0)=0)`).Scan(&removed); err != nil {
			return err
		}
		if removed {
			return errStopped
		}
	}
	if beforeWrite != nil {
		if err := beforeWrite(conn); err != nil {
			return err
		}
	}
	if !exact {
		for _, stmt := range []string{
			"CREATE TEMP TABLE local_owner AS SELECT * FROM accounts.admin_accounts WHERE role='owner' AND active=1",
			"CREATE TEMP TABLE local_factor AS SELECT secret_enc,last_counter FROM accounts.account_factors WHERE account_id=(SELECT id FROM local_owner)",
			"CREATE TEMP TABLE local_codes AS SELECT code_hash FROM accounts.account_recovery_codes WHERE account_id=(SELECT id FROM local_owner)",
		} {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		if livePair["shop.sqlite3"].version >= 26 {
			if _, err := conn.ExecContext(ctx, "CREATE TEMP TABLE local_owner_profile AS SELECT display_name,avatar_png,updated_at FROM main.console_account_profiles WHERE account_id=(SELECT id FROM local_owner)"); err != nil {
				return err
			}
		}
		var owners int
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM local_owner").Scan(&owners); err != nil || owners != 1 {
			return errInvalid
		}
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM incoming_admin.admin_accounts WHERE role='owner'").Scan(&owners); err != nil || owners != 1 {
			return errInvalid
		}
	}

	// Copying reservations during restore must not manufacture lifecycle events.
	// The verified trigger definitions are restored in the same transaction;
	// rollback restores them automatically if any step fails.
	var reservationTriggers []string
	if livePair["shop.sqlite3"].version >= 25 {
		for _, name := range []string{"capacity_reservation_event_insert", "capacity_reservation_event_update"} {
			var definition string
			if err := conn.QueryRowContext(ctx, "SELECT sql FROM main.sqlite_schema WHERE type='trigger' AND name=?", name).Scan(&definition); err != nil {
				return err
			}
			reservationTriggers = append(reservationTriggers, definition)
			if _, err := conn.ExecContext(ctx, "DROP TRIGGER main."+quoteIdentifier(name)); err != nil {
				return err
			}
		}
	}
	for _, pair := range [][2]string{{"main", "incoming_shop"}, {"accounts", "incoming_admin"}} {
		rows, err := catalog(ctx, conn, pair[0])
		if err != nil {
			return err
		}
		names := []string{}
		for _, row := range rows {
			if row.Kind == "table" {
				names = append(names, row.Name)
			}
		}
		var sequence int
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM "+pair[0]+".sqlite_schema WHERE name='sqlite_sequence'").Scan(&sequence); err != nil {
			return err
		}
		if sequence == 1 {
			names = append(names, "sqlite_sequence")
		}
		for _, name := range names {
			table := quoteIdentifier(name)
			if _, err := conn.ExecContext(ctx, "DELETE FROM "+pair[0]+"."+table); err != nil {
				return err
			}
			if !exact && pair[0] == "accounts" && restoreOmit(name) {
				continue
			}
			if _, err := conn.ExecContext(ctx, "INSERT INTO "+pair[0]+"."+table+" SELECT * FROM "+pair[1]+"."+table); err != nil {
				return err
			}
		}
		if pair[0] == "main" && betweenDatabases != nil {
			if err := betweenDatabases(); err != nil {
				return err
			}
		}
	}
	if !exact {
		for _, stmt := range []string{
			`UPDATE accounts.admin_accounts SET (username,password_hash,telegram_id,active,created_at,updated_at)=
   (SELECT username,password_hash,telegram_id,active,created_at,updated_at FROM local_owner) WHERE role='owner'`,
			"DELETE FROM accounts.account_factors WHERE account_id=(SELECT id FROM accounts.admin_accounts WHERE role='owner')",
			"INSERT INTO accounts.account_factors SELECT a.id,f.secret_enc,f.last_counter FROM accounts.admin_accounts a CROSS JOIN local_factor f WHERE a.role='owner'",
			"INSERT INTO accounts.account_recovery_codes SELECT a.id,c.code_hash FROM accounts.admin_accounts a CROSS JOIN local_codes c WHERE a.role='owner'",
		} {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		if livePair["shop.sqlite3"].version >= 26 {
			// The local Owner identity survives a normal restore. Its profile
			// must survive too, even when the archived Owner has a different ID.
			if _, err := conn.ExecContext(ctx, "DELETE FROM main.console_account_profiles WHERE account_id=(SELECT id FROM accounts.admin_accounts WHERE role='owner')"); err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, "INSERT INTO main.console_account_profiles(account_id,display_name,avatar_png,updated_at) SELECT a.id,p.display_name,p.avatar_png,p.updated_at FROM accounts.admin_accounts a CROSS JOIN local_owner_profile p WHERE a.role='owner'"); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, "UPDATE accounts.account_factors SET last_counter=max(last_counter,?)", time.Now().Unix()/30); err != nil {
			return err
		}
	}
	for _, definition := range reservationTriggers {
		if _, err := conn.ExecContext(ctx, definition); err != nil {
			return err
		}
	}
	for _, alias := range []string{"main", "accounts"} {
		if err := integrity(ctx, conn, alias); err != nil {
			return fmt.Errorf("restored %s failed integrity: %w", alias, err)
		}
	}
	if beforeCommit != nil {
		if err := beforeCommit(); err != nil {
			return err
		}
	}
	if evidence != nil {
		if err := evidence(conn); err != nil {
			return err
		}
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return err
}

func quoteIdentifier(name string) string { return "\"" + strings.ReplaceAll(name, "\"", "\"\"") + "\"" }
func restoreOmit(name string) bool {
	switch name {
	case "admin_sessions", "admin_session_security", "factor_enrollments", "account_recovery_codes", "admin_auth_limits":
		return true
	}
	return false
}
