package main

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Schema-only Python compatibility definitions. No fixture rows are embedded.
//
//go:embed bootstrap-shop.sql
var bootstrapShop string

//go:embed bootstrap-admin.sql
var bootstrapAdmin string

// bootstrapDatabases creates a new dedicated directory. Existing directories
// are never opened for writing. Failures leave the new directory for review.
func bootstrapDatabases(dir, username, password string, telegramID int64) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Dir(dir) == dir || telegramID <= 0 {
		return errInvalid
	}
	username = strings.ToLower(strings.TrimSpace(username))
	if len(username) < 3 || len(username) > 64 || utf8.RuneCountInString(password) < 15 {
		return errInvalid
	}
	for _, c := range username {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-') {
			return errInvalid
		}
	}
	hash, err := makeAccountHash(password, true)
	if err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return errors.New("data directory must not already exist")
	}
	ctx := context.Background()
	for _, spec := range []struct{ name, ddl, fingerprint string }{
		{"shop.sqlite3", bootstrapShop, pythonShopMonitoringSchema},
		{"admin.sqlite3", bootstrapAdmin, pythonAdminSchema},
	} {
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, spec.name), "rwc")+"&_pragma=foreign_keys(1)")
		if err != nil {
			return err
		}
		err = func() error {
			defer db.Close()
			// Git may check SQL files out with CRLF. SQLite stores the exact
			// DDL text, so normalize before verifying the registered fingerprint.
			if _, err := db.ExecContext(ctx, strings.ReplaceAll(spec.ddl, "\r\n", "\n")); err != nil {
				return err
			}
			if err := migratePythonBaseline(ctx, db, spec.fingerprint); err != nil {
				rows, readErr := catalog(ctx, db, "main")
				if readErr != nil {
					return err
				}
				return fmt.Errorf("schema fingerprint %s: %w", schemaFingerprint(rows), err)
			}
			if spec.name == "admin.sqlite3" {
				var id any
				if telegramID > 0 {
					id = telegramID
				}
				tx, err := db.BeginTx(ctx, nil)
				if err != nil {
					return err
				}
				defer tx.Rollback()
				if _, err = tx.ExecContext(ctx, "INSERT INTO admin_security_policy(id,require_admin_totp) VALUES(1,1)"); err != nil {
					return err
				}
				res, err := tx.ExecContext(ctx, "INSERT INTO admin_accounts(username,password_hash,telegram_id,role,active) VALUES(?,?,?,'owner',1)", username, hash, id)
				if err != nil {
					return err
				}
				account, err := res.LastInsertId()
				if err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "INSERT INTO admin_security_events(account_id,action,created_at) VALUES(?,'owner_bootstrapped',?)", account, time.Now().Unix()); err != nil {
					return err
				}
				return tx.Commit()
			}
			return nil
		}()
		if err != nil {
			return fmt.Errorf("bootstrap %s failed; preserve and inspect the new directory: %w", spec.name, err)
		}
	}
	return nil
}

func bootstrapCLI(args []string) error {
	f := flag.NewFlagSet("init-databases", flag.ContinueOnError)
	dir := f.String("data-dir", "", "new absolute directory")
	owner := f.String("owner", "", "Owner username")
	telegram := f.Int64("telegram-id", 0, "verified Owner Telegram ID")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1030))
	if err != nil || len(raw) > 1028 {
		return errInvalid
	}
	lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
	if len(lines) != 2 || lines[0] != lines[1] || strings.ContainsRune(lines[0], '\r') {
		return errInvalid
	}
	return bootstrapDatabases(*dir, *owner, lines[0], *telegram)
}
