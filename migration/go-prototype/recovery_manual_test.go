package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRecoveryManualRetrySettlement(t *testing.T) {
	for _, amount := range []int64{0, 3000} {
		t.Run(fmt.Sprint(amount), func(t *testing.T) {
			_, db, admin := monitoringFixture(t)
			ctx, now := context.Background(), time.Now()
			if e := migrateRecovery(ctx, db); e != nil {
				t.Fatal(e)
			}
			s := financeStore{shop: db, security: securityStore{db: admin}}
			token, e := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
			if e != nil {
				t.Fatal(e)
			}
			customer := int64(41)
			if amount == 0 {
				customer = 99001
			}
			quote := manualIssueQuote{Nonce: "retry-manual", UserID: customer, Name: "Synthetic Customer", Plan: "Synthetic", QuotaGB: "1", Days: 30, Devices: 1, Price: 3000, Amount: amount, PanelID: 7, Inbound: 13}
			issue, e := s.previewManualIssue(ctx, token, quote, now)
			if e != nil {
				t.Fatal(e)
			}
			_, order, _, e := s.reserveManualIssue(ctx, token, issue, now)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = db.Exec(`INSERT INTO capacity_reservations SELECT operation_id,7,13,client_id,client_email,'reserved','fixture','fixture' FROM go_provisioning_operations WHERE order_id=?; INSERT INTO recovery_reviews VALUES('manual',?,1,'open')`, order, order); e != nil {
				t.Fatal(e)
			}
			s.capacity = &capacityService{shop: db, read: func(context.Context, int64) (remotePanelCapacity, error) {
				return remotePanelCapacity{PanelID: 7, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
			}}
			provider := &manualProvision{}
			for range 2 {
				if e = s.retryUnstarted(ctx, token, "manual", order, strings.Repeat("m", 43), provider, now); e != nil {
					t.Fatal(e)
				}
			}
			var state string
			var balance int64
			if e = db.QueryRow("SELECT status FROM manual_key_issues WHERE id=?", issue).Scan(&state); e != nil {
				t.Fatal(e)
			}
			if e = db.QueryRow("SELECT balance FROM users WHERE id=?", customer).Scan(&balance); e != nil {
				t.Fatal(e)
			}
			expected := int64(0)
			if amount > 0 {
				expected = 6000 - amount
			}
			if state != "issued" || balance != expected || provider.calls != 1 {
				t.Fatal(state, balance, provider.calls)
			}
		})
	}
}
