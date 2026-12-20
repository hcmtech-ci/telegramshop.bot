//go:build linux

package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func recoverOwnerFromSSH(path string) error {
	terminal, err := os.Stdin.Stat()
	if os.Geteuid() != 0 || err != nil || terminal.Mode()&os.ModeCharDevice == 0 || os.Getenv("SSH_CONNECTION") == "" || !strings.HasPrefix(os.Getenv("SSH_TTY"), "/dev/pts/") {
		return errors.New("Owner recovery requires a privileged interactive SSH session")
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != "admin.sqlite3" {
		return errors.New("specify the absolute path to the existing admin.sqlite3")
	}
	shopPath := os.Getenv("DB_PATH")
	if !filepath.IsAbs(shopPath) || filepath.Dir(filepath.Clean(shopPath)) != filepath.Dir(filepath.Clean(path)) {
		return errors.New("DB_PATH must point to the shop database in the same data directory")
	}
	fmt.Fprint(os.Stderr, "Type RESET OWNER 2FA to revoke Owner sessions and factors: ")
	confirmation := bufio.NewScanner(os.Stdin)
	if !confirmation.Scan() || confirmation.Text() != "RESET OWNER 2FA" {
		return errors.New("Owner recovery cancelled")
	}
	release, err := holdRuntime(context.Background(), filepath.Dir(path))
	if err != nil {
		return err
	}
	defer release()
	if err := checkRestoreState(filepath.Dir(path)); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", sqliteURI(path, "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		return errors.New("could not open Admin database")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := (securityStore{db: db}).resetOwnerFactorOffline(ctx, time.Now()); err != nil {
		return errors.New("Owner factor reset failed")
	}
	return nil
}
