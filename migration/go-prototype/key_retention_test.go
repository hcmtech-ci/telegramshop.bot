package main

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestPublicRetentionStateDoesNotInferRemoteDeletionFromHistory(t *testing.T) {
	for stored, want := range map[string]string{
		"deleted": "historical_unverified", "confirmed_deletion": "historical_unverified",
		"processing": "manual_review_required", "retry_pending": "manual_review_required",
		"uncertain": "manual_review_required", "review": "manual_review_required",
		"awaiting_external_verification": "awaiting_remote_status", "reviewed": "reviewed", "none": "none",
	} {
		if got := publicRetentionState(stored); got != want {
			t.Fatalf("publicRetentionState(%q)=%q, want %q", stored, got, want)
		}
	}
}

func TestKeyRetentionMigration(t *testing.T) {
	db, _ := capacityFixture(t)
	ctx := context.Background()
	if err := migrateKeyRetention(ctx, db); err != nil {
		t.Fatal(err)
	}
	var days int
	var enabled bool
	if err := db.QueryRow("SELECT retention_days,cleanup_enabled FROM key_retention_policy WHERE id=1").Scan(&days, &enabled); err != nil || days != 10 || !enabled {
		t.Fatal(days, enabled, err)
	}
	if _, err := db.Exec("UPDATE key_retention_policy SET retention_days=17,cleanup_enabled=0"); err != nil {
		t.Fatal(err)
	}
	if err := migrateKeyRetention(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT retention_days,cleanup_enabled FROM key_retention_policy WHERE id=1").Scan(&days, &enabled); err != nil || days != 17 || enabled {
		t.Fatal(days, enabled, err)
	}
}

func TestCleanupDueRequiresConfirmedExpiry(t *testing.T) {
	expiry := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	for _, days := range []int{10, 17} {
		boundary := expiry.AddDate(0, 0, days)
		if due, ok := cleanupDue(boundary.Add(-time.Nanosecond), expiry.UnixMilli(), days, true, true, true, true, false); ok || !due.Equal(boundary) {
			t.Fatal(due, ok)
		}
		if due, ok := cleanupDue(boundary, expiry.UnixMilli(), days, true, true, true, true, false); !ok || !due.Equal(boundary) {
			t.Fatal(due, ok)
		}
	}
	now := expiry.AddDate(0, 0, 20)
	for _, tc := range []struct {
		expiry                                   int64
		enabled, managed, match, fresh, conflict bool
	}{
		{0, true, true, true, true, false}, {now.Add(time.Hour).UnixMilli(), true, true, true, true, false},
		{expiry.UnixMilli(), false, true, true, true, false}, {expiry.UnixMilli(), true, false, true, true, false},
		{expiry.UnixMilli(), true, true, false, true, false}, {expiry.UnixMilli(), true, true, true, false, false},
		{expiry.UnixMilli(), true, true, true, true, true},
	} {
		if _, ok := cleanupDue(now, tc.expiry, 10, tc.enabled, tc.managed, tc.match, tc.fresh, tc.conflict); ok {
			t.Fatal("unsafe cleanup eligibility", tc)
		}
	}
}

func TestManagedCleanupClaimGuardsRenewal(t *testing.T) {
	ctx := context.Background()
	db, _ := capacityFixture(t)
	if err := migrateKeyRetention(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := loadManagedCleanupKey(ctx, db, "order", 11); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("unmanaged key selected", err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE orders SET status='completed',client_info='{"uuid":"fixture-id","email":"fixture-client","sub_id":"fixture-sub"}' WHERE id=11`)
	exec(`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id) VALUES('fixture-owned',11,'fixture-id',7,13,'completed','fixture','fixture-client','fixture-sub')`)
	key, err := loadManagedCleanupKey(ctx, db, "order", 11)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	evidence := cleanupObservation{Panel: key.Panel, Inbound: key.Inbound, ClientID: key.ClientID, Email: key.Email, Subscription: key.Subscription, ExpiryMS: now.AddDate(0, 0, -11).UnixMilli(), ReadAt: now}
	exec("UPDATE key_renewals SET status='pending' WHERE key_id=11")
	if _, err := claimExpiredKey(ctx, db, key, evidence, now); !errors.Is(err, errConflict) {
		t.Fatal("pending renewal did not block", err)
	}
	exec("UPDATE key_renewals SET status='complete' WHERE key_id=11")
	wrong := evidence
	wrong.Subscription = "different"
	if _, err := claimExpiredKey(ctx, db, key, wrong, now); !errors.Is(err, errConflict) {
		t.Fatal("replacement identity accepted", err)
	}
	stale := evidence
	stale.ReadAt = now.Add(-time.Minute)
	if _, err := claimExpiredKey(ctx, db, key, stale, now); !errors.Is(err, errConflict) {
		t.Fatal("stale evidence accepted", err)
	}
	if _, err := claimExpiredKey(ctx, db, key, evidence, now); err != nil {
		t.Fatal(err)
	}
	if _, err := claimExpiredKey(ctx, db, key, evidence, now); !errors.Is(err, errConflict) {
		t.Fatal("duplicate claim accepted", err)
	}
	for _, state := range []string{"processing", "uncertain"} {
		exec("UPDATE key_cleanup_operations SET state=?", state)
		if err := financeTransaction(ctx, db, func(c *sql.Conn) error { return guardKeyRenewal(ctx, c, "o", 11, now) }); !errors.Is(err, errConflict) {
			t.Fatal(state, err)
		}
	}
}

type cleanupRemoteFixture struct {
	key        managedCleanupKey
	now        time.Time
	expiry     int64
	absent     bool
	incomplete bool
	deletes    int
}

func (*cleanupRemoteFixture) CleanupCapability() cleanupCapability { return cleanupVerifiedAutomatic }

func (m *cleanupRemoteFixture) Probe(_ context.Context, key managedCleanupKey) (cleanupProbe, error) {
	if key != m.key {
		return cleanupProbe{}, errConflict
	}
	if m.incomplete {
		return cleanupProbe{Absent: true, Observation: cleanupObservation{Panel: key.Panel, ReadAt: m.now}}, nil
	}
	return cleanupProbe{Absent: m.absent, Observation: cleanupObservation{
		Panel: key.Panel, Inbound: key.Inbound, ClientID: key.ClientID, Email: key.Email, Subscription: key.Subscription,
		ExpiryMS: m.expiry, ReadAt: m.now,
	}}, nil
}

func (m *cleanupRemoteFixture) DeleteIfUnchanged(_ context.Context, key managedCleanupKey, e cleanupObservation) error {
	if key != m.key || e.ExpiryMS != m.expiry || e.ClientID != key.ClientID {
		return errConflict
	}
	m.deletes++
	return context.DeadlineExceeded
}

func TestCleanupWorkerReconcilesWithoutSecondDelete(t *testing.T) {
	ctx := context.Background()
	db, _ := capacityFixture(t)
	if err := migrateKeyRetention(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`UPDATE orders SET status='completed',client_info='{"uuid":"fixture-id","email":"fixture-client","sub_id":"fixture-sub"}' WHERE id=11`,
		`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id) VALUES('fixture-owned',11,'fixture-id',7,13,'completed','fixture','fixture-client','fixture-sub')`,
		"UPDATE key_renewals SET status='complete' WHERE key_id=11",
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	key, err := loadManagedCleanupKey(ctx, db, "order", 11)
	if err != nil {
		t.Fatal(err)
	}
	mock := &cleanupRemoteFixture{key: key, now: time.Now(), expiry: time.Now().AddDate(0, 0, -11).UnixMilli()}
	worker := cleanupWorker{shop: db, remote: mock, now: func() time.Time { return mock.now }}
	if err := worker.start(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := worker.start(ctx, key); !errors.Is(err, errConflict) {
		t.Fatal("duplicate cleanup claim", err)
	}
	var id, state string
	if err := db.QueryRow("SELECT operation_id,state FROM key_cleanup_operations").Scan(&id, &state); err != nil || state != "uncertain" || mock.deletes != 1 {
		t.Fatal(state, mock.deletes, err)
	}
	if _, err := db.Exec("UPDATE key_cleanup_operations SET state='processing' WHERE operation_id=?", id); err != nil {
		t.Fatal(err)
	}
	if err := recoverCleanupProcessing(ctx, db, mock.now); err != nil {
		t.Fatal(err)
	}
	old := remotePanelCapacity{PanelID: key.Panel, ReadAt: mock.now.Add(-time.Second)}
	check := func(snapshot remotePanelCapacity) error {
		return financeTransaction(ctx, db, func(c *sql.Conn) error { return validateCapacitySnapshot(ctx, c, snapshot) })
	}
	if err := check(old); !errors.Is(err, errCapacityUnavailable) {
		t.Fatal("uncertain capacity was released", err)
	}
	if err := worker.process(ctx, id, false); err != nil || mock.deletes != 1 {
		t.Fatal(mock.deletes, err)
	}
	mock.incomplete = true
	if err := worker.process(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT state FROM key_cleanup_operations WHERE operation_id=?", id).Scan(&state); err != nil || state != "uncertain" {
		t.Fatal(state, err)
	}
	if err := check(old); !errors.Is(err, errCapacityUnavailable) {
		t.Fatal("incomplete absence released capacity", err)
	}
	mock.incomplete = false
	mock.absent = true
	mock.now = mock.now.Add(time.Minute)
	if err := worker.process(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT state FROM key_cleanup_operations WHERE operation_id=?", id).Scan(&state); err != nil || state != "deleted" {
		t.Fatal(state, err)
	}
	if err := check(old); !errors.Is(err, errCapacityUnavailable) {
		t.Fatal("pre-delete snapshot accepted", err)
	}
	if err := check(remotePanelCapacity{PanelID: key.Panel, ReadAt: mock.now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	var balance, keys, renewals int
	if err := db.QueryRow("SELECT balance,(SELECT count(*) FROM orders WHERE id=11 AND deleted_at IS NOT NULL AND client_info IS NOT NULL),(SELECT count(*) FROM key_renewals WHERE key_id=11) FROM users WHERE id=41").Scan(&balance, &keys, &renewals); err != nil || balance != 6000 || keys != 1 || renewals < 1 {
		t.Fatal(balance, keys, renewals, err)
	}
}

func TestRetentionReminderSchedule(t *testing.T) {
	expiry := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	schedule, err := retentionReminderSchedule(expiry.UnixMilli(), 10, []int{3, 1, 0, 1}, []int{3, 1})
	if err != nil || len(schedule) != 5 {
		t.Fatal(len(schedule), err)
	}
	for i, offset := range []int{-3, -1, 0, 7, 9} {
		if !schedule[i].At.Equal(expiry.AddDate(0, 0, offset)) {
			t.Fatal(i, schedule[i])
		}
	}
	if _, err := retentionReminderSchedule(expiry.UnixMilli(), 2, nil, []int{3}); !errors.Is(err, errInvalid) {
		t.Fatal(err)
	}
}

func TestRetentionExpiryOutboxDeduplicates(t *testing.T) {
	ctx := context.Background()
	db, _ := capacityFixture(t)
	if err := migrateKeyRetention(ctx, db); err != nil {
		t.Fatal(err)
	}
	raw := `{"uuid":"fixture-id","email":"fixture-client","sub_id":"fixture-sub"}`
	if _, err := db.Exec("UPDATE orders SET status='completed',client_info=? WHERE id=11", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id)
		VALUES('fixture-owned',11,'fixture-id',7,13,'completed','fixture','fixture-client','fixture-sub')`); err != nil {
		t.Fatal(err)
	}
	key := reminderKey{Kind: "o", ID: 11, Customer: 41, Panel: 7, Inbound: 13, Raw: raw, Plan: "Fixture Plan"}
	identity := issuedClient{ID: "fixture-id", Email: "fixture-client", SubID: "fixture-sub"}
	now := time.Now()
	for _, offset := range []time.Duration{72 * time.Hour, 72 * time.Hour, 24 * time.Hour} {
		bot := goTelegramBot{shop: db}
		if err := bot.queueRetentionExpiry(ctx, key, identity, now.Add(offset).UnixMilli(), now); err != nil {
			t.Fatal(err)
		}
	}
	var pending, total int
	if err := db.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'tg-retention:%'").Scan(&total); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'tg-retention:%' AND delivered_at IS NULL").Scan(&pending); err != nil || total != 2 || pending != 1 {
		t.Fatal(total, pending, err)
	}
	if _, err := db.Exec("UPDATE orders SET key_enabled=1 WHERE id=11"); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.QueryRow("SELECT id FROM go_notification_outbox WHERE id LIKE 'tg-retention:%' AND delivered_at IS NULL").Scan(&id); err != nil {
		t.Fatal(err)
	}
	var reads int
	worker := monitoringWorker{shop: db}
	if retire, hold := worker.legacyManagedExpiryNotice(ctx, "tg-reminder:o:11:expiry:2026-12-12:fixture"); !retire || hold {
		t.Fatal("restored legacy notice could bypass managed expiry revalidation")
	}
	if ready, obsolete := worker.retentionNoticeStatus(ctx, id, 41, now); ready || obsolete {
		t.Fatal("restored notice sent without a reader")
	}
	worker.readRetentionClient = func(_ context.Context, _ managedCleanupKey) (xuiClientSnapshot, error) {
		reads++
		return xuiClientSnapshot{}, errPanelTransport
	}
	if ready, obsolete := worker.retentionNoticeStatus(ctx, id, 41, now); ready || obsolete || reads != 1 {
		t.Fatal("offline panel should defer")
	}
	makeSnapshot := func(expiry int64) xuiClientSnapshot {
		return xuiClientSnapshot{ID: identity.ID, Email: identity.Email, SubID: identity.SubID, InboundIDs: []int64{13}, Expiry: expiry}
	}
	worker.readRetentionClient = func(context.Context, managedCleanupKey) (xuiClientSnapshot, error) {
		return makeSnapshot(now.Add(48 * time.Hour).UnixMilli()), nil
	}
	if ready, obsolete := worker.retentionNoticeStatus(ctx, id, 41, now); ready || !obsolete {
		t.Fatal("changed expiry was not retired")
	}
	worker.readRetentionClient = func(context.Context, managedCleanupKey) (xuiClientSnapshot, error) {
		return makeSnapshot(now.Add(24 * time.Hour).UnixMilli()), nil
	}
	if ready, obsolete := worker.retentionNoticeStatus(ctx, id, 41, now); !ready || obsolete {
		t.Fatal("fresh matching expiry not accepted")
	}
	worker.readRetentionClient = func(context.Context, managedCleanupKey) (xuiClientSnapshot, error) {
		_, err := db.Exec("UPDATE key_retention_policy SET expiry_lead_days='[0]'")
		return makeSnapshot(now.Add(24 * time.Hour).UnixMilli()), err
	}
	if ready, obsolete := worker.retentionNoticeStatus(ctx, id, 41, now); ready || !obsolete {
		t.Fatal("policy changed during read but notice approved")
	}
}

func TestCleanupReviewMigration(t *testing.T) {
	db, _ := capacityFixture(t)
	if err := migrateCleanupReview(context.Background(), db); err != nil {
		t.Fatal(err)
	}
}
