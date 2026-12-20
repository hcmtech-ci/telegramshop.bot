package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// All console mutations use the existing session, permission, Origin, CSRF
// and recent-verification checks. Authorization is rechecked before writes.
func consoleF05Actor(w http.ResponseWriter, r *http.Request, security securityStore, clock func() time.Time, origin, permission string, write bool) (securityActor, string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || !sessionPattern.MatchString(cookie.Value) {
		http.Error(w, "authentication required", 401)
		return securityActor{}, "", false
	}
	actor, err := security.session(r.Context(), cookie.Value, clock())
	if err != nil || !actor.allows(permission) {
		http.Error(w, "permission denied", 403)
		return actor, "", false
	}
	if write {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(cookie.Value, r.PostForm.Get("csrf")) {
			http.Error(w, "invalid request", 403)
			return actor, "", false
		}
		now := clock().Unix()
		var ok int
		if security.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM admin_security_events WHERE created_at>? AND created_at<=? AND action=?)", now-300, now, financeReauthEvent(cookie.Value)).Scan(&ok) != nil || ok != 1 {
			http.Error(w, "recent verification required", 403)
			return actor, "", false
		}
	}
	return actor, cookie.Value, true
}

func mountConsoleRedeem(mux *http.ServeMux, store financeStore, clock func() time.Time, origin string) {
	mountConsoleRedeemManagement(mux, store, clock, origin)
	mux.HandleFunc("POST /api/console/redeem-batches", func(w http.ResponseWriter, r *http.Request) {
		actor, token, ok := consoleF05Actor(w, r, store.security, clock, origin, "keys", true)
		if !ok {
			return
		}
		group, e1 := strconv.ParseInt(r.PostForm.Get("group_id"), 10, 64)
		days, e2 := strconv.ParseInt(r.PostForm.Get("days"), 10, 64)
		devices, e3 := strconv.ParseInt(r.PostForm.Get("devices"), 10, 64)
		nonce := r.PostForm.Get("idempotency_key")
		if e1 != nil || e2 != nil || e3 != nil || group < 1 || days < 1 || days > 3650 || devices < 1 || devices > 10000 || len(nonce) < 16 || len(nonce) > 128 {
			http.Error(w, "invalid batch", 400)
			return
		}
		batch := hashText("console-redeem:" + strconv.FormatInt(actor.ID, 10) + ":" + nonce)
		fingerprint := hashText(strconv.FormatInt(group, 10) + ":" + strconv.FormatInt(days, 10) + ":" + strconv.FormatInt(devices, 10))
		codes := []string{}
		stamp := clock().UTC().Format(time.RFC3339Nano)
		err := financeTransaction(r.Context(), store.shop, func(c *sql.Conn) error {
			current, err := store.security.session(r.Context(), token, clock())
			if err != nil || !current.allows("keys") {
				return errInvalid
			}
			var deleted int
			if err = c.QueryRowContext(r.Context(), "SELECT count(*) FROM console_system_audit WHERE action='redeem_batch_deleted' AND target=?", hashText(batch)).Scan(&deleted); err != nil {
				return err
			}
			if deleted != 0 {
				return errConflict
			}
			var telegram int64
			if err = store.security.db.QueryRowContext(r.Context(), "SELECT coalesce(telegram_id,0) FROM admin_accounts WHERE id=? AND active=1", current.ID).Scan(&telegram); err != nil {
				return err
			}
			rows, err := c.QueryContext(r.Context(), "SELECT r.code,e.detail FROM redeem_codes r JOIN go_redeem_events e ON e.code=r.code AND e.action='created' WHERE r.batch_id=? ORDER BY r.code", batch)
			if err != nil {
				return err
			}
			for rows.Next() {
				var code, detail string
				if err = rows.Scan(&code, &detail); err != nil {
					rows.Close()
					return err
				}
				if !strings.HasPrefix(detail, "console:"+fingerprint+":actor:"+strconv.FormatInt(current.ID, 10)+":") {
					rows.Close()
					return errConflict
				}
				codes = append(codes, code)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			if len(codes) > 0 {
				if len(codes) != 5 {
					return errConflict
				}
				return nil
			}
			var active int
			if err = c.QueryRowContext(r.Context(), "SELECT count(*) FROM server_groups WHERE id=? AND status='active'", group).Scan(&active); err != nil || active != 1 {
				return errConflict
			}
			for i := 0; i < 5; i++ {
				code, err := newRedeemCode()
				if err != nil {
					return err
				}
				res, err := c.ExecContext(r.Context(), "INSERT INTO free_keys(admin_id,user_id,plan,months,devices,panel_id,inbound_id,created,duration_days) VALUES(?,0,'FREE',NULL,?,NULL,NULL,?,?)", telegram, devices, stamp, days)
				if err != nil {
					return err
				}
				id, err := res.LastInsertId()
				if err != nil {
					return err
				}
				if _, err = c.ExecContext(r.Context(), "INSERT INTO free_key_allocation_groups VALUES(?,?)", id, group); err != nil {
					return err
				}
				if _, err = c.ExecContext(r.Context(), "INSERT INTO redeem_codes(code,admin_id,free_key_id,batch_id,created,is_active,usage_limit,use_count) VALUES(?,?,?,?,?,1,1,0)", code, telegram, id, batch, stamp); err != nil {
					return err
				}
				if _, err = c.ExecContext(r.Context(), "INSERT INTO go_redeem_events(code,free_key_id,customer_id,action,created_at,detail) VALUES(?,?,0,'created',?,?)", code, id, stamp, "console:"+fingerprint+":actor:"+strconv.FormatInt(current.ID, 10)+":"+current.Role); err != nil {
					return err
				}
				codes = append(codes, code)
			}
			return nil
		})
		if err != nil {
			financialResponse(w, err)
			return
		}
		sort.Strings(codes)
		customerJSON(w, map[string]any{"codes": codes, "group_id": group, "usage_limit": 1})
	})
}

// A short-lived signed review binds the displayed terms to the operation and
// session. No remote identity or credentials are returned to the browser.
type consoleRenewalReview struct {
	ID, Price, Bytes, Days, At int64
	DataPolicy, TimePolicy     string
	Before                     renewalSnapshot
	IdentityHash               string
	Target                     renewalLimits
}

func signConsoleReview(token string, review consoleRenewalReview) string {
	b, _ := json.Marshal(review)
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("console-renewal-v1:"))
	m.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
func parseConsoleReview(token, encoded string, now time.Time) (consoleRenewalReview, error) {
	var v consoleRenewalReview
	parts := strings.Split(encoded, ".")
	if len(parts) != 2 || len(encoded) > 4096 {
		return v, errInvalid
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		return v, errInvalid
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return v, errInvalid
	}
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("console-renewal-v1:"))
	m.Write(b)
	if !hmac.Equal(sig, m.Sum(nil)) || json.Unmarshal(b, &v) != nil || v.At > now.UnixMilli() || now.UnixMilli()-v.At > 60000 {
		return v, errConflict
	}
	return v, nil
}
func mountConsoleRenewal(mux *http.ServeMux, store financeStore, clock func() time.Time, origin string, remote renewalRemote) {
	mux.HandleFunc("GET /api/console/keys/{kind}/{id}/automation", func(w http.ResponseWriter, r *http.Request) {
		actor, _, ok := consoleF05Actor(w, r, store.security, clock, origin, "renewals", false)
		if !ok {
			return
		}
		if !actor.allows("keys") || !actor.allows("customers") {
			http.Error(w, "permission denied", 403)
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		kind := r.PathValue("kind")
		if e != nil || id < 1 || (kind != "o" && kind != "f") {
			http.Error(w, "invalid key", 400)
			return
		}
		rows, e := store.shop.QueryContext(r.Context(), "SELECT m.id,m.state,m.trigger_kind,m.trigger_value,m.approved_price_mmk,m.consented_at,m.data_policy,m.time_policy,m.max_per_execution_mmk,m.spending_limit_mmk,m.max_executions FROM go_automation_mandates m WHERE m.key_kind=? AND m.key_id=? AND m.kind='renewal' ORDER BY m.created_at DESC LIMIT 100", kind, id)
		if e != nil {
			http.Error(w, "consent unavailable", 503)
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, state, trigger, stamp, dataPolicy, timePolicy string
			var value, price, maximum, budget, executions int64
			if rows.Scan(&id, &state, &trigger, &value, &price, &stamp, &dataPolicy, &timePolicy, &maximum, &budget, &executions) != nil {
				http.Error(w, "consent unavailable", 503)
				return
			}
			items = append(items, map[string]any{"id": id, "state": state, "trigger": trigger, "trigger_value": value, "price_mmk": strconv.FormatInt(price, 10), "consented_at": stamp, "data_policy": dataPolicy, "time_policy": timePolicy, "max_per_execution_mmk": strconv.FormatInt(maximum, 10), "spending_limit_mmk": strconv.FormatInt(budget, 10), "max_executions": executions})
		}
		if rows.Err() != nil {
			http.Error(w, "consent unavailable", 503)
			return
		}
		customerJSON(w, map[string]any{"items": items})
	})

	// Revocation stops a mandate; only the customer can authorize a new one.
	mux.HandleFunc("POST /api/console/keys/{kind}/{id}/automation/{mandate}/revoke", func(w http.ResponseWriter, r *http.Request) {
		actor, _, ok := consoleF05Actor(w, r, store.security, clock, origin, "renewals", true)
		if !ok {
			return
		}
		if !actor.allows("keys") || !actor.allows("customers") {
			http.Error(w, "permission denied", http.StatusForbidden)
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		kind, mandate := r.PathValue("kind"), r.PathValue("mandate")
		if err != nil || id < 1 || (kind != "o" && kind != "f") || len(mandate) < 16 || len(mandate) > 128 {
			http.Error(w, "invalid key or mandate", http.StatusBadRequest)
			return
		}
		stamp := automationNow(clock())
		err = financeTransaction(r.Context(), store.shop, func(c *sql.Conn) error {
			var customer int64
			if err := c.QueryRowContext(r.Context(), `SELECT customer_id FROM go_automation_mandates
				WHERE id=? AND kind='renewal' AND key_kind=? AND key_id=? AND state IN ('active','suspended')`, mandate, kind, id).Scan(&customer); err != nil {
				return errConflict
			}
			res, err := c.ExecContext(r.Context(), `UPDATE go_automation_mandates SET state='revoked',revoked_at=?,updated_at=?,
				last_result='admin_revoked',revision=revision+1 WHERE id=? AND key_kind=? AND key_id=? AND state IN ('active','suspended')`, stamp, stamp, mandate, kind, id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil || n != 1 {
				return errConflict
			}
			return appendAutomationAudit(r.Context(), c, mandate, customer, "admin", actor.ID, "revoked_by_admin", `{"source":"console"}`, stamp)
		})
		automationResponse(w, err)
	})

	mux.HandleFunc("POST /api/console/renewals/{id}/preview", func(w http.ResponseWriter, r *http.Request) {
		_, token, ok := consoleF05Actor(w, r, store.security, clock, origin, "renewals", true)
		if !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id < 1 || remote == nil {
			http.Error(w, "preview unavailable", 400)
			return
		}
		data, tm := r.PostForm.Get("data_policy"), r.PostForm.Get("time_policy")
		if (data != "add" && data != "replace" && data != "keep") || (tm != "add" && tm != "replace" && tm != "keep") || (data == "keep" && tm == "keep") {
			http.Error(w, "invalid policies", 400)
			return
		}
		op, e := findRenewal(r.Context(), store.shop, id)
		if e != nil || op.State != "pending" {
			financialResponse(w, errConflict)
			return
		}
		before, e := remote.Read(r.Context(), op)
		if e != nil || before.Identity == "" {
			http.Error(w, "remote evidence unavailable", 503)
			return
		}
		now := clock()
		target, e := calculateRenewalTerms(before.Snapshot, op.Bytes, op.Days, now.UnixMilli(), data, tm, op.unlimitedTerms)
		if e != nil {
			financialResponse(w, e)
			return
		}
		review := consoleRenewalReview{id, op.Price, op.Bytes, op.Days, now.UnixMilli(), data, tm, before.Snapshot, hashText(before.Identity), target}
		remaining := int64(0)
		if before.Snapshot.Quota > 0 {
			remaining = max(int64(0), before.Snapshot.Quota-before.Snapshot.Up-before.Snapshot.Down)
		}
		customerJSON(w, map[string]any{"price_mmk": strconv.FormatInt(op.Price, 10), "current_quota_bytes": strconv.FormatInt(before.Snapshot.Quota, 10), "used_bytes": strconv.FormatInt(before.Snapshot.Up+before.Snapshot.Down, 10), "remaining_bytes": strconv.FormatInt(remaining, 10), "current_expiry_ms": before.Snapshot.Expiry, "new_quota_bytes": strconv.FormatInt(target.Quota, 10), "new_expiry_ms": target.Expiry, "review_token": signConsoleReview(token, review)})
	})
	mux.HandleFunc("POST /api/console/renewals/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		_, token, ok := consoleF05Actor(w, r, store.security, clock, origin, "renewals", true)
		if !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		review, err := parseConsoleReview(token, r.PostForm.Get("review_token"), clock())
		if e != nil || id < 1 || err != nil || review.ID != id || remote == nil {
			financialResponse(w, errConflict)
			return
		}
		financialResponse(w, store.processRenewalInternal(r.Context(), token, id, review.DataPolicy, review.TimePolicy, false, remote, clock(), nil, review))
	})
}
