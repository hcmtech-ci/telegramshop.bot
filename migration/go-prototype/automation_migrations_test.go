package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func automationV18Fixture(t *testing.T) (*sql.DB, string) {
	t.Helper()
	shop, adminPath := capacityFixture(t)
	if err := migrateGroupPlans(context.Background(), shop); err != nil {
		t.Fatal("advance isolated fixture to v18", err)
	}
	return shop, adminPath
}

func insertLegacyPurchaseMandate(t *testing.T, shop *sql.DB, customer int64, id string, planID int64, now time.Time) string {
	t.Helper()
	var groupID, revision, price, days, devices int64
	var quota string
	if err := shop.QueryRow("SELECT gp.group_id,gp.quota_gb,gp.validity_days,gp.price_mmk,gp.device_limit,(SELECT max(revision) FROM group_plan_price_revisions WHERE group_plan_id=gp.id) FROM group_plans gp WHERE gp.id=?", planID).
		Scan(&groupID, &quota, &days, &price, &devices, &revision); err != nil {
		t.Fatal("read legacy synthetic offer", err)
	}
	stamp := automationNow(now)
	_, err := shop.Exec("INSERT INTO go_automation_mandates(id,customer_id,idempotency_key,request_hash,kind,key_kind,key_id,group_id,group_plan_id,plan_revision,approved_price_mmk,quota_gb,validity_days,device_limit,trigger_kind,data_policy,time_policy,frequency_minutes,trigger_value,max_per_execution_mmk,spending_limit_mmk,max_executions,notification_enabled,state,revision,consent_text_hash,consented_at,revoked_at,next_eligible_at,created_at,updated_at) VALUES(?,?,?,?,'purchase','',0,?,?,?,?,?,?,?,'schedule','add','add',1440,0,?,?,?,1,'active',1,?,?,NULL,?,?,?)",
		id, customer, "legacy-"+id, hashText(id), groupID, planID, revision, price, quota, days, devices, price, price*3, 3,
		hashText("legacy-consent-"+id), stamp, stamp, stamp, stamp, stamp)
	if err != nil {
		t.Fatal("insert historical recurring-purchase mandate", err)
	}
	return id
}

func insertLegacyPurchaseExecution(t *testing.T, shop *sql.DB, mandate string, customer int64, id, operation, state string, now time.Time) {
	t.Helper()
	snapshot := "{\"kind\":\"purchase\",\"operation_id\":\"" + operation + "\",\"mandate_id\":\"" + mandate + "\",\"customer_id\":" + intText(customer) + "}"
	_, err := shop.Exec("INSERT INTO go_automation_executions(id,mandate_id,mandate_revision,customer_id,kind,operation_id,state,amount_mmk,snapshot_json,claimed_at,attempt_count) VALUES(?,?,1,?,'purchase',?,?,0,?,?,1)",
		id, mandate, customer, operation, state, snapshot, automationNow(now))
	if err != nil {
		t.Fatal("insert historical recurring-purchase execution", err)
	}
}
func TestAutomationMigrationV20RetiresRecurringPurchasesAndIsIdempotent(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	var walletsBefore, ordersBefore, groupsBefore, plansBefore int
	for query, target := range map[string]*int{
		"SELECT count(*) FROM ledger":        &walletsBefore,
		"SELECT count(*) FROM orders":        &ordersBefore,
		"SELECT count(*) FROM server_groups": &groupsBefore,
		"SELECT count(*) FROM group_plans":   &plansBefore,
	} {
		if err := shop.QueryRowContext(ctx, query).Scan(target); err != nil {
			t.Fatal("read v18 baseline", err)
		}
	}
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal("migrate v18 to v20", err)
	}
	version, err := identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil || version.version != 20 || version.fingerprint != automationShopSchema {
		t.Fatalf("v20 fingerprint is not registered: %+v, %v", version, err)
	}
	var enabled, purchases, renewals, revisions, plans int
	if err := shop.QueryRowContext(ctx, `SELECT enabled,purchase_enabled,renewal_enabled FROM go_automation_policy WHERE id=1`).Scan(&enabled, &purchases, &renewals); err != nil || enabled != 0 || purchases != 0 || renewals != 0 {
		t.Fatal("automation must default disabled", enabled, purchases, renewals, err)
	}
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM group_plan_price_revisions`).Scan(&revisions); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM group_plans`).Scan(&plans); err != nil || revisions != plans {
		t.Fatal("migration did not preserve one initial pricing revision per offer", revisions, plans, err)
	}
	var triggers int
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type='trigger' AND name NOT LIKE 'sqlite_%'`).Scan(&triggers); err != nil || triggers != 0 {
		t.Fatal("automation schema must use explicit transactional writes, not unsupported triggers", triggers, err)
	}
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal("repeat v20 migration", err)
	}
	var walletsAfter, ordersAfter, groupsAfter, plansAfter, revisionsAfter int
	for query, target := range map[string]*int{
		"SELECT count(*) FROM ledger":                     &walletsAfter,
		"SELECT count(*) FROM orders":                     &ordersAfter,
		"SELECT count(*) FROM server_groups":              &groupsAfter,
		"SELECT count(*) FROM group_plans":                &plansAfter,
		"SELECT count(*) FROM group_plan_price_revisions": &revisionsAfter,
	} {
		if err := shop.QueryRowContext(ctx, query).Scan(target); err != nil {
			t.Fatal("read migrated data", err)
		}
	}
	if walletsBefore != walletsAfter || ordersBefore != ordersAfter || groupsBefore != groupsAfter || plansBefore != plansAfter || revisions != revisionsAfter {
		t.Fatal("repeat migration changed historical or financial data", walletsBefore, walletsAfter, ordersBefore, ordersAfter, groupsBefore, groupsAfter, plansBefore, plansAfter, revisions, revisionsAfter)
	}
	var planID int64
	if err := shop.QueryRowContext(ctx, `SELECT id FROM group_plans ORDER BY id LIMIT 1`).Scan(&planID); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.ExecContext(ctx, `UPDATE group_plans SET price_mmk=price_mmk+1,updated_at='synthetic' WHERE id=?`, planID); err != nil {
		t.Fatal(err)
	}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error { return recordGroupPlanPriceRevision(ctx, c, planID, "synthetic") }); err != nil {
		t.Fatal("record changed price revision", err)
	}
	var latest int
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM group_plan_price_revisions WHERE group_plan_id=?`, planID).Scan(&latest); err != nil || latest != 2 {
		t.Fatal("price edit did not append exactly one revision", latest, err)
	}
	if err := financeTransaction(ctx, shop, func(c *sql.Conn) error { return recordGroupPlanPriceRevision(ctx, c, planID, "synthetic-unchanged") }); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM group_plan_price_revisions WHERE group_plan_id=?`, planID).Scan(&latest); err != nil || latest != 2 {
		t.Fatal("unchanged settings duplicated pricing revision", latest, err)
	}
	var groupID int64
	if err := shop.QueryRowContext(ctx, "SELECT group_id FROM group_plans WHERE id=?", planID).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	now := nowForAutomationTest()
	legacyID := insertLegacyPurchaseMandate(t, shop, 41, "legacy-purchase-migration-0001", planID, now)
	insertLegacyPurchaseExecution(t, shop, legacyID, 41, "legacy-purchase-execution-01", "checkout:41:legacy-purchase-operation", "claimed", now)
	if _, err := shop.ExecContext(ctx, `INSERT OR REPLACE INTO bot_message_templates(template_key,body) VALUES('automation_terms_purchase','obsolete purchase terms')`); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.ExecContext(ctx, "UPDATE go_automation_policy SET enabled=1,purchase_enabled=1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.ExecContext(ctx, "PRAGMA user_version=19"); err != nil {
		t.Fatal(err)
	}
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal("upgrade historical v19 purchase mandates", err)
	}
	version, err = identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil || version.version != 20 {
		t.Fatal("legacy upgrade did not finish at v20", version, err)
	}
	var purchaseFlag int
	if err := shop.QueryRowContext(ctx, "SELECT purchase_enabled FROM go_automation_policy WHERE id=1").Scan(&purchaseFlag); err != nil || purchaseFlag != 0 {
		t.Fatal("legacy purchase setting remained enabled", purchaseFlag, err)
	}
	var mandateState, executionState string
	if err := shop.QueryRowContext(ctx, "SELECT state FROM go_automation_mandates WHERE id=?", legacyID).Scan(&mandateState); err != nil || mandateState != "suspended" {
		t.Fatal("legacy purchase mandate was not made inert", mandateState, err)
	}
	if err := shop.QueryRowContext(ctx, "SELECT state FROM go_automation_executions WHERE id='legacy-purchase-execution-01'").Scan(&executionState); err != nil || executionState != "suspended" {
		t.Fatal("unstarted legacy purchase execution was not suspended", executionState, err)
	}
	if items, err := customerAutomationList(ctx, shop, 41); err != nil || len(items) != 0 {
		t.Fatal("legacy purchase mandate remained in customer automation controls", items, err)
	}
	var obsoleteTemplates int
	if err := shop.QueryRowContext(ctx, `SELECT count(*) FROM bot_message_templates WHERE template_key='automation_terms_purchase'`).Scan(&obsoleteTemplates); err != nil || obsoleteTemplates != 0 {
		t.Fatal("purchase-only template remained in the editable catalog", obsoleteTemplates, err)
	}
	if _, _, err := createCustomerAutomation(ctx, shop, 41, automationMandateInput{IdempotencyKey: "new-recurring-purchase-denied", Kind: "purchase", GroupID: groupID, GroupPlanID: planID, TriggerKind: "schedule", FrequencyMinutes: 1440, MaxPerExecutionMMK: 1, SpendingLimitMMK: 3, MaxExecutions: 2, Consent: true, ConsentRevision: automationConsentRevision}, now); !errors.Is(err, errInvalid) {
		t.Fatal("new recurring purchase mandate was accepted", err)
	}
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal("repeat v20 retirement migration", err)
	}
	var stillSuspended int
	if err := shop.QueryRowContext(ctx, "SELECT count(*) FROM go_automation_mandates WHERE id=? AND kind='purchase' AND state='suspended'", legacyID).Scan(&stillSuspended); err != nil || stillSuspended != 1 {
		t.Fatal("repeat migration changed historical purchase state", stillSuspended, err)
	}
}

func TestAutomationV20MigrationKeepsUncertainLegacyPurchaseFinancialAndCapacityState(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal(err)
	}
	var planID int64
	if err := shop.QueryRow(`SELECT id FROM group_plans WHERE active=1 ORDER BY id LIMIT 1`).Scan(&planID); err != nil {
		t.Fatal(err)
	}
	now := nowForAutomationTest()
	mandate := insertLegacyPurchaseMandate(t, shop, 41, "legacy-uncertain-financial-operation", planID, now)
	operation := "checkout:41:legacy-uncertain-operation"
	if _, err := shop.Exec(`UPDATE orders SET checkout_token=? WHERE id=11`, operation); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id)
		VALUES(?,11,'legacy-uncertain-client',7,13,'reserved',?,'fixture-client','fixture-sub')`, operation, automationNow(now)); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO capacity_reservations(operation_id,panel_id,inbound_id,client_id,client_email,state,created_at,updated_at)
		VALUES(?,7,13,'legacy-uncertain-client','fixture-client','uncertain',?,?)`, operation, automationNow(now), automationNow(now)); err != nil {
		t.Fatal(err)
	}
	snapshot := `{"operation_id":"` + operation + `","kind":"purchase","mandate_id":"` + mandate + `"}`
	if _, err := shop.Exec(`INSERT INTO go_automation_executions(id,mandate_id,mandate_revision,customer_id,kind,operation_id,state,amount_mmk,snapshot_json,order_id,claimed_at,attempt_count)
		VALUES('legacy-uncertain-execution-01',?,1,41,'purchase',?,'claimed',3000,?,11,?,1)`, mandate, operation, snapshot, automationNow(now)); err != nil {
		t.Fatal(err)
	}
	var walletBefore int64
	if err := shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&walletBefore); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`UPDATE go_automation_policy SET purchase_enabled=1 WHERE id=1; PRAGMA user_version=19`); err != nil {
		t.Fatal(err)
	}
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal("v20 migration must preserve an uncertain remote operation", err)
	}
	var executionState, reservationState, operationState, orderState, mandateState string
	if err := shop.QueryRow(`SELECT state FROM go_automation_executions WHERE id='legacy-uncertain-execution-01'`).Scan(&executionState); err != nil || executionState != "uncertain" {
		t.Fatal("legacy remote outcome was not retained as uncertain", executionState, err)
	}
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id=?`, operation).Scan(&reservationState); err != nil || reservationState != "uncertain" {
		t.Fatal("uncertain capacity reservation was released", reservationState, err)
	}
	if err := shop.QueryRow(`SELECT state FROM go_provisioning_operations WHERE operation_id=?`, operation).Scan(&operationState); err != nil || operationState != "reserved" {
		t.Fatal("ambiguous order/operation state was rewritten", operationState, err)
	}
	if err := shop.QueryRow(`SELECT status FROM orders WHERE id=11`).Scan(&orderState); err != nil || orderState != "completed" {
		t.Fatal("historical order was rewritten", orderState, err)
	}
	if err := shop.QueryRow(`SELECT state FROM go_automation_mandates WHERE id=?`, mandate).Scan(&mandateState); err != nil || mandateState != "suspended" {
		t.Fatal("legacy purchase mandate remained active", mandateState, err)
	}
	var walletAfter int64
	if err := shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&walletAfter); err != nil || walletAfter != walletBefore {
		t.Fatal("uncertain operation was financially reconciled without proof", walletBefore, walletAfter, err)
	}
}

func TestAutomationV20MigrationRefundsOnlyVerifiedUnstartedPurchaseOnce(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal(err)
	}
	var planID int64
	if err := shop.QueryRow(`SELECT id FROM group_plans WHERE active=1 ORDER BY id LIMIT 1`).Scan(&planID); err != nil {
		t.Fatal(err)
	}
	now := nowForAutomationTest()
	mandate := insertLegacyPurchaseMandate(t, shop, 41, "legacy-reserved-purchase-refund", planID, now)
	operation := "checkout:41:legacy-reserved-operation"
	stamp := automationNow(now)
	if _, err := shop.Exec(`UPDATE orders SET checkout_token=?,status='provisioning' WHERE id=11`, operation); err != nil {
		t.Fatal(err)
	}
	// The isolated fixture has a 6,000 MMK wallet and an existing 6,000 MMK
	// credit. Model the already-recorded reservation debit before migration.
	if _, err := shop.Exec(`UPDATE users SET balance=3000 WHERE id=41`); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO ledger(user_id,delta,note,created) VALUES(41,-3000,'synthetic recurring purchase reservation',?)`, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO go_provisioning_operations(operation_id,order_id,client_id,panel_id,inbound_id,state,updated_at,client_email,subscription_id)
		VALUES(?,11,'legacy-reserved-client',7,13,'reserved',?,'fixture-client','fixture-sub')`, operation, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO capacity_reservations(operation_id,panel_id,inbound_id,client_id,client_email,state,created_at,updated_at)
		VALUES(?,7,13,'legacy-reserved-client','fixture-client','reserved',?,?)`, operation, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	snapshot := `{"operation_id":"` + operation + `","kind":"purchase","mandate_id":"` + mandate + `"}`
	if _, err := shop.Exec(`INSERT INTO go_automation_executions(id,mandate_id,mandate_revision,customer_id,kind,operation_id,state,amount_mmk,snapshot_json,order_id,claimed_at,attempt_count)
		VALUES('legacy-reserved-execution-01',?,1,41,'purchase',?,'claimed',3000,?,11,?,1)`, mandate, operation, snapshot, stamp); err != nil {
		t.Fatal(err)
	}
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal("verified unstarted operation was not reconciled", err)
	}
	var balance int64
	if err := shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&balance); err != nil || balance != 6000 {
		t.Fatal("reserved wallet amount was not refunded exactly", balance, err)
	}
	var actionCount, refundLedgerCount int
	if err := shop.QueryRow(`SELECT count(*) FROM go_financial_actions WHERE id=? AND kind='refunded' AND amount_mmk=3000`, "finish:"+operation).Scan(&actionCount); err != nil || actionCount != 1 {
		t.Fatal("migration did not record exactly one refund action", actionCount, err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM ledger WHERE user_id=41 AND delta=3000 AND note='Recurring purchase removed before provisioning'`).Scan(&refundLedgerCount); err != nil || refundLedgerCount != 1 {
		t.Fatal("migration did not record exactly one wallet refund ledger entry", refundLedgerCount, err)
	}
	var orderState, operationState, reservationState, executionState string
	if err := shop.QueryRow(`SELECT status FROM orders WHERE id=11`).Scan(&orderState); err != nil || orderState != "cancelled" {
		t.Fatal("unstarted purchase order was not cancelled", orderState, err)
	}
	if err := shop.QueryRow(`SELECT state FROM go_provisioning_operations WHERE operation_id=?`, operation).Scan(&operationState); err != nil || operationState != "refunded" {
		t.Fatal("unstarted provisioning operation was not closed", operationState, err)
	}
	if err := shop.QueryRow(`SELECT state FROM capacity_reservations WHERE operation_id=?`, operation).Scan(&reservationState); err != nil || reservationState != "released" {
		t.Fatal("verified unstarted operation did not release capacity", reservationState, err)
	}
	if err := shop.QueryRow(`SELECT state FROM go_automation_executions WHERE id='legacy-reserved-execution-01'`).Scan(&executionState); err != nil || executionState != "suspended" {
		t.Fatal("legacy execution was not safely suspended", executionState, err)
	}
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal("repeat migration failed", err)
	}
	if err := shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&balance); err != nil || balance != 6000 {
		t.Fatal("repeat migration duplicated wallet refund", balance, err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM go_financial_actions WHERE id=?`, "finish:"+operation).Scan(&actionCount); err != nil || actionCount != 1 {
		t.Fatal("repeat migration duplicated financial action", actionCount, err)
	}
}
func nowForAutomationTest() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC) }

func TestHistoricalV18StageAdvancesToAutomationV20(t *testing.T) {
	_, dir := copyFixture(t)
	ctx := context.Background()
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrateGroupPlans(ctx, db); err != nil {
		t.Fatal("prepare supported v18 archive fixture", err)
	}
	adminDB, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "ro"))
	if err != nil {
		t.Fatal(err)
	}
	adminVersion, err := identifySchema(ctx, adminDB, "admin.sqlite3")
	_ = adminDB.Close()
	if err != nil {
		t.Fatal(err)
	}
	shopVersion, err := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || shopVersion.version != 18 {
		t.Fatal("fixture is not v18", shopVersion, err)
	}
	from := map[string]schemaVersion{"shop.sqlite3": shopVersion, "admin.sqlite3": adminVersion}
	target := map[string]schemaVersion{"shop.sqlite3": {version: 20, fingerprint: automationShopSchema}, "admin.sqlite3": adminVersion}
	if err := advanceStagedPair(ctx, dir, from, target); err != nil {
		t.Fatal("historical staged archive did not advance to v19", err)
	}
	shopAfter, err := identifySchema(ctx, db, "shop.sqlite3")
	if err != nil || shopAfter.version != 20 || shopAfter.fingerprint != automationShopSchema {
		t.Fatal("staged v20 fingerprint mismatch", shopAfter, err)
	}
}

func TestAutomationRestoreQuarantinesConsentAndClaimedExecution(t *testing.T) {
	shop, adminPath := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal(err)
	}
	now := nowForAutomationTest()
	var planID, groupID, price int64
	if err := shop.QueryRow(`SELECT id,group_id,price_mmk FROM group_plans WHERE active=1 ORDER BY id LIMIT 1`).Scan(&planID, &groupID, &price); err != nil {
		t.Fatal(err)
	}
	mandate := insertLegacyPurchaseMandate(t, shop, 41, "legacy-restore-consent-0001", planID, now.Add(-24*time.Hour))
	if _, err := shop.Exec(`UPDATE go_automation_mandates SET next_eligible_at=? WHERE id=?`, automationNow(now.Add(-time.Second)), mandate); err != nil {
		t.Fatal(err)
	}
	insertLegacyPurchaseExecution(t, shop, mandate, 41, "legacy-restore-execution-01", "checkout:41:legacy-restore-operation", "claimed", now)
	if _, err := shop.Exec(`INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at) VALUES('auto-restore-old',41,'telegram_customer:automation','old queued result','2026-12-13T11:00:00Z','')`); err != nil {
		t.Fatal(err)
	}
	if err := shop.Close(); err != nil {
		t.Fatal(err)
	}
	if err := prepareAutomationAfterRestore(ctx, filepath.Dir(adminPath), now); err != nil {
		t.Fatal("restore quarantine failed", err)
	}
	var err error
	shop, err = sql.Open("sqlite", sqliteURI(filepath.Join(filepath.Dir(adminPath), "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()
	var executionState, executionReason, mandateState, mandateReason string
	if err := shop.QueryRow(`SELECT e.state,e.last_error_code,m.state,m.last_result FROM go_automation_executions e JOIN go_automation_mandates m ON m.id=e.mandate_id WHERE e.id=?`, "legacy-restore-execution-01").Scan(&executionState, &executionReason, &mandateState, &mandateReason); err != nil {
		t.Fatal(err)
	}
	if executionState != "uncertain" || executionReason != "restore_reconciliation_required" || mandateState != "suspended" || mandateReason != "restore_revalidation_required" {
		t.Fatal("restore inferred consent or remote success instead of requiring verification", executionState, executionReason, mandateState, mandateReason)
	}
	var delivered int
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox WHERE id='auto-restore-old' AND delivered_at IS NOT NULL`).Scan(&delivered); err != nil || delivered != 1 {
		t.Fatal("pre-restore automation result remained blindly deliverable", delivered, err)
	}
	var actionRequired int
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'auto-restore:%' AND kind='telegram_customer:automation' AND delivered_at IS NULL`).Scan(&actionRequired); err != nil || actionRequired != 1 {
		t.Fatal("restore did not queue explicit fresh-validation notice", actionRequired, err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM go_automation_audit WHERE mandate_id=? AND action='restore_requires_revalidation'`, mandate).Scan(&actionRequired); err != nil || actionRequired != 1 {
		t.Fatal("restore quarantine was not audited", actionRequired, err)
	}
}

func TestAutomationCurrentEncryptedRestoreRequiresFreshConsent(t *testing.T) {
	source, dir := copyFixture(t)
	var fixture struct {
		BackupKey string `json:"backup_key"`
	}
	metadata, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(metadata, &fixture) != nil || fixture.BackupKey == "" {
		t.Fatal("synthetic archive key unavailable", err)
	}
	ctx := context.Background()
	shop, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateAutomation(ctx, shop); err != nil {
		t.Fatal("migrate current restore fixture", err)
	}
	now := nowForAutomationTest()
	var groupID, planID, price int64
	if err := shop.QueryRow(`SELECT gp.group_id,gp.id,gp.price_mmk FROM group_plans gp WHERE gp.active=1 ORDER BY gp.id LIMIT 1`).Scan(&groupID, &planID, &price); err != nil {
		t.Fatal(err)
	}
	mandate := insertLegacyPurchaseMandate(t, shop, 41, "legacy-current-restore-consent-01", planID, now)
	if _, err := shop.Exec(`INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at) VALUES('auto-current-restore-old',41,'telegram_customer:automation','old encrypted backup notice',?,'')`, automationNow(now)); err != nil {
		t.Fatal(err)
	}
	var walletBefore, ordersBefore int64
	if err := shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&walletBefore); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM orders`).Scan(&ordersBefore); err != nil {
		t.Fatal(err)
	}
	if err := shop.Close(); err != nil {
		t.Fatal(err)
	}
	pair, err := registeredPair(ctx, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	schemas := pairFingerprints(pair)
	archivePath := filepath.Join(t.TempDir(), "current-v19.enc")
	if err := writePreRestore(ctx, dir, archivePath, fixture.BackupKey, schemas); err != nil {
		t.Fatal("create isolated current-schema encrypted archive", err)
	}
	token, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	rollback := filepath.Join(dir, "pre-restore-test.enc")
	if err := runJournaledRestore(ctx, dir, fixture.BackupKey, string(token), rollback, schemas, nil, nil); err != nil {
		t.Fatal("same-schema encrypted restore", err)
	}
	if err := checkRestoreState(dir); err != nil {
		t.Fatal("successful restore left a marker", err)
	}
	shop, err = sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()
	version, err := identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil || version.version != 20 || version.fingerprint != automationShopSchema {
		t.Fatal("restore did not preserve v19 schema", version, err)
	}
	var state, last string
	if err := shop.QueryRow(`SELECT state,last_result FROM go_automation_mandates WHERE id=?`, mandate).Scan(&state, &last); err != nil || state != "suspended" || last != "restore_revalidation_required" {
		t.Fatal("same-schema restore retained executable prior consent", state, last, err)
	}
	var restoredPurchaseFlag int
	if err := shop.QueryRow(`SELECT purchase_enabled FROM go_automation_policy WHERE id=1`).Scan(&restoredPurchaseFlag); err != nil || restoredPurchaseFlag != 0 {
		t.Fatal("restored archive retained the removed recurring-purchase setting", restoredPurchaseFlag, err)
	}
	var oldNoticeDelivered, actionNotice int
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox WHERE id='auto-current-restore-old' AND delivered_at IS NOT NULL`).Scan(&oldNoticeDelivered); err != nil || oldNoticeDelivered != 1 {
		t.Fatal("old automation notification remained deliverable", oldNoticeDelivered, err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM go_notification_outbox WHERE id LIKE 'auto-restore:%' AND delivered_at IS NULL`).Scan(&actionNotice); err != nil || actionNotice != 1 {
		t.Fatal("fresh-validation notice missing", actionNotice, err)
	}
	var walletAfter, ordersAfter int64
	if err := shop.QueryRow(`SELECT balance FROM users WHERE id=41`).Scan(&walletAfter); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRow(`SELECT count(*) FROM orders`).Scan(&ordersAfter); err != nil {
		t.Fatal(err)
	}
	if walletBefore != walletAfter || ordersBefore != ordersAfter {
		t.Fatal("restore changed financial history", walletBefore, walletAfter, ordersBefore, ordersAfter)
	}
	if _, _, err := createCustomerAutomation(ctx, shop, 41, automationMandateInput{IdempotencyKey: "restored-purchase-must-stay-disabled", Kind: "purchase", GroupID: groupID, GroupPlanID: planID,
		TriggerKind: "schedule", FrequencyMinutes: 1440, MaxPerExecutionMMK: price, SpendingLimitMMK: price * 2, MaxExecutions: 2,
		Consent: true, ConsentRevision: automationConsentRevision}, now.Add(time.Minute)); !errors.Is(err, errInvalid) {
		t.Fatal("restored archive allowed a new recurring purchase mandate", err)
	}
}
