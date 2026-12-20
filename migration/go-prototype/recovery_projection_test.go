package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRecoveryAdditionalProjections(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx, now := context.Background(), time.Now()
	if err := migrateRecovery(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := financeStore{shop: db, security: securityStore{db: admin}}
	if _, err := admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); err != nil {
		t.Fatal(err)
	}
	token, err := s.security.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO topups(id,user_id,amount,proof_file,status,created) VALUES(99001,41,1000,'private-proof','pending','fixture');
 INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES('private-notification',41,'fixture','private-body','fixture');
 INSERT INTO capacity_reservations VALUES('private-operation',7,13,'private-client','private-email','uncertain','fixture','fixture')`)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mountFinance(mux, s, "https://fixture.invalid", func() time.Time { return now }, nil, nil)
	get := func(path string, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "private-") {
			t.Fatal("sensitive projection")
		}
		return w.Body.String()
	}
	for _, kind := range []string{"topup", "notification", "capacity"} {
		if kind == "topup" {
			get("/api/recovery/operations?kind=topup", 403)
			if _, err = admin.Exec("DELETE FROM admin_denied_permissions WHERE permission='wallet'"); err != nil {
				t.Fatal(err)
			}
		}
		get("/api/recovery/operations?kind="+kind, 200)
	}
	get("/api/recovery/operations?kind=topup&state=pending&customer=41", 200)
	if raw := get("/api/recovery/operations?kind=topup&customer=42&after=99000", 200); !strings.Contains(raw, `"items":[]`) {
		t.Fatal(raw)
	}
	get("/api/recovery/operations?kind=topup&state=invalid", 400)
	get("/api/recovery/operations?kind=topup&state=pending&state=approved", 400)
	for _, tc := range []struct{ kind, permission string }{{"topup", "payments"}, {"topup", "wallet"}, {"capacity", "panels"}, {"notification", "payments"}, {"notification", "wallet"}, {"notification", "panels"}} {
		if _, err = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,? FROM admin_accounts WHERE username='fixture-admin'", tc.permission); err != nil {
			t.Fatal(err)
		}
		get("/api/recovery/operations?kind="+tc.kind, 403)
		if _, err = admin.Exec("DELETE FROM admin_denied_permissions WHERE permission=?", tc.permission); err != nil {
			t.Fatal(err)
		}
	}
	var status, hold string
	var attempts int
	if err = db.QueryRow("SELECT status FROM topups WHERE id=99001").Scan(&status); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT state FROM capacity_reservations WHERE operation_id='private-operation'").Scan(&hold); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT attempt_count FROM go_notification_outbox WHERE id='private-notification'").Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || hold != "uncertain" || attempts != 0 {
		t.Fatal("read mutated operational state")
	}
}
