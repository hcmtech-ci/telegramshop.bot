package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func mountConsolePaymentAccounts(mux *http.ServeMux, security securityStore, shop *sql.DB, clock func() time.Time, origin string) {
	authorize := func(w http.ResponseWriter, r *http.Request, write bool) (securityActor, string, bool) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || !sessionPattern.MatchString(cookie.Value) {
			http.Error(w, "authentication required", 401)
			return securityActor{}, "", false
		}
		actor, err := security.session(r.Context(), cookie.Value, clock())
		if err != nil || !actor.allows("payments") {
			http.Error(w, "permission denied", 403)
			return actor, "", false
		}
		if write {
			r.Body = http.MaxBytesReader(w, r.Body, 800000)
			if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(cookie.Value, r.PostForm.Get("csrf")) {
				http.Error(w, "invalid request", 403)
				return actor, "", false
			}
			n := clock().Unix()
			var ok int
			if security.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM admin_security_events WHERE created_at>? AND created_at<=? AND action=?)`, n-300, n, financeReauthEvent(cookie.Value)).Scan(&ok) != nil || ok != 1 {
				http.Error(w, "recent verification required", 403)
				return actor, "", false
			}
		}
		var username string
		if security.db.QueryRowContext(r.Context(), "SELECT username FROM admin_accounts WHERE id=? AND active=1", actor.ID).Scan(&username) != nil {
			http.Error(w, "permission denied", 403)
			return actor, "", false
		}
		return actor, username, true
	}
	mux.HandleFunc("GET /api/console/payment-accounts/{id}/qr", func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := authorize(w, r, false); !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var data []byte
		if e != nil || id < 1 || shop.QueryRowContext(r.Context(), "SELECT qr_png FROM kbzpay_accounts WHERE id=?", id).Scan(&data) != nil || len(data) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("POST /api/console/payment-accounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		actor, user, ok := authorize(w, r, true)
		if !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id < 0 {
			http.Error(w, "invalid account", 400)
			return
		}
		if r.PostForm.Get("action") == "delete" {
			if id < 1 || r.PostForm.Get("confirm") != "true" {
				http.Error(w, "confirmation required", 400)
				return
			}
			err := financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
				cookie, _ := r.Cookie(sessionCookie)
				current, e := security.session(r.Context(), cookie.Value, clock())
				if e != nil || !current.allows("payments") {
					return errInvalid
				}
				var used int
				if e = c.QueryRowContext(r.Context(), "SELECT count(*) FROM topups WHERE payment_account_id=?", id).Scan(&used); e != nil {
					return e
				}
				if used > 0 {
					return errConflict
				}
				res, e := c.ExecContext(r.Context(), "DELETE FROM kbzpay_accounts WHERE id=?", id)
				if e != nil {
					return e
				}
				n, _ := res.RowsAffected()
				if n != 1 {
					return errConflict
				}
				_, e = c.ExecContext(r.Context(), "INSERT INTO shop_settings_audit(actor_account_id,actor_username,actor_role,entity,entity_id,action) VALUES(?,?,?,'kbzpay_accounts',?,'remove')", actor.ID, user, actor.Role, id)
				return e
			})
			financialResponse(w, err)
			return
		}
		name, number, instructions := strings.TrimSpace(r.PostForm.Get("name")), strings.TrimSpace(r.PostForm.Get("account_number")), strings.TrimSpace(r.PostForm.Get("instructions"))
		active, e := strconv.ParseBool(r.PostForm.Get("active"))
		if e != nil || name == "" || number == "" || len(name) > 120 || len(number) > 80 || len(instructions) > 2000 {
			http.Error(w, "invalid account", 400)
			return
		}
		var qr []byte
		if encoded := r.PostForm.Get("qr"); encoded != "" {
			raw, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil || len(raw) > 512000 {
				http.Error(w, "invalid image", 400)
				return
			}
			cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil || (format != "png" && format != "jpeg") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
				http.Error(w, "invalid image", 400)
				return
			}
			img, _, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				http.Error(w, "invalid image", 400)
				return
			}
			var out bytes.Buffer
			if png.Encode(&out, img) != nil || out.Len() > 4000000 {
				http.Error(w, "invalid image", 400)
				return
			}
			qr = out.Bytes()
		}
		err := financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			current, err := security.session(r.Context(), func() string { cookie, _ := r.Cookie(sessionCookie); return cookie.Value }(), clock())
			if err != nil || !current.allows("payments") {
				return errInvalid
			}
			action := "edit"
			if id == 0 {
				result, err := c.ExecContext(r.Context(), "INSERT INTO kbzpay_accounts(name,account_number,instructions,active,qr_png) VALUES(?,?,?,?,?)", name, number, instructions, active, qr)
				if err != nil {
					return err
				}
				id, err = result.LastInsertId()
				if err != nil {
					return err
				}
				action = "create"
			} else {
				var exists int
				if err := c.QueryRowContext(r.Context(), "SELECT 1 FROM kbzpay_accounts WHERE id=?", id).Scan(&exists); err != nil {
					return err
				}
				if qr != nil || r.PostForm.Get("remove_qr") == "true" {
					_, err = c.ExecContext(r.Context(), "UPDATE kbzpay_accounts SET name=?,account_number=?,instructions=?,active=?,qr_png=? WHERE id=?", name, number, instructions, active, qr, id)
				} else {
					_, err = c.ExecContext(r.Context(), "UPDATE kbzpay_accounts SET name=?,account_number=?,instructions=?,active=? WHERE id=?", name, number, instructions, active, id)
				}
				if err != nil {
					return err
				}
			}
			_, err = c.ExecContext(r.Context(), "INSERT INTO shop_settings_audit(actor_account_id,actor_username,actor_role,entity,entity_id,action) VALUES(?,?,?,'kbzpay_accounts',?,?)", actor.ID, user, actor.Role, id, action)
			return err
		})
		financialResponse(w, err)
	})
}

// Each projection is deliberately explicit. Never select client_info, proof_file,
// panel credentials, or connection secrets for a management list.
type shopProjection struct {
	permission, query, search, status, customer string
}

var consoleShopProjections = map[string]shopProjection{
	"groups":       {"plans", `SELECT id,display_name name,country_code,status FROM server_groups`, "id||' '||name||' '||country_code", "status", ""},
	"plans":        {"plans", `SELECT p.id,p.group_id,g.display_name group_name,g.country_code,p.code,p.name,p.quota_gb,p.validity_days,p.price_mmk,p.device_limit,p.active,p.updated_at,p.unlimited_data,p.unlimited_validity FROM group_plans p JOIN server_groups g ON g.id=p.group_id`, "id||' '||name||' '||group_name||' '||code", "", ""},
	"customers":    {"customers", `SELECT u.id,coalesce(u.name,'') name,coalesce(u.username,'') username,coalesce(u.blocked_until,'') blocked_until,CASE WHEN julianday(u.blocked_until)>julianday('now') THEN 'blocked' ELSE 'active' END status,u.created FROM users u`, "id||' '||name||' '||username", "status", "id"},
	"orders":       {"keys", `SELECT o.id,o.user_id customer_id,coalesce(u.name,'') customer_name,coalesce(o.plan,'') plan,coalesce(o.amount,0) amount_mmk,coalesce(o.status,'') status,o.created,coalesce(g.display_name,'') group_name,coalesce(o.server_group_id,0) group_id FROM orders o LEFT JOIN users u ON u.id=o.user_id LEFT JOIN server_groups g ON g.id=o.server_group_id`, "id||' '||customer_id||' '||customer_name||' '||plan", "status", "customer_id"},
	"renewals":     {"renewals", `SELECT r.id,r.user_id customer_id,coalesce(u.name,'') customer_name,r.key_kind,r.key_id,r.plan_name plan,r.price_mmk amount_mmk,r.purchased_bytes,r.duration_days,r.status,r.created_at,r.unlimited_data,r.unlimited_validity,coalesce(g.display_name,'') group_name,coalesce(r.group_plan_id,0) group_plan_id,coalesce(r.data_policy,'') data_policy,coalesce(r.time_policy,'') time_policy FROM key_renewals r LEFT JOIN users u ON u.id=r.user_id LEFT JOIN server_groups g ON g.id=r.server_group_id`, "id||' '||customer_id||' '||customer_name||' '||plan", "status", "customer_id"},
	"wallet":       {"wallet", `SELECT id,coalesce(name,'') name,balance balance_mmk FROM users`, "id||' '||name", "", ""},
	"transactions": {"wallet", `SELECT l.id,l.user_id customer_id,coalesce(u.name,'') customer_name,l.delta delta_mmk,coalesce(l.note,'') reason,l.created FROM ledger l LEFT JOIN users u ON u.id=l.user_id`, "id||' '||customer_id||' '||customer_name||' '||reason", "", "customer_id"},
	"topups":       {"payments", `SELECT t.id,t.user_id customer_id,coalesce(u.name,'') customer_name,t.amount amount_mmk,t.status,t.created,CASE WHEN coalesce(t.proof_file,'')<>'' THEN 1 ELSE 0 END has_proof,coalesce(a.reason,'') review_reason,coalesce(a.created_at,'') reviewed_at FROM topups t LEFT JOIN users u ON u.id=t.user_id LEFT JOIN go_financial_actions a ON a.id='topup:'||t.id`, "id||' '||customer_id||' '||customer_name", "status", "customer_id"},
	"accounts":     {"payments", `SELECT id,name,account_number,instructions,active,CASE WHEN length(coalesce(qr_png,''))>0 THEN 1 ELSE 0 END has_qr FROM kbzpay_accounts`, "id||' '||name", "", ""},
	"redeem": {"keys", `SELECT r.code id,r.is_active active,r.usage_limit,r.use_count,coalesce(r.expires_at,'') expires_at,r.created,f.plan,coalesce(f.duration_days,0) duration_days,coalesce(g.display_name,'') group_name,
	CASE WHEN coalesce(r.use_count,0)=0 AND r.used_by IS NULL AND r.used_at IS NULL
	AND coalesce(f.user_id,0)=0 AND f.panel_id IS NULL AND f.inbound_id IS NULL AND coalesce(f.client_info,'')=''
	AND NOT EXISTS(SELECT 1 FROM go_free_key_operations o WHERE o.code=r.code OR o.free_key_id=f.id)
	AND NOT EXISTS(SELECT 1 FROM go_redeem_events e WHERE e.code=r.code AND e.action IN ('claimed','completed','reconciled'))
	AND NOT EXISTS(SELECT 1 FROM redeem_codes other WHERE other.free_key_id=f.id AND other.code<>r.code)
	THEN 1 ELSE 0 END can_delete
	FROM redeem_codes r JOIN free_keys f ON f.id=r.free_key_id LEFT JOIN free_key_allocation_groups a ON a.free_key_id=f.id LEFT JOIN server_groups g ON g.id=a.group_id`, "id||' '||plan||' '||group_name", "", ""},
	"keys": {"keys", `SELECT 'o' kind,o.id,o.user_id customer_id,coalesce(o.plan,'') plan,coalesce(o.status,'') status,coalesce(o.panel_id,0) panel_id,coalesce(o.inbound_id,0) inbound_id,coalesce(o.quota_gb,'') quota_gb,coalesce(o.validity_days,0) validity_days FROM orders o WHERE o.status='completed' AND o.deleted_at IS NULL UNION ALL SELECT 'f',f.id,f.user_id,f.plan,'completed',coalesce(f.panel_id,0),coalesce(f.inbound_id,0),'',coalesce(f.duration_days,0) FROM free_keys f WHERE f.deleted_at IS NULL AND f.user_id>0`, "id||' '||customer_id||' '||plan", "status", "customer_id"},
}

func mountConsoleShop(mux *http.ServeMux, store securityStore, shop *sql.DB, clock func() time.Time) {
	mux.HandleFunc("GET /api/console/shop/{resource}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || !sessionPattern.MatchString(cookie.Value) {
			http.Error(w, "authentication required", 401)
			return
		}
		actor, err := store.session(r.Context(), cookie.Value, clock())
		p, ok := consoleShopProjections[r.PathValue("resource")]
		if err != nil || !ok || !actor.allows(p.permission) {
			http.Error(w, "permission denied", 403)
			return
		}
		if r.PathValue("resource") == "customers" {
			fields := []string{"c.*"}
			if actor.allows("wallet") {
				fields = append(fields, "coalesce((SELECT balance FROM users WHERE id=c.id),0) balance_mmk")
			}
			if actor.allows("keys") {
				fields = append(fields, `((SELECT count(*) FROM orders WHERE user_id=c.id AND status='completed' AND deleted_at IS NULL)+(SELECT count(*) FROM free_keys WHERE user_id=c.id AND deleted_at IS NULL)) key_count`)
			}
			p.query = "SELECT " + strings.Join(fields, ",") + " FROM (" + p.query + ") c"
		}
		q := r.URL.Query()
		limit, offset := 25, 0
		if q.Has("limit") {
			limit, err = strconv.Atoi(q.Get("limit"))
			if err != nil || limit < 1 || limit > 100 {
				http.Error(w, "invalid pagination", 400)
				return
			}
		}
		if q.Has("offset") {
			offset, err = strconv.Atoi(q.Get("offset"))
			if err != nil || offset < 0 || offset > 1000000 {
				http.Error(w, "invalid pagination", 400)
				return
			}
		}
		search := strings.TrimSpace(q.Get("search"))
		if len(search) > 128 {
			http.Error(w, "invalid search", 400)
			return
		}
		where, args := []string{"1=1"}, []any{}
		if search != "" {
			where = append(where, "instr(lower("+p.search+"),lower(?))>0")
			args = append(args, search)
		}
		if status := q.Get("status"); status != "" {
			if p.status == "" || len(status) > 40 {
				http.Error(w, "invalid status", 400)
				return
			}
			where = append(where, p.status+"=?")
			args = append(args, status)
		}
		if r.PathValue("resource") == "transactions" {
			for _, field := range []string{"from", "to"} {
				if raw := q.Get(field); raw != "" {
					if _, e := time.Parse("2006-01-02", raw); e != nil {
						http.Error(w, "invalid date", 400)
						return
					}
					op := ">="
					if field == "to" {
						op = "<="
					}
					where = append(where, "date(created)"+op+"date(?)")
					args = append(args, raw)
				}
			}
			if kind := q.Get("type"); kind != "" {
				switch kind {
				case "credit":
					where = append(where, "delta_mmk>0")
				case "debit":
					where = append(where, "delta_mmk<0")
				default:
					http.Error(w, "invalid type", 400)
					return
				}
			}
		}
		if raw := q.Get("customer_id"); raw != "" {
			id, e := strconv.ParseInt(raw, 10, 64)
			if e != nil || id < 1 || p.customer == "" {
				http.Error(w, "invalid customer", 400)
				return
			}
			where = append(where, p.customer+"=?")
			args = append(args, id)
		}
		base := " FROM (" + p.query + ") WHERE " + strings.Join(where, " AND ")
		var total int64
		if err := shop.QueryRowContext(r.Context(), "SELECT count(*)"+base, args...).Scan(&total); err != nil {
			http.Error(w, "data unavailable", 503)
			return
		}
		args = append(args, limit, offset)
		rows, err := shop.QueryContext(r.Context(), "SELECT *"+base+" ORDER BY id DESC LIMIT ? OFFSET ?", args...)
		if err != nil {
			http.Error(w, "data unavailable", 503)
			return
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			http.Error(w, "data unavailable", 503)
			return
		}
		items := []map[string]any{}
		for rows.Next() {
			values := make([]any, len(cols))
			ptr := make([]any, len(cols))
			for i := range values {
				ptr[i] = &values[i]
			}
			if rows.Scan(ptr...) != nil {
				http.Error(w, "data unavailable", 503)
				return
			}
			item := map[string]any{}
			for i, k := range cols {
				if n, ok := values[i].(int64); ok && strings.HasSuffix(k, "_mmk") {
					item[k] = strconv.FormatInt(n, 10)
				} else if b, ok := values[i].([]byte); ok {
					item[k] = string(b)
				} else {
					item[k] = values[i]
				}
			}
			items = append(items, item)
		}
		if rows.Err() != nil {
			http.Error(w, "data unavailable", 503)
			return
		}
		response := map[string]any{"items": items, "total": total, "limit": limit, "offset": offset}
		if r.PathValue("resource") == "transactions" {
			var credits, debits int64
			if e := shop.QueryRowContext(r.Context(), "SELECT coalesce(sum(CASE WHEN delta_mmk>0 THEN delta_mmk ELSE 0 END),0),coalesce(sum(CASE WHEN delta_mmk<0 THEN -delta_mmk ELSE 0 END),0)"+base, args[:len(args)-2]...).Scan(&credits, &debits); e != nil {
				http.Error(w, "summary unavailable", 503)
				return
			}
			response["credits_mmk"] = strconv.FormatInt(credits, 10)
			response["debits_mmk"] = strconv.FormatInt(debits, 10)
		}
		customerJSON(w, response)
	})
}

// Only stored Telegram file IDs are resolved. No Telegram URL is sent to browsers.
var proofPathPattern = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

func mountConsoleProof(mux *http.ServeMux, store securityStore, shop *sql.DB, clock func() time.Time, api *telegramAPI) {
	mux.HandleFunc("GET /api/console/topups/{id}/proof", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, e := r.Cookie(sessionCookie)
		if e != nil || !sessionPattern.MatchString(cookie.Value) {
			http.Error(w, "authentication required", 401)
			return
		}
		actor, e := store.session(r.Context(), cookie.Value, clock())
		if e != nil || !actor.allows("payments") {
			http.Error(w, "permission denied", 403)
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var file string
		if e != nil || id < 1 || shop.QueryRowContext(r.Context(), "SELECT proof_file FROM topups WHERE id=?", id).Scan(&file) != nil || file == "" {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(file, miniImagePrefix) {
			data, err := miniImageOpen(store.key, file)
			if err != nil {
				http.Error(w, "proof unavailable", 503)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(data)
			return
		}
		if api == nil || api.token == "" {
			http.Error(w, "proof unavailable", 503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		var result struct {
			FilePath string `json:"file_path"`
		}
		if api.call(ctx, "getFile", map[string]string{"file_id": file}, &result) != nil || !proofPathPattern.MatchString(result.FilePath) || strings.HasPrefix(result.FilePath, "/") || path.Clean(result.FilePath) != result.FilePath || strings.Contains(result.FilePath, "..") {
			http.Error(w, "proof unavailable", 503)
			return
		}
		req, e := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(api.base, "/")+"/file/bot"+api.token+"/"+result.FilePath, nil)
		if e != nil {
			http.Error(w, "proof unavailable", 503)
			return
		}
		resp, e := api.client.Do(req)
		if e != nil {
			http.Error(w, "proof unavailable", 503)
			return
		}
		defer resp.Body.Close()
		raw, e := io.ReadAll(io.LimitReader(resp.Body, 2000001))
		if e != nil || resp.StatusCode != 200 || len(raw) > 2000000 {
			http.Error(w, "proof unavailable", 503)
			return
		}
		cfg, format, e := image.DecodeConfig(bytes.NewReader(raw))
		if e != nil || (format != "png" && format != "jpeg") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
			http.Error(w, "proof unavailable", 503)
			return
		}
		img, _, e := image.Decode(bytes.NewReader(raw))
		var out bytes.Buffer
		if e != nil || png.Encode(&out, img) != nil || out.Len() > 8000000 {
			http.Error(w, "proof unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(out.Bytes())
	})
}
