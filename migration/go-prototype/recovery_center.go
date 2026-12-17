package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
)

// Numeric references avoid exposing checkout tokens and redeem codes.
const recoveryListSQL = `WITH operations(kind,id,customer,panel,inbound,state) AS (
 SELECT CASE WHEN p.operation_id LIKE 'manual:%' THEN 'manual' ELSE 'checkout' END,
 p.order_id,o.user_id,coalesce(p.panel_id,0),coalesce(p.inbound_id,0),p.state
 FROM go_provisioning_operations p JOIN orders o ON o.id=p.order_id
 UNION ALL SELECT 'free_key',free_key_id,customer_id,panel_id,inbound_id,state FROM go_free_key_operations
 UNION ALL SELECT 'renewal',id,user_id,panel_id,inbound_id,status FROM key_renewals
 UNION ALL SELECT 'topup',id,user_id,0,0,status FROM topups
 UNION ALL SELECT 'notification',rowid*2,0,0,0,
 CASE WHEN delivered_at IS NOT NULL THEN 'completed' WHEN next_attempt_at='9999-12-31' THEN 'paused' WHEN kind='recovery_owner' AND attempt_count>=6 THEN 'manual_review' ELSE 'pending' END FROM go_notification_outbox
 UNION ALL SELECT 'notification',rowid*2-1,customer_id,0,0,
 CASE WHEN delivered_at IS NOT NULL THEN 'completed' ELSE 'pending' END FROM go_financial_notifications
 UNION ALL SELECT 'capacity',c.rowid,coalesce(p.user_id,f.customer_id,0),c.panel_id,c.inbound_id,c.state
 FROM capacity_reservations c LEFT JOIN go_provisioning_operations o ON o.operation_id=c.operation_id
 LEFT JOIN orders p ON p.id=o.order_id LEFT JOIN go_free_key_operations f ON f.operation_id=c.operation_id)`
const recoveryPageSQL = recoveryListSQL + `
 SELECT kind,id,customer,panel,inbound,state FROM operations
 WHERE kind=? AND id>? AND (?=0 OR customer=?) AND (?='' OR state=?) ORDER BY id LIMIT 51`

func mountRecoveryReads(mux *http.ServeMux, store financeStore, authorize func(http.ResponseWriter, *http.Request, string, bool) (string, bool)) {
	read := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		requestedKind := r.PathValue("kind")
		if requestedKind == "" {
			requestedKind = r.URL.Query().Get("kind")
		}
		permissions := []string{"keys", "renewals", "customers"}
		if requestedKind == "topup" {
			permissions = []string{"customers"}
		}
		if requestedKind == "capacity" {
			permissions = []string{"customers"}
		}
		for _, permission := range permissions {
			if _, ok := authorize(w, r, permission, false); !ok {
				return
			}
		}
		if r.Pattern == "GET /api/recovery/overview" || requestedKind == "topup" || requestedKind == "notification" {
			for _, permission := range []string{"payments", "wallet"} {
				if _, ok := authorize(w, r, permission, false); !ok {
					return
				}
			}
		}
		if requestedKind == "notification" || requestedKind == "capacity" || r.Pattern == "GET /api/recovery/overview" {
			if _, ok := authorize(w, r, "panels", false); !ok {
				return
			}
		}
		if requestedKind == "notification" || r.Pattern == "GET /api/recovery/overview" {
			if _, ok := authorize(w, r, "monitoring", false); !ok {
				return
			}
		}
		if r.Pattern == "GET /api/recovery/overview" {
			var pending, processing, failed, reconcile, completed, review, blocked, retry int64
			err := store.shop.QueryRowContext(r.Context(), recoveryListSQL+`, flags AS (
				SELECT o.*, coalesce((SELECT active FROM emergency_events WHERE scope=0 ORDER BY id DESC LIMIT 1),0)
				OR coalesce((SELECT active FROM emergency_events WHERE scope=o.panel ORDER BY id DESC LIMIT 1),0) AS stopped
				FROM operations o)
				SELECT count(*) FILTER(WHERE state='pending' OR (state='reserved' AND kind!='renewal')),
				count(*) FILTER(WHERE state='working' OR (state='reserved' AND kind='renewal')),
				count(*) FILTER(WHERE state='failed'),count(*) FILTER(WHERE state IN ('unknown','recovery')),
				count(*) FILTER(WHERE state IN ('completed','complete')),
				(SELECT count(*) FROM recovery_reviews WHERE state IN ('open','deferred')),
				count(*) FILTER(WHERE stopped AND (state='pending' OR (state='reserved' AND kind!='renewal'))),
				(SELECT count(*) FROM recovery_reviews r JOIN recovery_history h ON h.kind=r.kind AND h.ref=r.ref AND h.revision=r.revision
				WHERE r.state='open' AND h.action IN ('request_evidence','evidence_claim','evidence_unavailable')
				AND (SELECT count(*) FROM recovery_history x WHERE x.kind=r.kind AND x.ref=r.ref AND x.action='evidence_claim')<5)
				FROM flags`).Scan(&pending, &processing, &failed, &reconcile, &completed, &review, &blocked, &retry)
			if err != nil {
				http.Error(w, "overview unavailable", 503)
				return
			}
			customerJSON(w, map[string]int64{"pending": pending, "processing": processing, "failed": failed, "reconciliation_required": reconcile, "completed": completed, "open_reviews": review, "emergency_blocked": blocked, "scheduled_evidence": retry})
			return
		}
		kind := r.URL.Query().Get("kind")
		detail := r.PathValue("kind") != ""
		if detail {
			kind = r.PathValue("kind")
		}
		switch kind {
		case "checkout", "manual", "free_key", "renewal", "topup", "notification", "capacity":
		default:
			http.Error(w, "invalid kind", 400)
			return
		}
		after, err := optionalPositiveQuery(r, "after")
		customer, customerErr := optionalPositiveQuery(r, "customer")
		if err != nil || customerErr != nil {
			http.Error(w, "invalid filter", 400)
			return
		}
		states := r.URL.Query()["state"]
		stateFilter := r.URL.Query().Get("state")
		if len(states) > 1 || len(stateFilter) > 32 {
			http.Error(w, "invalid state filter", 400)
			return
		}
		if stateFilter != "" {
			switch stateFilter {
			case "paused", "pending", "reserved", "working", "unknown", "recovery", "completed", "complete", "refunded", "declined", "approved", "rejected", "failed", "manual_review", "uncertain", "confirmed", "observed", "released":
			default:
				http.Error(w, "invalid state filter", 400)
				return
			}
		}
		if detail {
			id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if e != nil || id < 1 {
				http.Error(w, "invalid operation", 400)
				return
			}
			var state string
			var panel, inbound, user int64
			var stopped bool
			e = store.shop.QueryRowContext(r.Context(), recoveryListSQL+` SELECT state,panel,inbound,customer,
				(coalesce((SELECT active FROM emergency_events WHERE scope=0 ORDER BY id DESC LIMIT 1),0)
				OR coalesce((SELECT active FROM emergency_events WHERE scope=operations.panel ORDER BY id DESC LIMIT 1),0))
				FROM operations WHERE kind=? AND id=? AND (?=0 OR customer=?)`, kind, id, customer, customer).Scan(&state, &panel, &inbound, &user, &stopped)
			if errors.Is(e, sql.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			if e != nil {
				http.Error(w, "operation details unavailable", 503)
				return
			}
			classification := "none_recorded"
			actions := []string{}
			switch state {
			case "unknown", "recovery":
				classification = "ambiguous_remote_mutation"
				actions = append(actions, "request_evidence")
			case "working":
				classification = "dispatch_authorized"
			case "reserved":
				if kind == "renewal" {
					classification = "dispatch_authorized"
				} else if stopped {
					classification = "emergency_stop"
				} else {
					classification = "awaiting_dispatch"
				}
			case "failed":
				classification = "failure_recorded"
			}
			// These projections are diagnostic only. Never offer a generic retry,
			// refund, or release based on a notification or reservation state.
			if kind == "capacity" {
				actions = []string{}
				classification = "capacity_hold"
				if state == "uncertain" {
					classification = "ambiguous_remote_mutation"
				}
				if state == "released" {
					classification = "capacity_released"
				}
			}
			if kind == "notification" {
				actions = []string{}
				classification = "delivery_pending"
				if state == "completed" {
					classification = "delivery_recorded"
				}
				if state == "manual_review" {
					classification = "delivery_attempts_exhausted"
				}
			}
			if kind == "topup" {
				actions = []string{}
				classification = "payment_review"
				if state != "pending" {
					classification = "payment_decision_recorded"
				}
			}
			customerJSON(w, map[string]any{"kind": kind, "id": id, "state": state, "customer": user, "panel": panel, "inbound": inbound, "emergency_stop": stopped, "classification": classification, "review_actions": actions})
			return
		}
		rows, err := store.shop.QueryContext(r.Context(), recoveryPageSQL, kind, after, customer, customer, stateFilter, stateFilter)
		if err != nil {
			http.Error(w, "operation history unavailable", 503)
			return
		}
		defer rows.Close()
		type entry struct {
			Kind, State                  string
			ID, Customer, Panel, Inbound int64
		}
		items := []entry{}
		for rows.Next() {
			var v entry
			if err := rows.Scan(&v.Kind, &v.ID, &v.Customer, &v.Panel, &v.Inbound, &v.State); err != nil {
				http.Error(w, "operation history unavailable", 503)
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "operation history unavailable", 503)
			return
		}
		more := len(items) > 50
		if more {
			items = items[:50]
		}
		customerJSON(w, map[string]any{"items": items, "has_more": more})
	}
	mux.HandleFunc("GET /api/recovery/operations", read)
	mux.HandleFunc("GET /api/recovery/overview", read)
	mux.HandleFunc("GET /api/recovery/operations/{kind}/{id}", read)
}
