package main

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type mockProvision struct {
	creates, reconciles int
	seen                provisionOperation
	result              provisionResult
}

func (m *mockProvision) Create(_ context.Context, op provisionOperation) (provisionResult, issuedClient) {
	m.creates++
	m.seen = op
	return remoteUnknown, issuedClient{}
}
func (m *mockProvision) Reconcile(_ context.Context, op provisionOperation) (provisionResult, issuedClient) {
	m.reconciles++
	if op.ID != m.seen.ID || op.ClientID != m.seen.ClientID {
		return remoteUnknown, issuedClient{}
	}
	return m.result, issuedClient{ID: op.ClientID, Email: op.Email, SubID: op.SubID, URI: "vless://synthetic", QuotaBytes: op.QuotaBytes, ExpiryMS: op.ExpiryMS, DeviceLimit: op.DeviceLimit}
}

func TestCheckoutAndReconciliation(t *testing.T) {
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
	if err := migrateProvisioningTargets(ctx, shop); err != nil {
		t.Fatal(err)
	}
	s := financeStore{shop: shop, security: securityStore{admin, ""}}
	token, err := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []provisionResult{remoteFailed, remoteSucceeded} {
		id, err := s.checkout(ctx, 41, 9, 3000, string(result), now)
		if err != nil {
			t.Fatal(err)
		}
		duplicate, err := s.checkout(ctx, 41, 9, 3000, string(result), now)
		if err != nil || duplicate != id {
			t.Fatal(duplicate, err)
		}
		if balance, err := walletBalance(ctx, shop, 41); err != nil || balance != 3000 {
			t.Fatal(balance, err)
		}
		remote := &mockProvision{result: result}
		if err := s.processProvision(ctx, "invalid", id, 7, 13, false, remote, now); !errors.Is(err, errInvalid) {
			t.Fatal("unauthorized request", err)
		}
		if err := s.processProvision(ctx, token, id, 7, 13, false, remote, now); err != nil {
			t.Fatal(err)
		}
		if err := s.processProvision(ctx, token, id, 7, 13, false, remote, now); !errors.Is(err, errConflict) {
			t.Fatal("unknown operation retried", err)
		}
		if balance, err := walletBalance(ctx, shop, 41); err != nil || balance != 3000 {
			t.Fatal("unknown outcome released funds", balance, err)
		}
		if _, err := shop.Exec("UPDATE go_provisioning_operations SET state='working' WHERE order_id=?", id); err != nil {
			t.Fatal(err)
		}
		if err := recoverInterruptedProvisioning(ctx, shop, now); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := s.processProvision(ctx, token, id, 0, 0, true, remote, now); err != nil {
				t.Fatal(err)
			}
		}
		if remote.creates != 1 || remote.reconciles != 1 {
			t.Fatal("duplicate remote calls")
		}
		want := int64(3000)
		if result == remoteFailed {
			want = 6000
		} else {
			var count int
			if err := shop.QueryRow("SELECT count(*) FROM orders WHERE id=? AND status='completed' AND client_info IS NOT NULL", id).Scan(&count); err != nil || count != 1 {
				t.Fatal("customer key not visible after settlement", err)
			}
		}
		if balance, err := walletBalance(ctx, shop, 41); err != nil || balance != want {
			t.Fatal(balance, err)
		}
		var ledger int64
		if err := shop.QueryRow("SELECT sum(delta) FROM ledger WHERE user_id=41").Scan(&ledger); err != nil || ledger != want {
			t.Fatal(ledger, err)
		}
	}
	id, err := s.checkout(ctx, 41, 9, 3000, "cancel-before-remote", now)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.cancelReservedOrder(ctx, token, id, now); err != nil {
			t.Fatal(err)
		}
	}
	if balance, err := walletBalance(ctx, shop, 41); err != nil || balance != 3000 {
		t.Fatal(balance, err)
	}
}

func TestRenewalLimitPolicies(t *testing.T) {
	current := renewalSnapshot{Quota: 100, Expiry: 2 * dayMS, Up: 15, Down: 5}
	for data, quota := range map[string]int64{"keep": 100, "add": 130, "replace": 50} {
		for timing, expiry := range map[string]int64{"keep": 2 * dayMS, "add": 5 * dayMS, "replace": 4 * dayMS} {
			got, err := calculateRenewal(current, 30, 3, dayMS, data, timing)
			if err != nil || got != (renewalLimits{quota, expiry}) {
				t.Fatal(data, timing, got, err)
			}
		}
	}
	current.Quota = 0
	if _, err := calculateRenewal(current, 30, 3, dayMS, "add", "replace"); err == nil {
		t.Fatal("unlimited quota had a finite remainder")
	}
	got, err := calculateRenewal(current, 30, 3, dayMS, "replace", "keep")
	if err != nil || got.Quota != 50 {
		t.Fatal(got, err)
	}
}
