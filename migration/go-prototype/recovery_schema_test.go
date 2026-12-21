package main

import (
	"context"
	"testing"
)

func TestRecoveryMigration(t *testing.T) {
	_, db, _ := monitoringFixture(t)
	for range 2 {
		if e := migrateRecovery(context.Background(), db); e != nil {
			t.Fatal(e)
		}
	}
}
