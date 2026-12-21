package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func mountAutomationAdmin(mux *http.ServeMux, security securityStore, shop *sql.DB, clock func() time.Time, origin string) {
	read := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || !sessionPattern.MatchString(cookie.Value) {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return false
		}
		actor, err := security.session(r.Context(), cookie.Value, clock())
		if err != nil || !actor.allows("keys") {
			http.Error(w, "permission denied", http.StatusForbidden)
			return false
		}
		return true
	}
	write := func(w http.ResponseWriter, r *http.Request, ownerOnly bool) (string, securityActor, bool) {
		if !read(w, r) {
			return "", securityActor{}, false
		}
		cookie, _ := r.Cookie(sessionCookie)
		actor, err := security.session(r.Context(), cookie.Value, clock())
		if err != nil {
			http.Error(w, "permission denied", http.StatusForbidden)
			return "", securityActor{}, false
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(cookie.Value, r.PostForm.Get("csrf")) {
			http.Error(w, "invalid request", http.StatusForbidden)
			return "", actor, false
		}
		if ownerOnly && actor.Role != "owner" {
			http.Error(w, "Owner access required", http.StatusForbidden)
			return "", actor, false
		}
		verified, err := security.recentVerification(r.Context(), cookie.Value, clock())
		if err != nil || !verified {
			http.Error(w, "recent password verification required", http.StatusForbidden)
			return "", actor, false
		}
		return cookie.Value, actor, true
	}
	mux.HandleFunc("GET /api/admin/automation/policy", func(w http.ResponseWriter, r *http.Request) {
		if !read(w, r) {
			return
		}
		var enabled, renewals, retries, cooldown, minFrequency, maxFrequency, maxExecutions int
		var maxPerExecution, maxSpending int64
		var missed, updated string
		if err := shop.QueryRowContext(r.Context(), `SELECT enabled,renewal_enabled,max_retries,retry_cooldown_minutes,min_frequency_minutes,max_frequency_minutes,max_per_execution_mmk,max_spending_limit_mmk,max_execution_count,missed_schedule_policy,updated_at FROM go_automation_policy WHERE id=1`).Scan(&enabled, &renewals, &retries, &cooldown, &minFrequency, &maxFrequency, &maxPerExecution, &maxSpending, &maxExecutions, &missed, &updated); err != nil {
			http.Error(w, "automation policy unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"enabled": enabled == 1, "renewal_enabled": renewals == 1, "max_retries": retries, "retry_cooldown_minutes": cooldown, "min_frequency_minutes": minFrequency, "max_frequency_minutes": maxFrequency, "max_per_execution_mmk": maxPerExecution, "max_spending_limit_mmk": maxSpending, "max_execution_count": maxExecutions, "missed_schedule_policy": missed, "updated_at": updated})
	})
	mux.HandleFunc("GET /api/admin/automation/mandates", func(w http.ResponseWriter, r *http.Request) {
		if !read(w, r) {
			return
		}
		rows, err := shop.QueryContext(r.Context(), `SELECT id,customer_id,kind,key_kind,key_id,group_id,group_plan_id,approved_price_mmk,plan_revision,state,next_eligible_at,last_result,revision FROM go_automation_mandates ORDER BY updated_at DESC,id LIMIT 500`)
		if err != nil {
			http.Error(w, "automation mandates unavailable", 503)
			return
		}
		defer rows.Close()
		type item struct {
			ID           string `json:"id"`
			CustomerID   int64  `json:"customer_id"`
			Kind         string `json:"kind"`
			KeyKind      string `json:"key_kind,omitempty"`
			KeyID        int64  `json:"key_id,omitempty"`
			GroupID      int64  `json:"group_id"`
			GroupPlanID  int64  `json:"group_plan_id"`
			Price        int64  `json:"approved_price_mmk"`
			PlanRevision int64  `json:"plan_revision"`
			State        string `json:"state"`
			Next         string `json:"next_eligible_at"`
			Last         string `json:"last_result"`
			Revision     int64  `json:"revision"`
		}
		items := []item{}
		for rows.Next() {
			var v item
			if err := rows.Scan(&v.ID, &v.CustomerID, &v.Kind, &v.KeyKind, &v.KeyID, &v.GroupID, &v.GroupPlanID, &v.Price, &v.PlanRevision, &v.State, &v.Next, &v.Last, &v.Revision); err != nil {
				http.Error(w, "automation mandates unavailable", 503)
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "automation mandates unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	})
	mux.HandleFunc("GET /api/admin/automation/executions", func(w http.ResponseWriter, r *http.Request) {
		if !read(w, r) {
			return
		}
		rows, err := shop.QueryContext(r.Context(), `SELECT id,mandate_id,mandate_revision,customer_id,kind,state,amount_mmk,order_id,renewal_id,claimed_at,completed_at,attempt_count,last_error_code FROM go_automation_executions ORDER BY claimed_at DESC,id LIMIT 500`)
		if err != nil {
			http.Error(w, "automation history unavailable", 503)
			return
		}
		defer rows.Close()
		type item struct {
			ID              string         `json:"id"`
			MandateID       string         `json:"mandate_id"`
			MandateRevision int64          `json:"mandate_revision"`
			CustomerID      int64          `json:"customer_id"`
			Kind            string         `json:"kind"`
			State           string         `json:"state"`
			Amount          int64          `json:"amount_mmk"`
			OrderID         sql.NullInt64  `json:"-"`
			RenewalID       sql.NullInt64  `json:"-"`
			Claimed         string         `json:"claimed_at"`
			Completed       sql.NullString `json:"-"`
			Attempts        int            `json:"attempt_count"`
			ErrorCode       string         `json:"last_error_code"`
		}
		items := []item{}
		for rows.Next() {
			var v item
			if err := rows.Scan(&v.ID, &v.MandateID, &v.MandateRevision, &v.CustomerID, &v.Kind, &v.State, &v.Amount, &v.OrderID, &v.RenewalID, &v.Claimed, &v.Completed, &v.Attempts, &v.ErrorCode); err != nil {
				http.Error(w, "automation history unavailable", 503)
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "automation history unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	})
	mux.HandleFunc("GET /api/admin/automation/audit", func(w http.ResponseWriter, r *http.Request) {
		if !read(w, r) {
			return
		}
		rows, err := shop.QueryContext(r.Context(), `SELECT id,mandate_id,customer_id,actor_type,actor_id,action,details_json,created_at FROM go_automation_audit ORDER BY id DESC LIMIT 500`)
		if err != nil {
			http.Error(w, "automation audit unavailable", 503)
			return
		}
		defer rows.Close()
		type item struct {
			ID         int64  `json:"id"`
			MandateID  string `json:"mandate_id"`
			CustomerID int64  `json:"customer_id"`
			ActorType  string `json:"actor_type"`
			ActorID    int64  `json:"actor_id"`
			Action     string `json:"action"`
			Details    string `json:"details"`
			CreatedAt  string `json:"created_at"`
		}
		items := []item{}
		for rows.Next() {
			var v item
			if err := rows.Scan(&v.ID, &v.MandateID, &v.CustomerID, &v.ActorType, &v.ActorID, &v.Action, &v.Details, &v.CreatedAt); err != nil {
				http.Error(w, "automation audit unavailable", 503)
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "automation audit unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	})
	mux.HandleFunc("POST /api/admin/automation/policy", func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := write(w, r, true)
		if !ok {
			return
		}
		enabledRaw := r.PostForm.Get("enabled")
		if r.PostForm.Has("purchase_enabled") {
			http.Error(w, "recurring purchases are no longer supported", 400)
			return
		}
		renewalRaw := r.PostForm.Get("renewal_enabled")
		for _, v := range []string{enabledRaw, renewalRaw} {
			if v != "0" && v != "1" {
				http.Error(w, "invalid automation policy", 400)
				return
			}
		}
		retries, e1 := strconv.Atoi(r.PostForm.Get("max_retries"))
		cooldown, e2 := strconv.Atoi(r.PostForm.Get("retry_cooldown_minutes"))
		minFrequency, e3 := strconv.Atoi(r.PostForm.Get("min_frequency_minutes"))
		maxFrequency, e4 := strconv.Atoi(r.PostForm.Get("max_frequency_minutes"))
		maxExecutions, e5 := strconv.Atoi(r.PostForm.Get("max_execution_count"))
		maxPerExecution, e6 := strconv.ParseInt(r.PostForm.Get("max_per_execution_mmk"), 10, 64)
		maxSpending, e7 := strconv.ParseInt(r.PostForm.Get("max_spending_limit_mmk"), 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || e7 != nil || retries < 0 || retries > 5 || cooldown < 15 || cooldown > 10080 || minFrequency < 1440 || maxFrequency > 525600 || maxFrequency < minFrequency || maxExecutions < 1 || maxExecutions > 365 || maxPerExecution < 1 || maxPerExecution > 1_000_000_000_000 || maxSpending < maxPerExecution || maxSpending > 1_000_000_000_000 {
			http.Error(w, "invalid automation policy", 400)
			return
		}
		if enabledRaw == "0" && renewalRaw == "1" {
			http.Error(w, "automation type cannot be enabled while global automation is disabled", 400)
			return
		}
		details, _ := json.Marshal(map[string]any{"enabled": enabledRaw == "1", "renewal_enabled": renewalRaw == "1", "max_retries": retries, "retry_cooldown_minutes": cooldown, "min_frequency_minutes": minFrequency, "max_frequency_minutes": maxFrequency, "max_per_execution_mmk": maxPerExecution, "max_spending_limit_mmk": maxSpending, "max_execution_count": maxExecutions, "missed_schedule_policy": "skip"})
		stamp := automationNow(clock())
		err := financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			if _, err := c.ExecContext(r.Context(), `UPDATE go_automation_policy SET enabled=?,purchase_enabled=0,renewal_enabled=?,max_retries=?,retry_cooldown_minutes=?,min_frequency_minutes=?,max_frequency_minutes=?,max_per_execution_mmk=?,max_spending_limit_mmk=?,max_execution_count=?,missed_schedule_policy='skip',updated_at=? WHERE id=1`, enabledRaw, renewalRaw, retries, cooldown, minFrequency, maxFrequency, maxPerExecution, maxSpending, maxExecutions, stamp); err != nil {
				return err
			}
			_, err := c.ExecContext(r.Context(), `INSERT INTO go_automation_audit(mandate_id,customer_id,actor_type,actor_id,action,details_json,created_at) VALUES('',0,'admin',?,'global_policy_changed',?,?)`, actor.ID, string(details), stamp)
			return err
		})
		automationResponse(w, err)
	})
	mux.HandleFunc("POST /api/admin/automation/mandates/{id}/suspend", func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := write(w, r, false)
		if !ok {
			return
		}
		reason := r.PostForm.Get("reason")
		if len(reason) < 3 || len(reason) > 256 {
			http.Error(w, "reason required", 400)
			return
		}
		id := r.PathValue("id")
		stamp := automationNow(clock())
		err := financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			var customer int64
			if err := c.QueryRowContext(r.Context(), `SELECT customer_id FROM go_automation_mandates WHERE id=?`, id).Scan(&customer); err != nil {
				return err
			}
			res, err := c.ExecContext(r.Context(), `UPDATE go_automation_mandates SET state='suspended',last_result='admin_suspended',revision=revision+1,updated_at=? WHERE id=? AND state='active'`, stamp, id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return errConflict
			}
			details, _ := json.Marshal(map[string]string{"reason": reason})
			return appendAutomationAudit(r.Context(), c, id, customer, "admin", actor.ID, "suspended", string(details), stamp)
		})
		automationResponse(w, err)
	})
}
