package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConsoleHistoryMigrationAtomic(t *testing.T) {
	_, db, _ := monitoringFixture(t)
	ctx := context.Background()
	if err := migrateRecovery(ctx, db); err != nil {
		t.Fatal(err)
	}
	interrupted := errors.New("synthetic interruption")
	err := financeTransaction(ctx, db, func(c *sql.Conn) error {
		if _, e := c.ExecContext(ctx, consoleHistoryDDL); e != nil {
			return e
		}
		return interrupted
	})
	if !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	v, e := identifySchema(ctx, db, "shop.sqlite3")
	if e != nil || v.version != 24 {
		t.Fatal(v, e)
	}
	if _, e = db.Exec("INSERT INTO capacity_reservations VALUES('legacy',7,13,'fixture','','reserved','fixture','fixture')"); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if e = migrateConsoleHistory(ctx, db); e != nil {
			t.Fatal(e)
		}
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM capacity_reservation_events").Scan(&n); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if _, e = db.Exec("UPDATE capacity_reservations SET state='uncertain',updated_at='later' WHERE operation_id='legacy'"); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT count(*) FROM capacity_reservation_events WHERE prior_state='reserved' AND state='uncertain'").Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	err = financeTransaction(ctx, db, func(c *sql.Conn) error {
		if _, e := c.ExecContext(ctx, "UPDATE capacity_reservations SET state='released' WHERE operation_id='legacy'"); e != nil {
			return e
		}
		return interrupted
	})
	if !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	if e = db.QueryRow("SELECT count(*) FROM capacity_reservation_events").Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
}

func TestConsoleHistoryAccessAndUnread(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx := context.Background()
	now := time.Now()
	if e := migrateConsoleHistory(ctx, db); e != nil {
		t.Fatal(e)
	}
	if _, e := admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); e != nil {
		t.Fatal(e)
	}
	if _, e := admin.Exec("DELETE FROM admin_denied_permissions WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); e != nil {
		t.Fatal(e)
	}
	sec := securityStore{db: admin}
	owner, e := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if e != nil {
		t.Fatal(e)
	}
	other, e := sec.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= 65; i++ {
		if _, e = db.Exec("INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES(?,41,'fixture','private fixture body','2026-01-01T00:00:00Z')", "fixture-"+strconv.Itoa(i)); e != nil {
			t.Fatal(e)
		}
	}
	const origin = "https://fixture.invalid"
	mux := http.NewServeMux()
	mountFinance(mux, financeStore{shop: db, security: sec}, origin, func() time.Time { return now }, nil, nil)
	call := func(method, path, token, from string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", from)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	count := func(token, filter string) int {
		t.Helper()
		w := call("GET", "/api/console/notifications"+filter, token, origin, nil)
		var v struct {
			Unread int
			Items  []struct {
				ID   int64
				Read bool
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || strings.Contains(w.Body.String(), "private fixture body") {
			t.Fatal(w.Code, w.Body.String())
		}
		return v.Unread
	}
	if count(owner, "") != 65 || count(other, "") != 65 {
		t.Fatal("incorrect initial count")
	}
	var row int64
	if e = db.QueryRow("SELECT rowid*2 FROM go_notification_outbox WHERE id='fixture-1'").Scan(&row); e != nil {
		t.Fatal(e)
	}
	path := "/api/console/notifications/" + strconv.FormatInt(row, 10) + "/read"
	form := url.Values{"csrf": {csrfValue(owner)}, "read": {"true"}}
	if call("POST", path, owner, "https://evil.invalid", form).Code != 403 || call("POST", path, owner, origin, url.Values{"read": {"true"}}).Code != 403 || call("GET", "/api/console/notifications", "", origin, nil).Code != 401 {
		t.Fatal("request protection")
	}
	for range 2 {
		if w := call("POST", path, owner, origin, form); w.Code != 204 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if count(owner, "") != 64 || count(other, "") != 65 || count(owner, "?read=unread") != 64 {
		t.Fatal("read isolation or count")
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM console_notification_reads").Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	form.Set("read", "false")
	if call("POST", path, owner, origin, form).Code != 204 || count(owner, "") != 65 {
		t.Fatal("mark unread")
	}

	if _, e = db.Exec("INSERT INTO capacity_reservations VALUES('fixture-event',7,13,'fixture-client','','reserved','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z'); UPDATE capacity_reservations SET state='uncertain',updated_at='2026-01-02T00:00:00Z' WHERE operation_id='fixture-event'; INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,created_at) VALUES(7,13,1,'private-name','owner','limit_changed','2026-01-01T00:00:00Z'); INSERT INTO topups(id,user_id,amount,status,created) VALUES(99001,41,100,'approved','2026-01-01T00:00:00Z'); INSERT INTO go_financial_actions(id,kind,target_id,admin_id,amount_mmk,reason,created_at) VALUES('topup:99001','topup',99001,1,100,'private reason','2026-01-02T00:00:00Z')"); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct{ path, needle string }{
		{"/api/console/audit?source=capacity&actor=1", "limit_changed"},
		{"/api/console/reservation-history", "uncertain"},
		{"/api/console/evidence/topup/99001", "submitted"},
	} {
		w := call("GET", tc.path, owner, origin, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.needle) || strings.Contains(w.Body.String(), "private") {
			t.Fatal(tc.path, w.Code, w.Body.String())
		}
	}

	if _, e = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'panels' FROM admin_accounts WHERE username='fixture-admin'"); e != nil {
		t.Fatal(e)
	}
	if call("GET", "/api/console/notifications", other, origin, nil).Code != 403 || call("GET", "/api/console/reservation-history", other, origin, nil).Code != 403 {
		t.Fatal("revoked permission")
	}
	for _, path := range []string{"/api/console/audit", "/api/console/reservation-history", "/api/console/evidence/capacity/1", "/api/console/evidence/topup/1", "/api/console/evidence/notification/2"} {
		w := call("GET", path, owner, origin, nil)
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
	}
}

func TestConsoleHistoryEncryptedRestore(t *testing.T) {
	dir, db, _ := monitoringFixture(t)
	ctx := context.Background()
	source, _ := copyFixture(t)
	raw, e := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Key string `json:"backup_key"`
	}
	if json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("fixture")
	}
	if e = migrateRecovery(ctx, db); e != nil {
		t.Fatal(e)
	}
	archive := func() string {
		t.Helper()
		pair, e := registeredPair(ctx, dir, true)
		if e != nil {
			t.Fatal(e)
		}
		path := filepath.Join(t.TempDir(), "backup.enc")
		if e = writePreRestore(ctx, dir, path, fixture.Key, pairFingerprints(pair)); e != nil {
			t.Fatal(e)
		}
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	old := archive()
	if e = migrateConsoleHistory(ctx, db); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO capacity_reservations VALUES('fixture-hold',7,13,'fixture-client','','reserved','fixture','fixture'); UPDATE capacity_reservations SET state='uncertain' WHERE operation_id='fixture-hold'; INSERT INTO console_notification_reads VALUES(1,'outbox','fixture-notice',123)"); e != nil {
		t.Fatal(e)
	}
	current := archive()
	if _, e = db.Exec("UPDATE capacity_reservations SET state='released' WHERE operation_id='fixture-hold'; DELETE FROM console_notification_reads"); e != nil {
		t.Fatal(e)
	}
	for _, token := range []string{current, old} {
		if e = runJournaledRestore(ctx, dir, fixture.Key, token, filepath.Join(t.TempDir(), "before.enc"), nil, nil, nil); e != nil {
			t.Fatal(e)
		}
		v, e := identifySchema(ctx, db, "shop.sqlite3")
		if e != nil || v.version != 25 {
			t.Fatal(v, e)
		}
		var events, reads int
		if e = db.QueryRow("SELECT (SELECT count(*) FROM capacity_reservation_events),(SELECT count(*) FROM console_notification_reads)").Scan(&events, &reads); e != nil {
			t.Fatal(e)
		}
		if token == current && (events != 2 || reads != 1) || token == old && (events != 0 || reads != 0) {
			t.Fatal("unexpected restored events or reads", events, reads)
		}
	}
}

func TestConsoleHistoryInterruptedProcess(t *testing.T) {
	if path := os.Getenv("CONSOLE_MIGRATION_CHILD_DB"); path != "" {
		db, e := sql.Open("sqlite", sqliteURI(path, "rw"))
		if e != nil {
			os.Exit(78)
		}
		_ = financeTransaction(context.Background(), db, func(c *sql.Conn) error {
			if _, e := c.ExecContext(context.Background(), consoleHistoryDDL); e != nil {
				os.Exit(78)
			}
			os.Exit(77)
			return nil
		})
		os.Exit(78)
	}
	dir, db, _ := monitoringFixture(t)
	ctx := context.Background()
	if e := migrateRecovery(ctx, db); e != nil {
		t.Fatal(e)
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(exe, "-test.run=^TestConsoleHistoryInterruptedProcess$")
	cmd.Env = append(os.Environ(), "CONSOLE_MIGRATION_CHILD_DB="+filepath.Join(dir, "shop.sqlite3"))
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 77 {
		t.Fatal("child did not interrupt transaction", err)
	}
	v, e := identifySchema(ctx, db, "shop.sqlite3")
	if e != nil || v.version != 24 {
		t.Fatal(v, e)
	}
	if e = migrateConsoleHistory(ctx, db); e != nil {
		t.Fatal(e)
	}
	v, e = identifySchema(ctx, db, "shop.sqlite3")
	if e != nil || v.version != 25 {
		t.Fatal(v, e)
	}
}
