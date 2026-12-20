package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRecoveryOperationsListing(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx := context.Background()
	now := time.Now()
	if err := migrateRecovery(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := financeStore{shop: db, security: securityStore{db: admin}}
	token, err := store.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mountFinance(mux, store, "https://fixture.invalid", func() time.Time { return now }, nil, nil)
	for i := 0; i < 52; i++ {
		_, err := db.Exec(`INSERT INTO orders(id,user_id,plan,months,devices,amount,status,created) VALUES(?,41,'synthetic',1,1,0,'pending','fixture')`, 10000+i)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,state,updated_at) VALUES(?,?,?,'unknown','fixture')`, "private-operation-"+strconv.Itoa(i), 10000+i, "private-client-"+strconv.Itoa(i))
		if err != nil {
			t.Fatal(err)
		}
	}
	get := func(query, session string, want int) string {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/recovery/operations?"+query, nil)
		if session != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
		}
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("status %d, want %d", out.Code, want)
		}
		return out.Body.String()
	}
	query := "kind=checkout&customer=41&after=9999"
	get(query, "", 401)
	get(query, strings.Repeat("a", 64), 401)
	get(query, strings.Repeat("a", 43), 403)
	get("kind=checkout&customer=41&customer=42", token, 400)
	get("kind=invalid", token, 400)
	// Exercise the production session authorization on every request with a
	// live Admin session. This fixture tests password-only accounts.
	if _, err := admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); err != nil {
		t.Fatal(err)
	}
	a, err := store.security.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if err != nil {
		t.Fatal(err)
	}
	get(query, a, 200)
	for _, permission := range []string{"keys", "renewals", "customers"} {
		if _, err = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,? FROM admin_accounts WHERE username='fixture-admin'", permission); err != nil {
			t.Fatal(err)
		}
		get(query, a, 403)
		if _, err = admin.Exec("DELETE FROM admin_denied_permissions WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin') AND permission=?", permission); err != nil {
			t.Fatal(err)
		}
		get(query, a, 200)
	}
	type page struct {
		Items []struct{ ID, Customer int64 }
		More  bool `json:"has_more"`
	}
	check := func(q string, n int, more bool, first int64) {
		t.Helper()
		raw := get(q, token, 200)
		var p page
		if strings.Contains(raw, "private-") || json.Unmarshal([]byte(raw), &p) != nil || len(p.Items) != n || p.More != more {
			t.Fatal("invalid page or exposed internal identity")
		}
		for i, v := range p.Items {
			if v.ID != first+int64(i) || v.Customer != 41 {
				t.Fatal("unexpected record", v)
			}
		}
	}
	check(query, 50, true, 10000)
	req := httptest.NewRequest("GET", "/api/recovery/overview", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	out := httptest.NewRecorder()
	mux.ServeHTTP(out, req)
	var totals map[string]int64
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &totals) != nil || totals["reconciliation_required"] < 52 {
		t.Fatal("overview", out.Code, out.Body.String())
	}
	check("kind=checkout&after=10049&customer=41", 2, false, 10050)
	check("kind=checkout&after=9999&customer=42", 0, false, 0)
	for _, tc := range []struct {
		query  string
		status int
	}{{"customer=42", 404}, {"customer=41", 200}} {
		req := httptest.NewRequest("GET", "/api/recovery/operations/checkout/10000?"+tc.query, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		if out.Code != tc.status {
			t.Fatal(out.Code, out.Body.String())
		}
		if tc.status == 200 && (!strings.Contains(out.Body.String(), "ambiguous_remote_mutation") || strings.Contains(out.Body.String(), "private-")) {
			t.Fatal("unsafe details")
		}
	}
}

func TestRecoveryCompensationEvidence(t *testing.T) {
	for _, damage := range []string{"missing_debit", "wrong_order", "wrong_customer", "wrong_amount", "uncertain_hold", "concurrent"} {
		t.Run(damage, func(t *testing.T) {
			_, db, admin := monitoringFixture(t)
			ctx, now := context.Background(), time.Now()
			if err := migrateHealth(ctx, db); err != nil {
				t.Fatal(err)
			}
			store := financeStore{shop: db, security: securityStore{db: admin}}
			token, err := store.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
			if err != nil {
				t.Fatal(err)
			}
			id, err := store.checkout(ctx, 41, 9, 3000, "refund-test", now)
			if err != nil {
				t.Fatal(err)
			}
			var op, client string
			if err = db.QueryRow("SELECT operation_id,client_id FROM go_provisioning_operations WHERE order_id=?", id).Scan(&op, &client); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("INSERT INTO capacity_reservations VALUES(?,7,13,?,'fixture','reserved','fixture','fixture')", op, client); err != nil {
				t.Fatal(err)
			}
			damageSQL := map[string]string{
				"missing_debit":  "UPDATE go_financial_actions SET ledger_id=NULL WHERE id=?",
				"wrong_order":    "UPDATE go_financial_actions SET target_id=target_id+1 WHERE id=?",
				"wrong_customer": "UPDATE orders SET user_id=user_id+1 WHERE id=(SELECT target_id FROM go_financial_actions WHERE id=?)",
				"wrong_amount":   "UPDATE orders SET amount=amount+1 WHERE id=(SELECT target_id FROM go_financial_actions WHERE id=?)",
				"uncertain_hold": "UPDATE capacity_reservations SET state='uncertain' WHERE operation_id=?",
			}
			if q := damageSQL[damage]; q != "" {
				if _, err = db.Exec(q, op); err != nil {
					t.Fatal(err)
				}
			}
			start := make(chan struct{})
			results := make(chan error, 2)
			for range 2 {
				go func() { <-start; results <- store.cancelReservedOrder(ctx, token, id, now) }()
			}
			close(start)
			for range 2 {
				err = <-results
				if damage == "concurrent" && err != nil || damage != "concurrent" && err != errConflict {
					t.Fatal(err)
				}
			}
			var balance, credits int
			var hold string
			if err = db.QueryRow("SELECT balance,(SELECT count(*) FROM go_financial_actions WHERE id=?),(SELECT state FROM capacity_reservations WHERE operation_id=?) FROM users WHERE id=41", "finish:"+op, op).Scan(&balance, &credits, &hold); err != nil {
				t.Fatal(err)
			}
			if damage == "concurrent" {
				if balance != 6000 || credits != 1 || hold != "released" {
					t.Fatal(balance, credits, hold)
				}
			} else if balance != 3000 || credits != 0 || hold == "released" {
				t.Fatal(balance, credits, hold)
			}
		})
	}
}
