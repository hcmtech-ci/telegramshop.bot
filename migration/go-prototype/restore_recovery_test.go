package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJournaledRestoreRecovery(t *testing.T) {
	for _, scenario := range []string{"committed", "rolled-back", "partial", "ambiguous", "wrong archive"} {
		t.Run(scenario, func(t *testing.T) {
			source, dir := copyFixture(t)
			var fixture struct {
				BackupKey string `json:"backup_key"`
				Schemas   map[string]string
			}
			raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
			if err != nil || json.Unmarshal(raw, &fixture) != nil {
				t.Fatal("invalid fixture")
			}
			incoming, err := os.ReadFile(filepath.Join(source, "backup.enc"))
			if err != nil {
				t.Fatal(err)
			}
			exec := func(file, statement string) {
				t.Helper()
				db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, file), "rw"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			exec("shop.sqlite3", "UPDATE users SET balance=123 WHERE id=41")
			exec("admin.sqlite3", "INSERT INTO admin_security_events(account_id,action,created_at) VALUES(NULL,'fixture-only',12)")
			backupPath := filepath.Join(dir, "pre-restore.enc")
			ctx := context.Background()
			interruption := errors.New("interruption after commit")
			var before, after func() error
			if scenario == "rolled-back" {
				before = func() error { return interruption }
			} else {
				after = func() error { return interruption }
			}
			if err := runJournaledRestore(ctx, dir, fixture.BackupKey, string(incoming), backupPath, fixture.Schemas, before, after); !errors.Is(err, interruption) {
				t.Fatal(err)
			}
			backup, err := os.ReadFile(backupPath)
			if err != nil {
				t.Fatal(err)
			}
			want := scenario
			switch scenario {
			case "partial":
				exec("shop.sqlite3", "UPDATE users SET balance=123 WHERE id=41")
			case "ambiguous":
				exec("shop.sqlite3", "UPDATE users SET balance=456 WHERE id=41")
			case "wrong archive":
				backup[0] ^= 1
				want = "unresolved"
			}
			status, _ := reconcileRestore(ctx, dir, fixture.BackupKey, string(incoming), string(backup), false, nil)
			if !strings.HasSuffix(status, want) || checkRestoreState(dir) == nil {
				t.Fatalf("diagnostic: %s", status)
			}
			if scenario == "partial" {
				killRecoveryChild(t, dir)
				if checkRestoreState(dir) == nil {
					t.Fatal("interrupted rewind cleared the marker")
				}
			}
			status, err = reconcileRestore(ctx, dir, fixture.BackupKey, string(incoming), string(backup), true, func(string) bool { return true })
			if scenario == "ambiguous" || scenario == "wrong archive" {
				if err == nil || checkRestoreState(dir) == nil {
					t.Fatal("unresolved operation unlocked startup")
				}
				return
			}
			if scenario == "partial" {
				want = "rolled-back"
			}
			if err != nil || !strings.HasSuffix(status, want) || checkRestoreState(dir) != nil {
				t.Fatalf("recovery: %s %v", status, err)
			}
			status, err = reconcileRestore(ctx, dir, fixture.BackupKey, string(incoming), string(backup), true, func(string) bool { t.Fatal("completed operation requested confirmation again"); return false })
			if err != nil || !strings.Contains(status, "already resolved") {
				t.Fatalf("repeat: %s %v", status, err)
			}
		})
	}
}

func killRecoveryChild(t *testing.T, dir string) {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^TestRecoveryProcessChild$")
	child.Env = append(os.Environ(), "SHOP_RECOVERY_TEST_TARGET="+dir)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- child.Wait() }()
	defer child.Process.Kill()
	deadline := time.After(15 * time.Second)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-finished:
			t.Fatalf("rewind child exited before the interruption: %v", err)
		case <-deadline:
			t.Fatal("rewind child did not reach its interruption point")
		case <-ticker.C:
			if _, err := os.Stat(filepath.Join(dir, "rewind-in-progress")); err == nil {
				if err := child.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				if err := <-finished; err == nil {
					t.Fatal("rewind child was not interrupted")
				}
				return
			}
		}
	}
}

func TestRecoveryProcessChild(t *testing.T) {
	dir := os.Getenv("SHOP_RECOVERY_TEST_TARGET")
	if dir == "" {
		return
	}
	source := os.Getenv("SHOP_PHASE_B_DIR")
	var fixture struct {
		Key string `json:"backup_key"`
	}
	data, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(data, &fixture) != nil {
		t.Fatal("invalid fixture")
	}
	incoming, err := os.ReadFile(filepath.Join(source, "backup.enc"))
	if err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(filepath.Join(dir, "pre-restore.enc"))
	if err != nil {
		t.Fatal(err)
	}
	status, err := reconcileWithHook(context.Background(), dir, fixture.Key, string(incoming), string(backup), true, func(string) bool { return true }, func() error {
		if err := os.WriteFile(filepath.Join(dir, "rewind-in-progress"), nil, 0600); err != nil {
			return err
		}
		time.Sleep(30 * time.Second)
		return errors.New("rewind process was not terminated")
	})
	t.Fatal(status, err)
}

func TestNonPrivilegedRestoreOperator(t *testing.T) {
	if restoreOperator(1000, "linux") || restoreOperator(0, "windows") {
		t.Fatal("unauthorized operator allowed")
	}
}
