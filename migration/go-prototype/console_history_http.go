package main

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Stable source keys survive restarts; numeric row ids are used only for paging and links.
const consoleNoticesSQL = `WITH notices(id,source,ref,state,at) AS (
 SELECT rowid*2,'outbox',id,CASE WHEN delivered_at IS NOT NULL THEN 'completed' WHEN next_attempt_at='9999-12-31' THEN 'paused' WHEN kind='recovery_owner' AND attempt_count>=6 THEN 'manual_review' ELSE 'pending' END,created_at FROM go_notification_outbox
 UNION ALL SELECT rowid*2-1,'financial',action_id,CASE WHEN delivered_at IS NOT NULL THEN 'completed' ELSE 'pending' END,created_at FROM go_financial_notifications
 ) `

func mountConsoleHistory(mux *http.ServeMux, s financeStore, auth func(http.ResponseWriter, *http.Request, string, bool) (string, bool), origin string, clock func() time.Time) {
	noticeActor := func(w http.ResponseWriter, r *http.Request, write bool) (int64, bool) {
		var token string
		for _, p := range []string{"keys", "renewals", "customers", "payments", "wallet", "panels", "monitoring"} {
			var ok bool
			token, ok = auth(w, r, p, false)
			if !ok {
				return 0, false
			}
		}
		if write {
			r.Body = http.MaxBytesReader(w, r.Body, 8192)
			if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(token, r.PostForm.Get("csrf")) {
				http.Error(w, "invalid request", 403)
				return 0, false
			}
		}
		id, _, err := s.financialActor(r.Context(), token, "customers", clock())
		if err != nil {
			http.Error(w, "permission denied", 403)
			return 0, false
		}
		return id, true
	}
	mux.HandleFunc("GET /api/console/notifications", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := noticeActor(w, r, false)
		if !ok {
			return
		}
		after, e := optionalPositiveQuery(r, "after")
		if e != nil {
			http.Error(w, "invalid cursor", 400)
			return
		}
		if len(r.URL.Query().Get("q")) > 80 || len(r.URL.Query().Get("state")) > 32 {
			http.Error(w, "invalid filter", 400)
			return
		}
		filter := r.URL.Query().Get("read")
		if filter != "" && filter != "read" && filter != "unread" {
			http.Error(w, "invalid filter", 400)
			return
		}
		var unread int64
		e = s.shop.QueryRowContext(r.Context(), consoleNoticesSQL+`SELECT count(*) FROM notices n WHERE NOT EXISTS(SELECT 1 FROM console_notification_reads x WHERE x.admin_id=? AND x.notification_kind=n.source AND x.notification_id=n.ref)`, actor).Scan(&unread)
		if e != nil {
			http.Error(w, "notifications unavailable", 503)
			return
		}
		rows, e := s.shop.QueryContext(r.Context(), consoleNoticesSQL+`SELECT n.id,n.state,n.at,EXISTS(SELECT 1 FROM console_notification_reads x WHERE x.admin_id=? AND x.notification_kind=n.source AND x.notification_id=n.ref) AS seen FROM notices n WHERE (?=0 OR n.id>?) AND (?='' OR n.state=?) AND (?='' OR instr(lower(n.state||' '||n.id),lower(?))>0) AND (?='' OR (?='read')=EXISTS(SELECT 1 FROM console_notification_reads x WHERE x.admin_id=? AND x.notification_kind=n.source AND x.notification_id=n.ref)) ORDER BY n.id LIMIT 51`, actor, after, after, r.URL.Query().Get("state"), r.URL.Query().Get("state"), r.URL.Query().Get("q"), r.URL.Query().Get("q"), filter, filter, actor)
		if e != nil {
			http.Error(w, "notifications unavailable", 503)
			return
		}
		defer rows.Close()
		type item struct {
			ID    int64
			State string
			At    string
			Read  bool
		}
		items := []item{}
		for rows.Next() {
			var v item
			if rows.Scan(&v.ID, &v.State, &v.At, &v.Read) != nil {
				http.Error(w, "notifications unavailable", 503)
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "notifications unavailable", 503)
			return
		}
		more := len(items) > 50
		if more {
			items = items[:50]
		}
		customerJSON(w, map[string]any{"items": items, "has_more": more, "unread": unread})
	})
	mux.HandleFunc("POST /api/console/notifications/{id}/read", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := noticeActor(w, r, true)
		if !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id < 1 {
			http.Error(w, "invalid notification", 400)
			return
		}
		read := r.PostForm.Get("read")
		if read != "true" && read != "false" {
			http.Error(w, "invalid state", 400)
			return
		}
		e = financeTransaction(r.Context(), s.shop, func(c *sql.Conn) error {
			var source, ref string
			if err := c.QueryRowContext(r.Context(), consoleNoticesSQL+"SELECT source,ref FROM notices WHERE id=?", id).Scan(&source, &ref); err != nil {
				return err
			}
			if read == "false" {
				_, err := c.ExecContext(r.Context(), "DELETE FROM console_notification_reads WHERE admin_id=? AND notification_kind=? AND notification_id=?", actor, source, ref)
				return err
			}
			_, err := c.ExecContext(r.Context(), "INSERT INTO console_notification_reads(admin_id,notification_kind,notification_id,read_at) VALUES(?,?,?,?) ON CONFLICT(admin_id,notification_kind,notification_id) DO NOTHING", actor, source, ref, clock().Unix())
			return err
		})
		if e == sql.ErrNoRows {
			http.NotFound(w, r)
			return
		}
		if e != nil {
			http.Error(w, "notification update unavailable", 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/console/reservation-history", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := auth(w, r, "panels", false)
		if !ok {
			return
		}
		actor, err := s.security.session(r.Context(), token, clock())
		if err != nil {
			http.Error(w, "permission denied", 403)
			return
		}
		before, e := optionalPositiveQuery(r, "before")
		if e != nil {
			http.Error(w, "invalid cursor", 400)
			return
		}
		rows, e := s.shop.QueryContext(r.Context(), `SELECT e.id,coalesce(d.group_id,0),e.panel_id,e.inbound_id,coalesce(e.prior_state,''),e.state,e.at,
   CASE WHEN p.order_id IS NOT NULL THEN CASE WHEN p.operation_id LIKE 'manual:%' THEN 'manual' ELSE 'checkout' END WHEN f.free_key_id IS NOT NULL THEN 'free_key' ELSE '' END,coalesce(p.order_id,f.free_key_id,0)
   FROM capacity_reservation_events e LEFT JOIN allocation_decisions d ON d.operation_id=e.operation_id
   LEFT JOIN go_provisioning_operations p ON p.operation_id=e.operation_id LEFT JOIN go_free_key_operations f ON f.operation_id=e.operation_id
   WHERE (?=0 OR e.id<?) ORDER BY e.id DESC LIMIT 51`, before, before)
		if e != nil {
			http.Error(w, "history unavailable", 503)
			return
		}
		defer rows.Close()
		type event struct {
			ID, Group, Panel, Inbound, Operation int64
			Before, State, At, Kind              string
		}
		items := []event{}
		for rows.Next() {
			var v event
			if rows.Scan(&v.ID, &v.Group, &v.Panel, &v.Inbound, &v.Before, &v.State, &v.At, &v.Kind, &v.Operation) != nil {
				http.Error(w, "history unavailable", 503)
				return
			}
			if !actor.allows("customers") || !actor.allows("keys") || !actor.allows("renewals") {
				v.Kind = ""
				v.Operation = 0
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "history unavailable", 503)
			return
		}
		more := len(items) > 50
		if more {
			items = items[:50]
		}
		customerJSON(w, map[string]any{"items": items, "has_more": more})
	})
	mountConsoleOperationalAudit(mux, s, auth, clock)
	mountConsoleDetailEvidence(mux, s, auth)
}

// Audit projections contain identifiers and controlled actions only. Never return
// free-form details, usernames, financial reasons, or connection material.
func mountConsoleOperationalAudit(mux *http.ServeMux, s financeStore, auth func(http.ResponseWriter, *http.Request, string, bool) (string, bool), clock func() time.Time) {
	mux.HandleFunc("GET /api/console/audit", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := auth(w, r, "customers", false)
		if !ok {
			return
		}
		actor, e := s.security.session(r.Context(), token, clock())
		if e != nil {
			http.Error(w, "permission denied", 403)
			return
		}
		before, e := optionalPositiveQuery(r, "before")
		if e != nil {
			http.Error(w, "invalid cursor", 400)
			return
		}
		actorFilter, e := optionalPositiveQuery(r, "actor")
		if e != nil {
			http.Error(w, "invalid actor", 400)
			return
		}
		sourceFilter := r.URL.Query().Get("source")
		switch sourceFilter {
		case "", "capacity", "groups", "health", "emergency", "manual", "automation", "recovery", "plans", "sync", "finance":
		default:
			http.Error(w, "invalid source", 400)
			return
		}
		q := r.URL.Query().Get("q")
		if len(q) > 80 {
			http.Error(w, "invalid search", 400)
			return
		}
		type source struct{ permission, sql string }
		sources := []source{
			{"panels", `SELECT 'capacity' source,id,actor_account_id actor,action,cast(panel_id AS TEXT) target,'recorded' outcome,cast(strftime('%s',created_at) AS INTEGER) at FROM capacity_audit`},
			{"panels", `SELECT 'groups' source,id,actor_account_id actor,action,cast(group_id AS TEXT) target,'recorded' outcome,cast(strftime('%s',created_at) AS INTEGER) at FROM server_group_audit`},
			{"panels", `SELECT 'health' source,id,actor,'policy_changed' action,cast(scope AS TEXT) target,'recorded' outcome,at FROM health_audit`},
			{"panels", `SELECT 'emergency' source,id,actor,CASE WHEN active=1 THEN 'stop_enabled' ELSE 'stop_disabled' END action,cast(scope AS TEXT) target,'recorded' outcome,at FROM emergency_events`},
			{"customers", `SELECT 'manual' source,id,actor_id actor,action,cast(issue_id AS TEXT) target,'recorded' outcome,cast(strftime('%s',created_at) AS INTEGER) at FROM manual_key_issue_audit`},
			{"customers", `SELECT 'automation' source,id,actor_id actor,action,cast(customer_id AS TEXT) target,'recorded' outcome,cast(strftime('%s',created_at) AS INTEGER) at FROM go_automation_audit`},
			{"keys", `SELECT 'recovery' source,id,actor,action,kind||':'||ref target,after_state outcome,at FROM recovery_history`},
			{"plans", `SELECT 'plans' source,id,actor_account_id actor,action,cast(group_plan_id AS TEXT) target,'recorded' outcome,cast(strftime('%s',created_at) AS INTEGER) at FROM group_plan_audit`},
			{"panels", `SELECT 'sync' source,id,0 actor,trigger action,cast(panel_id AS TEXT) target,status outcome,cast(strftime('%s',started_at) AS INTEGER) at FROM go_sync_history`},
			{"payments", `SELECT 'finance' source,rowid id,admin_id actor,kind action,cast(target_id AS TEXT) target,'recorded' outcome,cast(strftime('%s',created_at) AS INTEGER) at FROM go_financial_actions`},
		}
		parts := []string{}
		for _, src := range sources {
			if actor.allows(src.permission) {
				parts = append(parts, src.sql)
			}
		}
		if len(parts) == 0 {
			http.Error(w, "permission denied", 403)
			return
		}
		// Offset is bounded and reflects the displayed ordering; no raw payloads are selected.
		if before > 1000000 {
			http.Error(w, "invalid cursor", 400)
			return
		}
		query := "WITH entries AS (" + strings.Join(parts, " UNION ALL ") + ") SELECT source,id,actor,action,target,outcome,coalesce(at,0) FROM entries WHERE (?=0 OR actor=?) AND (?='' OR source=?) AND (?='' OR instr(lower(source||' '||action||' '||target||' '||outcome),lower(?))>0) ORDER BY at DESC,source,id DESC LIMIT 51 OFFSET ?"
		rows, e := s.shop.QueryContext(r.Context(), query, actorFilter, actorFilter, sourceFilter, sourceFilter, q, q, before)
		if e != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		defer rows.Close()
		type entry struct {
			Source, Action, Target, Outcome string
			ID, Actor, At                   int64
		}
		items := []entry{}
		for rows.Next() {
			var v entry
			if rows.Scan(&v.Source, &v.ID, &v.Actor, &v.Action, &v.Target, &v.Outcome, &v.At) != nil {
				http.Error(w, "audit unavailable", 503)
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		more := len(items) > 50
		if more {
			items = items[:50]
		}
		customerJSON(w, map[string]any{"items": items, "has_more": more})
	})
}

func mountConsoleDetailEvidence(mux *http.ServeMux, s financeStore, auth func(http.ResponseWriter, *http.Request, string, bool) (string, bool)) {
	mux.HandleFunc("GET /api/console/evidence/{kind}/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		kind := r.PathValue("kind")
		permissions := []string{}
		switch kind {
		case "topup":
			permissions = []string{"customers", "payments", "wallet"}
		case "capacity":
			permissions = []string{"customers", "panels"}
		case "notification":
			permissions = []string{"keys", "renewals", "customers", "payments", "wallet", "panels", "monitoring"}
		default:
			http.NotFound(w, r)
			return
		}
		for _, p := range permissions {
			if _, ok := auth(w, r, p, false); !ok {
				return
			}
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id < 1 {
			http.Error(w, "invalid id", 400)
			return
		}
		type event struct{ State, At, Source, Before string }
		items := []event{}
		var rows *sql.Rows
		switch kind {
		case "capacity":
			rows, e = s.shop.QueryContext(r.Context(), `SELECT state,at,'reservation_event',coalesce(prior_state,'') FROM capacity_reservation_events WHERE operation_id=(SELECT operation_id FROM capacity_reservations WHERE rowid=?) ORDER BY id LIMIT 500`, id)
		case "topup":
			rows, e = s.shop.QueryContext(r.Context(), `SELECT 'submitted',created,'topup_record','' FROM topups WHERE id=? UNION ALL SELECT 'decision_recorded',created_at,'financial_action','' FROM go_financial_actions WHERE id='topup:'||? AND kind='topup' ORDER BY 2 LIMIT 500`, id, id)
		case "notification":
			rows, e = s.shop.QueryContext(r.Context(), consoleNoticesSQL+`SELECT 'queued',at,'notification_created','' FROM notices WHERE id=?`, id)
		}
		if e != nil {
			http.Error(w, "evidence unavailable", 503)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var v event
			if rows.Scan(&v.State, &v.At, &v.Source, &v.Before) != nil {
				http.Error(w, "evidence unavailable", 503)
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "evidence unavailable", 503)
			return
		}
		if kind == "notification" && len(items) > 0 {
			var delivered sql.NullString
			if id%2 == 0 {
				e = s.shop.QueryRowContext(r.Context(), "SELECT delivered_at FROM go_notification_outbox WHERE rowid=?", id/2).Scan(&delivered)
			} else {
				e = s.shop.QueryRowContext(r.Context(), "SELECT delivered_at FROM go_financial_notifications WHERE rowid=?", (id+1)/2).Scan(&delivered)
			}
			if e != nil {
				http.Error(w, "evidence unavailable", 503)
				return
			}
			if delivered.Valid {
				items = append(items, event{"completed", delivered.String, "delivery_recorded", ""})
			}
		}
		customerJSON(w, map[string]any{"items": items})
	})
}
