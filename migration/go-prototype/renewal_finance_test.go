package main

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type mockRenewal struct {
	writes, reads int
	outcome       provisionResult
	before        renewalEvidence
	corruptFirst  bool
}

func (m *mockRenewal) Read(context.Context, renewalOperation) (renewalEvidence, error) {
	return m.before, nil
}
func (m *mockRenewal) Update(context.Context, renewalOperation, renewalDecision) (provisionResult, renewalEvidence) {
	m.writes++
	return remoteUnknown, renewalEvidence{}
}
func (m *mockRenewal) Compare(_ context.Context, _ renewalOperation, d renewalDecision) (provisionResult, renewalEvidence) {
	m.reads++
	observed := d.Before
	observed.Snapshot.Quota, observed.Snapshot.Expiry = d.Target.Quota, d.Target.Expiry
	if m.corruptFirst && m.reads == 1 {
		observed.Identity = "different-client"
	}
	return m.outcome, observed
}

func TestRenewalFinancialRecovery(t *testing.T) {
	for _, outcome := range []provisionResult{remoteSucceeded, remoteFailed} {
		t.Run(string(outcome), func(t *testing.T) {
			_, dir := copyFixture(t)
			shop, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw"))
			if err != nil {
				t.Fatal(err)
			}
			defer shop.Close()
			admin, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw")+"&_txlock=immediate")
			if err != nil {
				t.Fatal(err)
			}
			defer admin.Close()
			ctx, now := context.Background(), time.Now()
			if err := migrateFinance(ctx, shop); err != nil {
				t.Fatal(err)
			}
			s := financeStore{shop: shop, security: securityStore{admin, ""}}
			token, err := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
			if err != nil {
				t.Fatal(err)
			}
			var id int64
			var client string
			if err := shop.QueryRow("SELECT id FROM key_renewals WHERE key_id=11").Scan(&id); err != nil {
				t.Fatal(err)
			}
			if err := shop.QueryRow("SELECT client_info FROM orders WHERE id=11").Scan(&client); err != nil {
				t.Fatal(err)
			}
			remote := &mockRenewal{outcome: outcome, before: renewalEvidence{"same-client", renewalSnapshot{Quota: 30 << 30, Expiry: now.UnixMilli() + dayMS, Up: 16, Down: 32}}, corruptFirst: outcome == remoteSucceeded}
			if err := s.processRenewal(ctx, token, id, "add", "keep", false, remote, now); err != nil {
				t.Fatal(err)
			}
			if err := s.processRenewal(ctx, token, id, "add", "keep", false, remote, now); !errors.Is(err, errConflict) {
				t.Fatal("uncertain renewal retried", err)
			}
			if bal, err := walletBalance(ctx, shop, 41); err != nil || bal != 3000 {
				t.Fatal(bal, err)
			}
			if _, err := shop.Exec("UPDATE key_renewals SET status='reserved' WHERE id=?", id); err != nil {
				t.Fatal(err)
			}
			if err := recoverInterruptedRenewals(ctx, shop); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 3; i++ {
				if err := s.processRenewal(ctx, token, id, "", "", true, remote, now); err != nil {
					t.Fatal(err)
				}
			}
			var state, after string
			if err := shop.QueryRow("SELECT status FROM key_renewals WHERE id=?", id).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if err := shop.QueryRow("SELECT client_info FROM orders WHERE id=11").Scan(&after); err != nil || after != client {
				t.Fatal("original key was modified", err)
			}
			want, wantState, reads := int64(3000), "complete", 2
			if outcome == remoteFailed {
				want, wantState, reads = 6000, "refunded", 1
			}
			if bal, err := walletBalance(ctx, shop, 41); err != nil || bal != want || state != wantState || remote.writes != 1 || remote.reads != reads {
				t.Fatal(bal, state, remote.writes, remote.reads, err)
			}
		})
	}
}
