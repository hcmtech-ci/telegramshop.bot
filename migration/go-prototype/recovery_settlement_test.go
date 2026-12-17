package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestRecoveryRemoteCompensation(t *testing.T) {
	for _, kind := range []string{"provision", "renewal"} {
		for _, scenario := range []string{"missing", "identity", "customer", "amount", "ambiguous", "concurrent"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				_, db, admin := monitoringFixture(t)
				ctx, now := context.Background(), time.Now()
				if err := migrateHealth(ctx, db); err != nil {
					t.Fatal(err)
				}
				s := financeStore{shop: db, security: securityStore{db: admin}}
				token, err := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
				if err != nil {
					t.Fatal(err)
				}
				outcome := remoteFailed
				if scenario == "ambiguous" {
					outcome = remoteUnknown
				}
				var action string
				var settle func() error
				var mutations func() int
				if kind == "renewal" {
					var id int64
					if err = db.QueryRow("SELECT id FROM key_renewals WHERE key_id=11").Scan(&id); err != nil {
						t.Fatal(err)
					}
					action = fmt.Sprintf("renewal:%d", id)
					m := &mockRenewal{outcome: outcome, before: renewalEvidence{"synthetic", renewalSnapshot{Quota: 1 << 30, Expiry: now.UnixMilli() + dayMS}}}
					err = s.processRenewal(ctx, token, id, "add", "keep", false, m, now)
					settle = func() error { return s.processRenewal(ctx, token, id, "", "", true, m, now) }
					mutations = func() int { return m.writes }
				} else {
					id, e := s.checkout(ctx, 41, 9, 3000, "settlement", now)
					if e != nil {
						t.Fatal(e)
					}
					m := &mockProvision{result: outcome}
					err = s.processProvision(ctx, token, id, 7, 13, false, m, now)
					action = m.seen.ID
					settle = func() error { return s.processProvision(ctx, token, id, 0, 0, true, m, now) }
					mutations = func() int { return m.creates }
				}
				if err != nil {
					t.Fatal(err)
				}
				// Break only the synthetic action-to-debit association. Keep the
				// actual wallet and original ledger entry unchanged.
				damage := map[string]string{
					"missing":  "UPDATE go_financial_actions SET ledger_id=NULL WHERE id=?",
					"identity": "UPDATE go_financial_actions SET target_id=target_id+1 WHERE id=?",
					"amount":   "UPDATE go_financial_actions SET amount_mmk=amount_mmk+1 WHERE id=?",
					"customer": "UPDATE go_financial_actions SET ledger_id=(SELECT max(id) FROM ledger WHERE user_id=42) WHERE id=?",
				}[scenario]
				if scenario == "customer" {
					if _, err = db.Exec("INSERT INTO ledger(user_id,delta,note,admin_id,created) VALUES(42,-3000,'synthetic',0,'fixture')"); err != nil {
						t.Fatal(err)
					}
				}
				if damage != "" {
					if _, err = db.Exec(damage, action); err != nil {
						t.Fatal(err)
					}
				}
				var entries int
				if err = db.QueryRow("SELECT count(*) FROM ledger WHERE user_id=41").Scan(&entries); err != nil {
					t.Fatal(err)
				}
				wantBalance := int64(3000)
				switch scenario {
				case "concurrent":
					start := make(chan struct{})
					done := make(chan error, 2)
					for range 2 {
						go func() { <-start; done <- settle() }()
					}
					close(start)
					for range 2 {
						if e := <-done; e != nil && !errors.Is(e, errConflict) {
							t.Fatal(e)
						}
					}
					if e := settle(); e != nil {
						t.Fatal(e)
					}
					wantBalance = 6000
					entries++
				case "ambiguous":
					if err := settle(); err != nil {
						t.Fatal(err)
					}
				default:
					if err := settle(); !errors.Is(err, errConflict) {
						t.Fatal("refund without matching debit", err)
					}
				}
				balance, e := walletBalance(ctx, db, 41)
				var count int
				if err = db.QueryRow("SELECT count(*) FROM ledger WHERE user_id=41").Scan(&count); err != nil {
					t.Fatal(err)
				}
				if e != nil || balance != wantBalance || entries != count || mutations() != 1 {
					t.Fatal(balance, count, entries, mutations(), e)
				}
			})
		}
	}
}
