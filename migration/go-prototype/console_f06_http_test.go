package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConsoleF06NotificationLinks(t *testing.T) {
	for _, key := range []string{"recovery-event:checkout:42:ambiguous", "review:renewal:7:1"} {
		if _, _, ok := notificationOperationRef(key); !ok {
			t.Fatal("valid reference rejected")
		}
	}
	for _, key := range []string{"review:topup:42:1", "recovery-event:checkout:0:ambiguous", "review:checkout:0042:1", "private"} {
		if _, _, ok := notificationOperationRef(key); ok {
			t.Fatal("invalid reference accepted")
		}
	}
	_, db, admin := monitoringFixture(t)
	ctx, now := context.Background(), time.Now()
	if err := migrateRecovery(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := financeStore{shop: db, security: securityStore{db: admin}}
	token, err := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO orders(id,user_id,plan,months,devices,amount,status,created) VALUES(99001,41,'fixture',1,1,0,'pending','fixture');
 INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,state,updated_at) VALUES('synthetic-f06',99001,'synthetic-client','unknown','fixture');
 INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES('recovery-event:checkout:99001:ambiguous',41,'recovery_owner','sensitive fixture body','fixture')`)
	if err != nil {
		t.Fatal(err)
	}
	var row int64
	if err = db.QueryRow("SELECT rowid FROM go_notification_outbox WHERE id='recovery-event:checkout:99001:ambiguous'").Scan(&row); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mountFinance(mux, s, "https://fixture.invalid", func() time.Time { return now }, nil, nil)
	get := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/recovery/operations/notification/"+strconv.FormatInt(row*2, 10), nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		return out
	}
	out := get()
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"related_operation":{"id":99001,"kind":"checkout"}`) || strings.Contains(out.Body.String(), "sensitive fixture") {
		t.Fatal("invalid notification projection", out.Code, out.Body.String())
	}
	_, err = db.Exec(`INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at)
 VALUES('checkout',99001,1,1,'private-request-key','open','evidence_missing','none','open','unknown',?)`, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	audit := func(path string, authenticated bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if authenticated {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		return out
	}
	if result := audit("/api/recovery/audit?kind=checkout&q=evidence", true); result.Code != 200 || !strings.Contains(result.Body.String(), "\"action\":\"open\"") || strings.Contains(result.Body.String(), "private-request-key") {
		t.Fatal("invalid audit projection", result.Code, result.Body.String())
	}
	for _, tc := range []struct {
		path string
		auth bool
		code int
	}{
		{"/api/recovery/operations?kind=checkout&q=xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", true, 400}, {"/api/recovery/audit", false, 401}, {"/api/recovery/audit?kind=topup", true, 400}, {"/api/recovery/audit?actor=-1", true, 400},
	} {
		if out := audit(tc.path, tc.auth); out.Code != tc.code {
			t.Fatal(tc.path, out.Code)
		}
	}

	_, err = db.Exec(`INSERT OR IGNORE INTO users(id,balance) VALUES(41,0); INSERT INTO go_financial_actions(id,kind,target_id,admin_id,amount_mmk,reason,created_at) VALUES('topup:9876','topup',9876,1,100,'fixture','2026-12-18'); INSERT INTO go_financial_notifications(action_id,customer_id,kind,created_at) VALUES('topup:9876',41,'approved','2026-12-18T00:00:00Z');
 INSERT INTO topups(id,user_id,amount,status,created) VALUES(9876,41,100,'approved','fixture')`)
	if err != nil {
		t.Fatal(err)
	}
	var financialRow int64
	if err = db.QueryRow("SELECT rowid FROM go_financial_notifications WHERE action_id='topup:9876'").Scan(&financialRow); err != nil {
		t.Fatal(err)
	}
	financialReq := httptest.NewRequest("GET", "/api/recovery/operations/notification/"+strconv.FormatInt(financialRow*2-1, 10), nil)
	financialReq.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	financialOut := httptest.NewRecorder()
	mux.ServeHTTP(financialOut, financialReq)
	if financialOut.Code != 200 || !strings.Contains(financialOut.Body.String(), `"notification_category":"success"`) || !strings.Contains(financialOut.Body.String(), `"related_operation":{"id":9876,"kind":"topup"}`) {
		t.Fatal("invalid financial notice projection", financialOut.Code, financialOut.Body.String())
	}

	var hasName int
	if err = db.QueryRow("SELECT count(*) FROM pragma_table_info('users') WHERE name='name'").Scan(&hasName); err != nil {
		t.Fatal(err)
	}
	if hasName == 0 {
		if _, err = db.Exec("ALTER TABLE users ADD COLUMN name TEXT"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec("UPDATE users SET name='Synthetic Kyaw' WHERE id=41"); err != nil {
		t.Fatal(err)
	}
	if result := audit("/api/recovery/operations?kind=checkout&q=Synthetic", true); result.Code != 200 || !strings.Contains(result.Body.String(), `"CustomerName":"Synthetic Kyaw"`) {
		t.Fatal("display name search failed", result.Code, result.Body.String())
	}

	if result := audit("/api/recovery/operations?kind=checkout&q=99001", true); result.Code != 200 || !strings.Contains(result.Body.String(), `"ID":99001`) {
		t.Fatal("operation search failed", result.Code, result.Body.String())
	}
	if result := audit("/api/recovery/operations?kind=checkout&q=not-present", true); result.Code != 200 || !strings.Contains(result.Body.String(), `"items":[]`) {
		t.Fatal("operation search leaked unmatched rows", result.Code, result.Body.String())
	}

	req := httptest.NewRequest("GET", "/api/recovery/operations/notification/"+strconv.FormatInt(row*2, 10), nil)
	denied := httptest.NewRecorder()
	mux.ServeHTTP(denied, req)
	if denied.Code != 401 {
		t.Fatal("unauthenticated notification", denied.Code)
	}
}
