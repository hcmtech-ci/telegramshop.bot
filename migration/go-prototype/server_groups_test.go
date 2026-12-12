package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestServerGroupsMigrationV11IsAdditiveAndRegistered(t *testing.T) {
	source, dir := copyFixture(t)
	_ = source
	shop, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "shop.sqlite3"), "rw")+"&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()
	ctx := context.Background()
	baselineRows, baselineErr := catalog(ctx, shop, "main")
	if baselineErr != nil {
		t.Fatal(baselineErr)
	}
	if !registeredSchemaFingerprint("shop.sqlite3", 0, schemaFingerprint(baselineRows)) {
		t.Fatal("synthetic Python baseline is not in the strict schema registry")
	}
	var usersBefore, ordersBefore, panelsBefore, renewalsBefore, ledgerBefore int
	for query, destination := range map[string]*int{
		"SELECT count(*) FROM users":        &usersBefore,
		"SELECT count(*) FROM orders":       &ordersBefore,
		"SELECT count(*) FROM panels":       &panelsBefore,
		"SELECT count(*) FROM key_renewals": &renewalsBefore,
		"SELECT count(*) FROM ledger":       &ledgerBefore,
	} {
		if err := shop.QueryRowContext(ctx, query).Scan(destination); err != nil {
			t.Fatal(err)
		}
	}
	var balanceBefore int64
	if err := shop.QueryRowContext(ctx, "SELECT coalesce(sum(balance),0) FROM users").Scan(&balanceBefore); err != nil {
		t.Fatal(err)
	}
	preservedTables := []string{
		"SELECT id,client_info,panel_id,inbound_id FROM orders ORDER BY id",
		"SELECT id,client_info,panel_id,inbound_id FROM free_keys ORDER BY id",
		"SELECT id,user_id,delta,note,admin_id,created FROM ledger ORDER BY id",
		"SELECT id,key_kind,key_id,user_id,panel_id,inbound_id,client_email,plan_id,plan_name,purchased_bytes,duration_days,price_mmk,status,created_at FROM key_renewals ORDER BY id",
		"SELECT id,user_id,amount,status,created FROM topups ORDER BY id",
	}
	preserved := make([]string, len(preservedTables))
	for i, query := range preservedTables {
		preserved[i] = snapshotSQLRows(t, ctx, shop, query)
	}
	if err := migrateServerGroups(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if err := migrateServerGroups(ctx, shop); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
	version, err := identifySchema(ctx, shop, "shop.sqlite3")
	if err != nil || version.version != 11 || version.fingerprint != serverGroupsShopSchema {
		rows, _ := catalog(ctx, shop, "main")
		t.Fatalf("schema registry mismatch: version=%#v fingerprint=%s error=%v", version, schemaFingerprint(rows), err)
	}
	for query, before := range map[string]int{
		"SELECT count(*) FROM users":        usersBefore,
		"SELECT count(*) FROM orders":       ordersBefore,
		"SELECT count(*) FROM panels":       panelsBefore,
		"SELECT count(*) FROM key_renewals": renewalsBefore,
		"SELECT count(*) FROM ledger":       ledgerBefore,
	} {
		var after int
		if err := shop.QueryRowContext(ctx, query).Scan(&after); err != nil || after != before {
			t.Fatalf("migration changed existing records for %s: before=%d after=%d err=%v", query, before, after, err)
		}
	}
	var balanceAfter int64
	if err := shop.QueryRowContext(ctx, "SELECT coalesce(sum(balance),0) FROM users").Scan(&balanceAfter); err != nil || balanceAfter != balanceBefore {
		t.Fatalf("migration changed wallet balance: %d -> %d (%v)", balanceBefore, balanceAfter, err)
	}
	for i, query := range preservedTables {
		if after := snapshotSQLRows(t, ctx, shop, query); after != preserved[i] {
			t.Fatalf("migration changed protected financial/key history in %s", query)
		}
	}
	var defaults int
	if err := shop.QueryRowContext(ctx, "SELECT count(*) FROM server_groups WHERE stable_id IN ('sg','us')").Scan(&defaults); err != nil || defaults != 2 {
		t.Fatal("SG/US defaults missing", defaults, err)
	}
	var assigned int
	if err := shop.QueryRowContext(ctx, "SELECT count(*) FROM panel_group_assignments").Scan(&assigned); err != nil || assigned != 0 {
		t.Fatal("legacy panel locations were guessed", assigned, err)
	}
	var renamed string
	if _, err := shop.ExecContext(ctx, "UPDATE server_groups SET display_name='Operator Singapore' WHERE stable_id='sg'"); err != nil {
		t.Fatal(err)
	}
	if err := migrateServerGroups(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if err := shop.QueryRowContext(ctx, "SELECT display_name FROM server_groups WHERE stable_id='sg'").Scan(&renamed); err != nil || renamed != "Operator Singapore" {
		t.Fatal("migration overwrote operator customization", renamed, err)
	}
	pair, err := registeredPair(ctx, dir, true)
	if err != nil || pair["shop.sqlite3"].version != 11 {
		t.Fatal("version-aware archive registry rejected schema v11", pair, err)
	}
	archive, err := os.ReadFile(filepath.Join(source, "backup.enc"))
	if err != nil || len(archive) == 0 {
		t.Fatal("fixture archive was not available", err)
	}
}

func snapshotSQLRows(t *testing.T, ctx context.Context, db *sql.DB, query string) string {
	t.Helper()
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	records := make([][]any, 0)
	for rows.Next() {
		values := make([]any, len(columns))
		args := make([]any, len(columns))
		for i := range values {
			args[i] = &values[i]
		}
		if err := rows.Scan(args...); err != nil {
			t.Fatal(err)
		}
		for i, value := range values {
			if raw, ok := value.([]byte); ok {
				values[i] = string(raw)
			}
		}
		records = append(records, values)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestServerGroupManagementAPIsAndSafety(t *testing.T) {
	source, dir := copyFixture(t)
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), "rw")+"&_txlock=immediate")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	shop, admin := open("shop.sqlite3"), open("admin.sqlite3")
	ctx := context.Background()
	if err := migrateServerGroups(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.ExecContext(ctx, `INSERT INTO panels(name,base_url,username,password_enc,share_host,created)
		SELECT name||' second fixture',base_url,username,password_enc,share_host,created FROM panels WHERE id=7`); err != nil {
		t.Fatal("could not create second temporary panel", err)
	}
	var fixture struct {
		Key string `json:"key"`
	}
	metadata, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(metadata, &fixture) != nil || fixture.Key == "" {
		t.Fatal("fixture metadata unavailable")
	}
	security := securityStore{db: admin, key: fixture.Key}
	now := time.Unix(59, 0)
	ownerToken, err := security.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://fixture.example.test"
	api := applicationRouter(security, appConfig{origin: origin, finance: shop}, func() time.Time { return now })
	call := func(token, method, path string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		return w
	}
	form := func(token string, fields url.Values) url.Values {
		if fields == nil {
			fields = url.Values{}
		}
		fields.Set("csrf", csrfValue(token))
		return fields
	}
	if result := call("", http.MethodGet, "/api/server-groups", nil); result.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated read was allowed", result.Code)
	}
	if result := call(ownerToken, http.MethodPost, "/api/server-groups", url.Values{"stable_id": {"invalid"}, "display_name": {"Bad"}, "country_code": {"US"}, "priority": {"1"}, "status": {"active"}}); result.Code != http.StatusForbidden {
		t.Fatal("write without CSRF was allowed", result.Code)
	}
	listing := call(ownerToken, http.MethodGet, "/api/server-groups", nil)
	if listing.Code != 200 || !strings.Contains(listing.Body.String(), "Singapore Servers") || !strings.Contains(listing.Body.String(), "United States Servers") {
		t.Fatal("seed groups unavailable", listing.Code, listing.Body.String())
	}
	var catalog struct {
		Groups []serverGroup `json:"groups"`
	}
	if err := json.Unmarshal(listing.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	groupIDs := map[string]int64{}
	for _, group := range catalog.Groups {
		groupIDs[group.StableID] = group.ID
	}
	create := form(ownerToken, url.Values{"stable_id": {"eu-north"}, "display_name": {"Northern Europe"}, "country_code": {"SE"}, "priority": {"30"}, "status": {"active"}})
	created := call(ownerToken, http.MethodPost, "/api/server-groups", create)
	if created.Code != http.StatusOK {
		t.Fatal("group creation failed", created.Code, created.Body.String())
	}
	var resultID struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &resultID); err != nil || resultID.ID <= 0 {
		t.Fatal("invalid created id", err)
	}
	createdDetail := call(ownerToken, http.MethodGet, "/api/server-groups/"+strconv.FormatInt(resultID.ID, 10), nil)
	var newGroup struct {
		Group serverGroup `json:"group"`
	}
	if createdDetail.Code != http.StatusOK || json.Unmarshal(createdDetail.Body.Bytes(), &newGroup) != nil {
		t.Fatal("created group could not be read", createdDetail.Code, createdDetail.Body.String())
	}
	oldRevision := newGroup.Group.UpdatedAt
	now = now.Add(time.Second)
	edit := form(ownerToken, url.Values{"stable_id": {"eu-north"}, "display_name": {"Northern Europe Updated"}, "country_code": {"FI"}, "priority": {"31"}, "status": {"active"}, "revision": {oldRevision}})
	if response := call(ownerToken, http.MethodPost, "/api/server-groups/"+strconv.FormatInt(resultID.ID, 10)+"/edit", edit); response.Code != http.StatusNoContent {
		t.Fatal("group edit failed", response.Code, response.Body.String())
	}
	if response := call(ownerToken, http.MethodPost, "/api/server-groups/"+strconv.FormatInt(resultID.ID, 10)+"/edit", edit); response.Code != http.StatusConflict {
		t.Fatal("stale group revision was accepted", response.Code)
	}
	duplicate := form(ownerToken, url.Values{"stable_id": {"eu-north"}, "display_name": {"Duplicate"}, "country_code": {"NO"}, "priority": {"40"}, "status": {"active"}})
	if response := call(ownerToken, http.MethodPost, "/api/server-groups", duplicate); response.Code != http.StatusConflict {
		t.Fatal("duplicate stable identifier accepted", response.Code)
	}
	if response := call(ownerToken, http.MethodPost, "/api/server-groups", form(ownerToken, url.Values{"stable_id": {"no-country"}, "display_name": {"Bad country"}, "country_code": {"usa"}, "priority": {"1"}, "status": {"active"}})); response.Code != http.StatusBadRequest {
		t.Fatal("invalid country code accepted", response.Code)
	}
	var panelIDs []int64
	rows, err := shop.QueryContext(ctx, "SELECT id FROM panels ORDER BY id LIMIT 2")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		panelIDs = append(panelIDs, id)
	}
	if err := rows.Close(); err != nil || len(panelIDs) != 2 {
		t.Fatal("expected two existing panels for assignment test", panelIDs, err)
	}
	var protectedSecret string
	if err := shop.QueryRowContext(ctx, "SELECT password_enc FROM panels WHERE id=?", panelIDs[0]).Scan(&protectedSecret); err != nil {
		t.Fatal(err)
	}
	assign := func(panelID, groupID int64) *httptest.ResponseRecorder {
		return call(ownerToken, http.MethodPost, "/api/panels/"+strconv.FormatInt(panelID, 10)+"/group", form(ownerToken, url.Values{"group_id": {strconv.FormatInt(groupID, 10)}}))
	}
	if response := assign(panelIDs[0], groupIDs["sg"]); response.Code != http.StatusNoContent {
		t.Fatal("first panel assignment failed", response.Code, response.Body.String())
	}
	if response := assign(panelIDs[1], groupIDs["sg"]); response.Code != http.StatusNoContent {
		t.Fatal("multiple panels in one group failed", response.Code, response.Body.String())
	}
	assignment := call(ownerToken, http.MethodGet, "/api/panels/"+strconv.FormatInt(panelIDs[1], 10)+"/group", nil)
	if assignment.Code != http.StatusOK || !strings.Contains(assignment.Body.String(), `"stable_id":"sg"`) {
		t.Fatal("panel group assignment could not be read", assignment.Code, assignment.Body.String())
	}
	if response := assign(panelIDs[0], resultID.ID); response.Code != http.StatusNoContent {
		t.Fatal("panel reassignment failed", response.Code, response.Body.String())
	}
	detail := call(ownerToken, http.MethodGet, "/api/server-groups/"+strconv.FormatInt(resultID.ID, 10), nil)
	secretLeaked := protectedSecret != "" && strings.Contains(detail.Body.String(), protectedSecret)
	if detail.Code != 200 || secretLeaked || !strings.Contains(detail.Body.String(), `"vpn_host"`) {
		t.Fatal("group detail leaked credentials or omitted safe panel summary", detail.Code, detail.Body.String())
	}
	if response := call(ownerToken, http.MethodPost, "/api/server-groups/"+strconv.FormatInt(groupIDs["sg"], 10)+"/delete", form(ownerToken, url.Values{"confirm": {"delete"}, "revision": {catalogGroupUpdatedAt(catalog.Groups, "sg")}})); response.Code != http.StatusConflict {
		t.Fatal("group with assigned panels was deleted", response.Code)
	}
	var assignedGroup int64
	if err := shop.QueryRowContext(ctx, "SELECT group_id FROM panel_group_assignments WHERE panel_id=?", panelIDs[0]).Scan(&assignedGroup); err != nil || assignedGroup != resultID.ID {
		t.Fatal("panel reassignment did not persist", assignedGroup, err)
	}
	var enabledBefore, enabledAfter int
	if err := shop.QueryRowContext(ctx, "SELECT enabled FROM panels WHERE id=?", panelIDs[0]).Scan(&enabledBefore); err != nil {
		t.Fatal(err)
	}
	groupDetail := call(ownerToken, http.MethodGet, "/api/server-groups/"+strconv.FormatInt(groupIDs["sg"], 10), nil)
	var sgEnvelope struct {
		Group serverGroup `json:"group"`
	}
	if err := json.Unmarshal(groupDetail.Body.Bytes(), &sgEnvelope); err != nil {
		t.Fatal(err)
	}
	paused := call(ownerToken, http.MethodPost, "/api/server-groups/"+strconv.FormatInt(groupIDs["sg"], 10)+"/status", form(ownerToken, url.Values{"stable_id": {"sg"}, "status": {"paused"}, "revision": {sgEnvelope.Group.UpdatedAt}}))
	if paused.Code != http.StatusNoContent {
		t.Fatal("pausing group failed", paused.Code, paused.Body.String())
	}
	if err := shop.QueryRowContext(ctx, "SELECT enabled FROM panels WHERE id=?", panelIDs[0]).Scan(&enabledAfter); err != nil || enabledAfter != enabledBefore {
		t.Fatal("pausing group changed panel enabled state", enabledBefore, enabledAfter, err)
	}
	if response := assign(panelIDs[0], 0); response.Code != http.StatusNoContent {
		t.Fatal("explicit unassignment failed", response.Code, response.Body.String())
	}
	if response := assign(panelIDs[1], 0); response.Code != http.StatusNoContent {
		t.Fatal("second explicit unassignment failed", response.Code, response.Body.String())
	}
	groupDetail = call(ownerToken, http.MethodGet, "/api/server-groups/"+strconv.FormatInt(groupIDs["sg"], 10), nil)
	if err := json.Unmarshal(groupDetail.Body.Bytes(), &sgEnvelope); err != nil {
		t.Fatal(err)
	}
	deleted := call(ownerToken, http.MethodPost, "/api/server-groups/"+strconv.FormatInt(groupIDs["sg"], 10)+"/delete", form(ownerToken, url.Values{"confirm": {"delete"}, "revision": {sgEnvelope.Group.UpdatedAt}}))
	if deleted.Code != http.StatusNoContent {
		t.Fatal("empty group could not be deleted", deleted.Code, deleted.Body.String())
	}
	if _, err := admin.ExecContext(ctx, "INSERT INTO admin_denied_permissions(account_id,permission) SELECT id,'panels' FROM admin_accounts WHERE role='admin'"); err != nil {
		t.Fatal(err)
	}
	adminToken, err := security.login(ctx, "fixture-admin", "fixture-only-admin", "287082", time.Unix(59, 0))
	if err != nil {
		t.Fatal(err)
	}
	if denied := call(adminToken, http.MethodGet, "/api/server-groups", nil); denied.Code != http.StatusForbidden {
		t.Fatal("Admin lacking panel permission read groups", denied.Code)
	}
	denied := call(adminToken, http.MethodPost, "/api/server-groups", form(adminToken, url.Values{"stable_id": {"blocked"}, "display_name": {"Blocked"}, "country_code": {"GB"}, "priority": {"1"}, "status": {"active"}}))
	if denied.Code != http.StatusForbidden {
		t.Fatal("Admin lacking panel permission changed groups", denied.Code)
	}
	if _, err := admin.ExecContext(ctx, "DELETE FROM admin_denied_permissions WHERE permission='panels' AND account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); err != nil {
		t.Fatal(err)
	}
	adminCreate := form(adminToken, url.Values{"stable_id": {"admin-created"}, "display_name": {"Admin Created Group"}, "country_code": {"DE"}, "priority": {"90"}, "status": {"active"}})
	if created := call(adminToken, http.MethodPost, "/api/server-groups", adminCreate); created.Code != http.StatusOK {
		t.Fatal("authorized Admin could not create a group", created.Code, created.Body.String())
	}
	var auditCount int
	if err := shop.QueryRowContext(ctx, "SELECT count(*) FROM server_group_audit WHERE actor_account_id=1 AND actor_role='owner'").Scan(&auditCount); err != nil || auditCount < 7 {
		t.Fatal("group operations were not audited", auditCount, err)
	}
	var adminAudits int
	if err := shop.QueryRowContext(ctx, "SELECT count(*) FROM server_group_audit WHERE actor_username='fixture-admin' AND actor_role='admin' AND action='create'").Scan(&adminAudits); err != nil || adminAudits != 1 {
		t.Fatal("authorized Admin action was not audited", adminAudits, err)
	}
}

func catalogGroupUpdatedAt(groups []serverGroup, stableID string) string {
	for _, group := range groups {
		if group.StableID == stableID {
			return group.UpdatedAt
		}
	}
	return ""
}
