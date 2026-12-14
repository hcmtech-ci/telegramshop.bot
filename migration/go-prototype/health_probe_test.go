package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestHealthProbe(t *testing.T) {
	_, db, _ := monitoringFixture(t)
	ctx := context.Background()
	p, e := readPanel(ctx, db, 7)
	if e != nil {
		t.Fatal(e)
	}
	var count, code atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != "GET" || r.URL.Path != "/panel/api/server/status" {
			t.Error("wrong endpoint")
		}
		status := code.Load()
		if status == 0 {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(int(status))
		w.Write([]byte(`{"success":true,"obj":{"uptime":50}}`))
	}))
	defer server.Close()
	base, _ := url.Parse(server.URL)
	client := &xuiClient{base: base, http: server.Client(), requests: make(chan struct{}, 1)}
	worker := monitoringWorker{shop: db, panels: panelStore{db: db}, now: time.Now, panelCache: &panelReadCache{clients: map[int64]cachedPanelClient{7: {p.revision(), client}}}, monitors: &monitorReads{cache: map[int64]cachedMonitor{}, slots: make(chan struct{}, 2)}}
	for _, tc := range []struct {
		code   int32
		status string
	}{{200, "reachable"}, {429, "rate_limited"}, {401, "credentials"}, {404, "unsupported"}, {0, "unreachable"}} {
		code.Store(tc.code)
		if tc.code == 0 {
			client.http.Timeout = 100 * time.Millisecond
		}
		before := count.Load()
		start := time.Now()
		s := worker.probe(ctx, panelMonitoringConfig{id: 7}).sample
		t.Log(tc.status, time.Since(start))
		if s.API != tc.status || s.Host != nil || count.Load() != before+1 {
			t.Fatal(s, count.Load())
		}
	}
	if e = migrateHealth(ctx, db); e != nil {
		t.Fatal(e)
	}
	policy := defaultHealth()
	worker.probe(ctx, panelMonitoringConfig{id: 7, policy: &policy})
	if count.Load() != 5 {
		t.Fatal("disabled probe")
	}
}

type stopInFlight struct {
	*mockProvision
	stop func()
}

func (m stopInFlight) Create(ctx context.Context, op provisionOperation) (provisionResult, issuedClient) {
	m.stop()
	return m.mockProvision.Create(ctx, op)
}
func TestEmergencyInFlight(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx, now := context.Background(), time.Now()
	if e := migrateHealth(ctx, db); e != nil {
		t.Fatal(e)
	}
	s := financeStore{shop: db, security: securityStore{admin, ""}}
	token, e := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if e != nil {
		t.Fatal(e)
	}
	id, e := s.checkout(ctx, 41, 9, 3000, "stop-dispatch", now)
	if e != nil {
		t.Fatal(e)
	}
	m := stopInFlight{&mockProvision{result: remoteFailed}, func() { imposeStop(t, db, 7, true) }}
	run := func(reconcile bool) error { return s.processProvision(ctx, token, id, 7, 13, reconcile, m, now) }
	imposeStop(t, db, 7, true)
	if e = run(false); e != errStopped || m.creates != 0 {
		t.Fatal(e)
	}
	imposeStop(t, db, 7, false)
	if e = run(false); e != nil || m.creates != 1 {
		t.Fatal(e)
	}
	if b, e := walletBalance(ctx, db, 41); e != nil || b != 3000 {
		t.Fatal("ambiguous debit", b, e)
	}
	for range 2 {
		if e = run(true); e != nil {
			t.Fatal(e)
		}
	}
	if b, e := walletBalance(ctx, db, 41); e != nil || b != 6000 || m.creates != 1 || m.reconciles != 1 {
		t.Fatal("compensation", b, e)
	}
}

func TestEmergencyReleaseEvidence(t *testing.T) {
	_, db, _ := monitoringFixture(t)
	ctx := context.Background()
	if e := migrateHealth(ctx, db); e != nil {
		t.Fatal(e)
	}
	op := provisionOperation{ID: "retained", ClientID: "test", PanelID: 7, InboundID: 13, Customer: 41}
	if _, e := db.Exec(`INSERT INTO capacity_reservations VALUES('retained',7,13,'test','','reserved','fixture','fixture'); UPDATE capacity_defaults SET max_inbound_clients=1`); e != nil {
		t.Fatal(e)
	}
	imposeStop(t, db, 7, true)
	count := 0
	s := capacityService{shop: db, read: func(context.Context, int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{PanelID: 7, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true, Count: count}}}, nil
	}}
	if _, e := s.afterRelease(ctx, 7); e != errStopped {
		t.Fatal(e)
	}
	imposeStop(t, db, 7, false)
	check := func(v releaseCheck) error {
		return financeTransaction(ctx, db, func(c *sql.Conn) error { return v.verify(ctx, c, op) })
	}
	v, e := s.afterRelease(ctx, 7)
	if e != nil {
		t.Fatal(e)
	}
	if e = check(v); e != nil {
		t.Fatal(e)
	}
	imposeStop(t, db, 0, true)
	imposeStop(t, db, 0, false)
	if e = check(v); e != errConflict {
		t.Fatal(e)
	}
	count = 1
	v, e = s.afterRelease(ctx, 7)
	if e != nil {
		t.Fatal(e)
	}
	if e = check(v); e != errCapacityFull {
		t.Fatal(e)
	}
	var state string
	if e = db.QueryRow("SELECT state FROM capacity_reservations WHERE operation_id='retained'").Scan(&state); e != nil || state != "reserved" {
		t.Fatal(e, state)
	}
}
