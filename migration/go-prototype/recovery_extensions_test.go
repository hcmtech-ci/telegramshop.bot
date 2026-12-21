package main

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRecoveryEventNotificationsAndProvenance(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx, now := context.Background(), time.Now()
	if e := migrateRecovery(ctx, db); e != nil {
		t.Fatal(e)
	}
	if _, e := admin.Exec("UPDATE admin_accounts SET telegram_id=901 WHERE role='owner'"); e != nil {
		t.Fatal(e)
	}
	_, e := db.Exec(`INSERT INTO orders(id,user_id,created) VALUES(99001,41,'fixture');
 INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,state,updated_at) VALUES('private-operation',99001,'private-client','unknown','fixture');
 INSERT INTO recovery_reviews VALUES('checkout',99001,1,'open');
 INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at) VALUES('checkout',99001,1,1,'fixture','open','financial_conflict','none','open','unknown',1)`)
	if e != nil {
		t.Fatal(e)
	}
	start := make(chan struct{})
	done := make(chan error, 4)
	for range 4 {
		go func() {
			<-start
			w := monitoringWorker{shop: db, admin: admin, now: func() time.Time { return now }}
			done <- w.recoveryNotifications(ctx)
		}()
	}
	close(start)
	for range 4 {
		if e = <-done; e != nil {
			t.Fatal(e)
		}
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'recovery-event:%'").Scan(&n); e != nil || n != 3 {
		t.Fatal(e, n)
	}
	w := monitoringWorker{shop: db, admin: admin, now: func() time.Time { return now.Add(time.Hour) }}
	if e = w.recoveryNotifications(ctx); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'recovery-event:%'").Scan(&n); e != nil || n != 3 {
		t.Fatal(e, n)
	}
	p := recoveryEvidenceProvenance("checkout", 99001, 1, now.Unix(), "resolve", now)
	if p.Outcome != "not_verified" || p.Freshness != "not_authoritative" {
		t.Fatal(p)
	}
	p = recoveryEvidenceProvenance("checkout", 99001, 0, now.Unix()-120, "evidence_matched", now)
	if p.Freshness != "stale" || p.Outcome != "matched_at_observation" {
		t.Fatal(p)
	}
	p = recoveryEvidenceProvenance("checkout", 99001, 0, now.Unix(), "evidence_matched", now)
	if p.Freshness != "requires_revalidation" {
		t.Fatal("historical evidence became settlement authority", p)
	}
	if _, e = db.Exec("UPDATE go_notification_outbox SET delivered_at='fixture' WHERE id NOT LIKE 'recovery-event:%'"); e != nil {
		t.Fatal(e)
	}
	var sends atomic.Int64
	w.send = func(context.Context, string, int64, string) error {
		sends.Add(1)
		return errors.New("synthetic delivery failure")
	}
	w.drainOutbox(ctx, now)
	w.drainOutbox(ctx, now)
	if sends.Load() != 3 {
		t.Fatal("delivery cooldown", sends.Load())
	}
	var attempts int
	if e = db.QueryRow("SELECT sum(attempt_count) FROM go_notification_outbox WHERE id LIKE 'recovery-event:%'").Scan(&attempts); e != nil || attempts != 3 {
		t.Fatal(e, attempts)
	}
	if _, e = db.Exec("UPDATE go_provisioning_operations SET state='completed' WHERE order_id=99001"); e != nil {
		t.Fatal(e)
	}
	w.drainOutbox(ctx, now.Add(time.Hour))
	if sends.Load() != 3 {
		t.Fatal("obsolete incident delivered")
	}
	if e = w.recoveryNotifications(ctx); e != nil {
		t.Fatal(e)
	}
	w.send = func(context.Context, string, int64, string) error { sends.Add(1); return nil }
	w.drainOutbox(ctx, now.Add(2*time.Hour))
	if sends.Load() != 4 {
		t.Fatal("completion notice", sends.Load())
	}
	if got := renderTelegramTemplate("operation_recovery_ambiguous", "removed placeholders", "{kind} #{ref}", map[string]string{"kind": "checkout", "ref": "1"}); got != "checkout #1" {
		t.Fatal("unsafe template fallback", got)
	}
}

type recoveryCountingRemote struct{ calls atomic.Int64 }

func (m *recoveryCountingRemote) Create(context.Context, provisionOperation) (provisionResult, issuedClient) {
	m.calls.Add(1)
	return remoteUnknown, issuedClient{}
}
func (m *recoveryCountingRemote) Reconcile(context.Context, provisionOperation) (provisionResult, issuedClient) {
	return remoteUnknown, issuedClient{}
}

func TestRecoveryConcurrentRetryDispatch(t *testing.T) {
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
	id, e := s.checkout(ctx, 41, 9, 3000, "concurrent-retry", now)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`UPDATE go_provisioning_operations SET panel_id=7,inbound_id=13 WHERE order_id=?;
 INSERT INTO capacity_reservations SELECT operation_id,7,13,client_id,client_email,'reserved','fixture','fixture' FROM go_provisioning_operations WHERE order_id=?;
 INSERT INTO recovery_reviews VALUES('checkout',?,1,'open');`, id, id, id)
	if e != nil {
		t.Fatal(e)
	}
	s.capacity = &capacityService{shop: db, read: func(context.Context, int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{PanelID: 7, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
	}}
	remote := &recoveryCountingRemote{}
	start := make(chan struct{})
	done := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			done <- s.retryUnstarted(ctx, token, "checkout", id, strings.Repeat("z", 43), remote, now)
		}()
	}
	close(start)
	for range 2 {
		if e = <-done; e != nil {
			t.Fatal(e)
		}
	}
	if remote.calls.Load() != 1 {
		t.Fatal("dispatch count", remote.calls.Load())
	}
	if e = s.retryUnstarted(ctx, token, "checkout", id, strings.Repeat("y", 43), remote, now.Add(time.Hour)); e != errConflict {
		t.Fatal("uncertain retry", e)
	}
	var balance int
	var hold, state string
	if e = db.QueryRow(`SELECT u.balance,p.state,c.state FROM go_provisioning_operations p JOIN orders o ON o.id=p.order_id JOIN users u ON u.id=o.user_id JOIN capacity_reservations c ON c.operation_id=p.operation_id WHERE p.order_id=?`, id).Scan(&balance, &state, &hold); e != nil {
		t.Fatal(e)
	}
	if balance != 3000 || state != "unknown" || hold != "uncertain" {
		t.Fatal(balance, state, hold)
	}
	if e = recoverInterruptedProvisioning(ctx, db, now); e != nil {
		t.Fatal(e)
	}
	if e = s.retryUnstarted(ctx, token, "checkout", id, strings.Repeat("x", 43), remote, now); e != errConflict {
		t.Fatal("restart uncertainty", e)
	}
}

func TestRecoveryUnstartedRetrySafety(t *testing.T) {
	_, db, admin := monitoringFixture(t)
	ctx, now := context.Background(), time.Now()
	if e := migrateRecovery(ctx, db); e != nil {
		t.Fatal(e)
	}
	cap := &capacityService{shop: db, read: func(ctx context.Context, id int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{PanelID: id, ReadAt: time.Now(), ByInbound: map[int64]remoteInboundCapacity{13: {Eligible: true}}}, nil
	}}
	s := financeStore{shop: db, security: securityStore{db: admin}, capacity: cap}
	token, e := s.security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if e != nil {
		t.Fatal(e)
	}
	// Initial checkout has no selected target in this fixture. Preserve it while
	// assigning the synthetic original target before any dispatch.
	seed := s
	seed.capacity = nil
	id, e := seed.checkout(ctx, 41, 9, 3000, "retry-synthetic", now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("UPDATE go_provisioning_operations SET panel_id=7,inbound_id=13 WHERE order_id=?", id); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO recovery_reviews VALUES('checkout',?,1,'open')", id); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at) VALUES('checkout',?,1,1,'open','open','awaiting_panel','none','open','reserved',?)`, id, now.Unix()); e != nil {
		t.Fatal(e)
	}
	remote := &mockProvision{}
	imposeStop(t, db, 0, true)
	if e = s.retryUnstarted(ctx, token, "checkout", id, strings.Repeat("a", 43), remote, now); e == nil {
		t.Fatal("stop bypass")
	}
	imposeStop(t, db, 0, false)
	if _, e = db.Exec("UPDATE go_provisioning_operations SET state='unknown' WHERE order_id=?", id); e != nil {
		t.Fatal(e)
	}
	if e = s.retryUnstarted(ctx, token, "checkout", id, strings.Repeat("b", 43), remote, now); e != errConflict {
		t.Fatal(e)
	}
	if remote.creates != 0 {
		t.Fatal("ambiguous operation recreated")
	}
	if _, e = db.Exec("UPDATE go_provisioning_operations SET state='reserved' WHERE order_id=?", id); e != nil {
		t.Fatal(e)
	}
	// Unavailable fresh capacity may consume an authorization attempt but never
	// causes a remote mutation. Retry key replay remains side-effect free.
	cap.read = func(context.Context, int64) (remotePanelCapacity, error) {
		return remotePanelCapacity{}, errCapacityUnavailable
	}
	key := strings.Repeat("c", 43)
	if e = s.retryUnstarted(ctx, token, "checkout", id, key, remote, now); e == nil {
		t.Fatal("missing capacity accepted")
	}
	if e = s.retryUnstarted(ctx, token, "checkout", id, key, remote, now); e != nil {
		t.Fatal(e)
	}
	if e = s.retryUnstarted(ctx, token, "checkout", id, strings.Repeat("d", 43), remote, now); e != errThrottled {
		t.Fatal(e)
	}
	var balance, claims int
	if e = db.QueryRow("SELECT balance FROM users WHERE id=41").Scan(&balance); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT count(*) FROM recovery_history WHERE action='retry_claim'").Scan(&claims); e != nil {
		t.Fatal(e)
	}
	if balance != 3000 || claims != 1 || remote.creates != 0 {
		t.Fatal(balance, claims, remote.creates)
	}
	if _, e = db.Exec("UPDATE go_financial_actions SET ledger_id=NULL WHERE id=(SELECT operation_id FROM go_provisioning_operations WHERE order_id=?)", id); e != nil {
		t.Fatal(e)
	}
	if e = s.retryUnstarted(ctx, token, "checkout", id, strings.Repeat("e", 43), remote, now.Add(time.Hour)); e != errConflict {
		t.Fatal("retry without debit proof", e)
	}
}
