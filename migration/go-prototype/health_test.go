package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHealthMigration(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	for range 2 {
		if err := migrateHealth(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	if err := financeTransaction(ctx, db, func(c *sql.Conn) error { return emergencyGuard(ctx, c, 7) }); err != nil {
		t.Fatal(err)
	}
	if !defaultHealth().valid() {
		t.Fatal("invalid defaults")
	}
}

func TestHealthRoutesAndSamples(t *testing.T) {
	dir, db, admin := monitoringFixture(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	if err := migrateHealth(ctx, db); err != nil {
		t.Fatal(err)
	}
	raw, e := os.ReadFile(filepath.Join(os.Getenv("SHOP_PHASE_B_DIR"), "phaseb.json"))
	var f struct{ Key string }
	if e != nil || json.Unmarshal(raw, &f) != nil {
		t.Fatal(e)
	}
	sec := securityStore{admin, f.Key}
	token, e := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if e != nil {
		t.Fatal(e)
	}
	origin := "https://test.invalid"
	mux := applicationRouter(sec, appConfig{origin: origin, finance: db}, func() time.Time { return now })
	call := func(path string, form url.Values, key, site string, want int) string {
		t.Helper()
		method := "GET"
		if form != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, origin+"/api/health"+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", site)
		if key != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: key})
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %d want %d %s", path, res.Code, want, res.Body.String())
		}
		return res.Body.String()
	}
	call("", nil, "", "", 401)
	form := url.Values{"confirm": {"STOP global"}, "reason": {"maintenance"}, "revision": {"0"}}
	call("/global/stop", form, token, origin, 403)
	form.Set("csrf", csrfValue(token))
	call("/global/stop", form, token, "https://other.invalid", 403)
	real := now
	now = time.Unix(59, 0)
	a, e := sec.login(ctx, "fixture-admin", "fixture-only-admin", "287082", now)
	if e != nil {
		t.Fatal(e)
	}
	form.Set("csrf", csrfValue(a))
	call("/global/stop", form, a, origin, 403)
	form.Set("confirm", "STOP 7")
	call("/7/stop", form, a, origin, 204)
	if _, e = admin.Exec("INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'monitoring' FROM admin_accounts WHERE username='fixture-admin'"); e != nil {
		t.Fatal(e)
	}
	call("/7", nil, a, "", 403)
	call("/7/stop", form, a, origin, 403)
	if _, e = admin.Exec("DELETE FROM admin_denied_permissions WHERE permission='monitoring'"); e != nil {
		t.Fatal(e)
	}
	if _, e = admin.Exec("UPDATE admin_session_security SET verified_at=0 WHERE token_hash=?", hashText(a)); e != nil {
		t.Fatal(e)
	}
	now = now.Add(12 * time.Minute)
	form.Set("confirm", "RELEASE 7")
	form.Set("revision", "1")
	call("/7/release", form, a, origin, 403)
	if _, e = admin.Exec("UPDATE admin_accounts SET active=0 WHERE username='fixture-admin'"); e != nil {
		t.Fatal(e)
	}
	call("/7", nil, a, "", 403)
	now = real
	form.Set("csrf", csrfValue(token))
	call("/7/release", form, token, origin, 204)
	form.Set("revision", "0")
	form.Set("confirm", "STOP global")
	for range 2 {
		call("/global/stop", form, token, origin, 204)
	}
	var events []any
	if json.Unmarshal([]byte(call("/global/audit", nil, token, "", 200)), &events) != nil || len(events) != 1 {
		t.Fatal("duplicate stop")
	}
	reopened, e := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw"))
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	if emergencyGuard(ctx, reopened, 7) != errStopped {
		t.Fatal("lost stop")
	}
	form.Set("confirm", "RELEASE global")
	call("/global/release", form, token, origin, 409)
	form.Set("revision", "3")
	call("/global/release", form, token, origin, 204)
	w := monitoringWorker{shop: db, admin: admin, now: func() time.Time { return now }}
	if jobs, err := w.configs(ctx); err != nil || len(jobs) != 1 || jobs[0].id != 7 || jobs[0].interval != 20 {
		t.Fatal(jobs, err)
	}
	p := defaultHealth()
	form.Set("revision", "1")
	form.Set("confirm", "SETTINGS global")
	disabled, _ := json.Marshal(p)
	form.Set("settings", string(disabled))
	call("/global/settings", form, token, origin, 204)
	if jobs, err := w.configs(ctx); err != nil || len(jobs) != 0 {
		t.Fatal("disabled monitoring", jobs, err)
	}
	p.Enabled = true
	p.DetailHours = 1
	data, _ := json.Marshal(p)
	form.Set("revision", "2")
	form.Set("confirm", "SETTINGS global")
	form.Set("settings", "{}")
	call("/global/settings", form, token, origin, 400)
	form.Set("settings", string(data))
	call("/global/settings", form, token, origin, 204)
	form.Set("confirm", "SETTINGS 7")
	form.Set("revision", "1")
	call("/7/settings", form, token, origin, 204)
	jobs, err := w.configs(ctx)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	for i, cpu := range []int{96, 96, 96, 92, 50, 50, 50, 96, 96, 96} {
		now = now.Add(time.Minute)
		host := decodeMonitor([]byte(fmt.Sprintf(`{"sampled_at":%d,"cpu_percent":%d,"cpu_cores":4,"memory":{"used":1,"total":2},"disk":{"used":2,"total":10},"services":{"panel":"up","xray":"up"}}`, now.Unix(), cpu)), now)
		sample := pollResult{config: jobs[0], sample: healthSample{At: now.Unix(), API: "reachable", Host: host}}
		if err := w.recordHealth(ctx, sample); err != nil {
			t.Fatal(err)
		}
		if err := w.recordHealth(ctx, sample); err != errConflict {
			t.Fatal("out of order", err)
		}
		r, e := reportHealth(ctx, db, 7, now)
		if e != nil || !r.Fresh || r.Latest.Host == nil || i == 3 && r.Latest.State != "critical" || i == 6 && r.Latest.State != "healthy" {
			t.Fatal(i, r, e)
		}
	}
	var notices int
	if e = db.QueryRow("SELECT sum(notified) FROM health_events WHERE panel=7").Scan(&notices); e != nil || notices != 2 {
		t.Fatal(notices, e)
	}
	var meanBytes float64
	if e = db.QueryRow("SELECT avg(length(data)) FROM health_samples").Scan(&meanBytes); e != nil {
		t.Fatal(e)
	}
	t.Logf("mean detailed JSON bytes %.1f", meanBytes)
	if _, e = db.Exec(`WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<250) INSERT INTO health_samples SELECT 7, i,'{}' FROM seq`); e != nil {
		t.Fatal(e)
	}
	var page []any
	if json.Unmarshal([]byte(call("/7/samples", nil, token, "", 200)), &page) != nil || len(page) != 240 {
		t.Fatal("unbounded series", len(page))
	}
	for _, path := range []string{"", "/7", "/7/hours", "/7/samples", "/7/alerts"} {
		call(path, nil, token, "", 200)
	}
	now = now.Add(2 * time.Hour)
	if err = w.recordHealth(ctx, pollResult{config: jobs[0], sample: healthSample{At: now.Unix(), API: "rate_limited"}}); err != nil {
		t.Fatal(err)
	}
	if e = db.QueryRow("SELECT count(*) FROM health_samples").Scan(&notices); e != nil || notices != 1 {
		t.Fatal(notices, e)
	}
	if err = invalidateHealth(ctx, db); err != nil {
		t.Fatal(err)
	}
	r, e := reportHealth(ctx, db, 7, now)
	if e != nil || r.Fresh || r.Latest.State != "stale" {
		t.Fatal(e)
	}
}
func TestHealthClassification(t *testing.T) {
	p := defaultHealth()
	var prev healthSample
	for i := 1; i <= 3; i++ {
		s := healthSample{At: int64(100 * i), API: "unreachable"}
		classifyHealth(&s, prev, p)
		up, present := s.Metrics["api_up"]
		if (s.State == "offline") != (i == 3) || !present || up != 0 || len(s.Metrics) != 1 {
			t.Fatal(s)
		}
		prev = s
	}
	if decodeMonitor([]byte("bad"), time.Now()) != nil {
		t.Fatal("malformed agent data")
	}
}

func TestHealthEncryptedRestore(t *testing.T) {
	testHealthRecoveryArchives(t, false)
}

func TestRecoveryEncryptedRestore(t *testing.T) {
	testHealthRecoveryArchives(t, true)
}

func testHealthRecoveryArchives(t *testing.T, recovery bool) {
	ctx := context.Background()
	for _, current := range []bool{false, true} {
		source, dir := copyFixture(t)
		_, live := copyFixture(t)
		open := func(path string) *sql.DB {
			db, e := sql.Open("sqlite", sqliteURI(filepath.Join(path, "shop.sqlite3"), "rw"))
			if e != nil {
				t.Fatal(e)
			}
			t.Cleanup(func() { db.Close() })
			return db
		}
		var meta struct {
			BackupKey string `json:"backup_key"`
		}
		raw, e := os.ReadFile(filepath.Join(source, "phaseb.json"))
		if e != nil || json.Unmarshal(raw, &meta) != nil || meta.BackupKey == "" {
			t.Fatal("fixture unavailable")
		}
		db := open(dir)
		previous, currentMigration := migrateTransferReviews, migrateHealth
		if recovery {
			previous, currentMigration = migrateHealth, migrateRecovery
		}
		if e = previous(ctx, db); e != nil {
			t.Fatal(e)
		}
		if current {
			if e = currentMigration(ctx, db); e != nil {
				t.Fatal(e)
			}
			imposeStop(t, db, 7, true)
			if recovery {
				if _, e = db.Exec(`INSERT INTO recovery_reviews VALUES('renewal',11,1,'deferred');
				INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at) VALUES('renewal',11,1,1,'fixture','defer','awaiting_panel','open','deferred','recovery',100);
				INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES('review:renewal:11:1',41,'recovery_owner','fixture','fixture')`); e != nil {
					t.Fatal(e)
				}
			}
			if recovery {
				if _, e = db.Exec(`INSERT INTO recovery_reviews VALUES('checkout',11,2,'open');
				INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at) VALUES('checkout',11,2,1,'retry-fixture','retry_claim','verified_unstarted','open','open','reserved',101)`); e != nil {
					t.Fatal(e)
				}
			}
			if _, e = db.Exec(`INSERT INTO health_latest VALUES(7,123,1,'{"At":123,"State":"healthy"}')`); e != nil {
				t.Fatal(e)
			}
		}
		before := transferBusinessSnapshot(t, db)
		db.Close()
		pair, e := registeredPair(ctx, dir, true)
		if e != nil {
			t.Fatal(e)
		}
		path := filepath.Join(t.TempDir(), "test.enc")
		if e = writePreRestore(ctx, dir, path, meta.BackupKey, pairFingerprints(pair)); e != nil {
			t.Fatal(e)
		}
		blob, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		db = open(live)
		if e = currentMigration(ctx, db); e != nil {
			t.Fatal(e)
		}
		db.Close()
		restore := func() error { return restorePair(ctx, live, meta.BackupKey, string(blob), nil, nil, nil) }
		if e = restore(); e != nil {
			t.Fatal(current, e)
		}
		db = open(live)
		if recovery {
			var reviews, history, quarantined, version int
			if e = db.QueryRow(`SELECT (SELECT count(*) FROM recovery_reviews WHERE state='deferred'),(SELECT count(*) FROM recovery_history WHERE native_state='recovery'),(SELECT count(*) FROM go_notification_outbox WHERE kind='recovery_owner' AND next_attempt_at='9999-12-31'),user_version FROM pragma_user_version`).Scan(&reviews, &history, &quarantined, &version); e != nil || version != 24 || current != (reviews == 1) || reviews != history || reviews != quarantined {
				t.Fatal("restore recovery metadata", e, version, reviews, history, quarantined)
			}
			var retryClaims int
			if e = db.QueryRow("SELECT count(*) FROM recovery_history WHERE action='retry_claim' AND reason='verified_unstarted' AND at=101").Scan(&retryClaims); e != nil || current != (retryClaims == 1) {
				t.Fatal("restore retry authorization budget", e, retryClaims)
			}
		}
		sample, valid, e := latestHealth(ctx, db, 7)
		if e != nil || valid || current != (sample.At == 123) || before != transferBusinessSnapshot(t, db) {
			t.Fatal("invalid restored snapshot", e)
		}
		active, _, e := stopState(ctx, db, 7)
		if e != nil || active != current {
			t.Fatal("stop state", e)
		}
		imposeStop(t, db, 0, true)
		db.Close()
		if e = restore(); e != errStopped || emergencyGuard(ctx, open(live), 7) != errStopped {
			t.Fatal("restore bypass", e)
		}
	}
}
