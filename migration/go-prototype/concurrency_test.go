package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConcurrentFactorConsumption(t *testing.T) {
	source, dir := copyFixture(t)
	restoreFixtureFromPythonArchive(t, source, dir)
	var fixture struct {
		Key          string `json:"key"`
		RecoveryCode string `json:"recovery_code"`
	}
	raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(raw, &fixture) != nil || fixture.Key == "" || fixture.RecoveryCode == "" {
		t.Fatal("missing factor fixture")
	}
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw")+"&_txlock=immediate&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	if _, err := db.Exec(`DELETE FROM admin_auth_limits`); err != nil {
		t.Fatal("could not reset synthetic rate-limit state", err)
	}
	store := securityStore{db, fixture.Key}
	for label, input := range map[string]string{"TOTP": "287082", "recovery": fixture.RecoveryCode} {
		t.Run(label, func(t *testing.T) {
			ready := make(chan struct{})
			results := make(chan error, 2)
			for i := 0; i < 2; i++ {
				go func() {
					<-ready
					_, err := store.login(context.Background(), "fixture-admin", "fixture-only-admin", input, time.Unix(59, 0))
					results <- err
				}()
			}
			close(ready)
			var successes int
			for i := 0; i < 2; i++ {
				err := <-results
				if err == nil {
					successes++
				} else if !errors.Is(err, errInvalid) {
					t.Fatal("factor attempt failed unexpectedly", err)
				}
			}
			if successes != 1 {
				t.Fatalf("factor was accepted %d times", successes)
			}
		})
	}
}
