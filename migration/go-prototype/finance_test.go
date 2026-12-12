package main

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestFinancialTransactions(t *testing.T) {
	_, dir := copyFixture(t)
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate&_pragma=busy_timeout(3000)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	service := financeStore{shop: shop, security: securityStore{admin, ""}}
	ctx, now := context.Background(), time.Now()
	for i := 0; i < 2; i++ {
		if err := migrateFinance(ctx, shop); err != nil {
			t.Fatal(err)
		}
	}
	token, err := service.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.adjustWallet(ctx, "invalid", "unauthorized", 41, 1, "fixture", now); !errors.Is(err, errInvalid) {
		t.Fatal("unauthorized wallet", err)
	}
	if err := service.adjustWallet(ctx, token, "overflow", 41, 9223372036854775807, "fixture", now); !errors.Is(err, errFunds) {
		t.Fatal("overflow", err)
	}
	for i := 0; i < 2; i++ {
		if err := service.adjustWallet(ctx, token, "same-adjust", 41, 500, "fixture", now); err != nil {
			t.Fatal(err)
		}
	}
	results := make(chan error, 2)
	for _, id := range []string{"deduct-one", "deduct-two"} {
		go func() { results <- service.adjustWallet(ctx, token, id, 41, -5000, "fixture", now) }()
	}
	var completed, insufficient int
	for i := 0; i < 2; i++ {
		if err := <-results; err == nil {
			completed++
		} else if errors.Is(err, errFunds) {
			insufficient++
		} else {
			t.Fatal(err)
		}
	}
	if completed != 1 || insufficient != 1 {
		t.Fatal("deductions did not serialize")
	}
	var account int64
	if err := shop.QueryRow("SELECT id FROM kbzpay_accounts WHERE active=1").Scan(&account); err != nil {
		t.Fatal(err)
	}
	topup, err := service.recordPaymentProof(ctx, 41, account, 250, "proof-one", "fixture-proof", now)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := service.recordPaymentProof(ctx, 41, account, 250, "proof-one", "fixture-proof", now); err != nil || again != topup {
		t.Fatal("duplicate proof", again, err)
	}
	for i := 0; i < 2; i++ {
		go func() { results <- service.decideTopup(ctx, token, topup, true, now) }()
	}
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	balance, err := walletBalance(ctx, shop, 41)
	var sum, actions, notices int64
	if err != nil || balance != 1750 {
		t.Fatal("incorrect wallet", balance, err)
	}
	if err := shop.QueryRow("SELECT sum(delta) FROM ledger WHERE user_id=41").Scan(&sum); err != nil || sum != balance {
		t.Fatal("ledger mismatch", sum, err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM go_financial_actions").Scan(&actions); err != nil || actions != 3 {
		t.Fatal("missing audit", actions, err)
	}
	if err := shop.QueryRow("SELECT count(*) FROM go_financial_notifications").Scan(&notices); err != nil || notices != actions {
		t.Fatal("duplicate notification", notices, err)
	}
	reopened := open("shop.sqlite3")
	queue, err := pendingFinancialNotices(ctx, reopened, 10)
	if err != nil || int64(len(queue)) != notices || queue[0].Customer != 41 {
		t.Fatal("notice not durable", queue, err)
	}
	for _, notice := range queue {
		if err := acknowledgeFinancialNotice(ctx, reopened, notice.ID, now); err != nil {
			t.Fatal(err)
		}
	}
	if queue, err := pendingFinancialNotices(ctx, shop, 10); err != nil || len(queue) != 0 {
		t.Fatal("notice acknowledgement not durable", queue, err)
	}
	rejected, err := service.recordPaymentProof(ctx, 41, account, 250, "proof-two", "fixture-proof", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.decideTopup(ctx, token, rejected, false, now); err != nil {
		t.Fatal(err)
	}
	if err := service.decideTopup(ctx, token, rejected, true, now); !errors.Is(err, errConflict) {
		t.Fatal("rejected top-up approved", err)
	}
	if wallet, err := walletBalance(ctx, shop, 41); err != nil || wallet != balance {
		t.Fatal(wallet, err)
	}
	if err := migratePythonBaseline(ctx, shop, pythonShopSchema); err == nil {
		t.Fatal("Phase C schema unexpectedly accepted as the Python baseline")
	}
}
