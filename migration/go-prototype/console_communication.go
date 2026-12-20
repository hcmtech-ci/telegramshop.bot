package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var supportRequestID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type systemActorCheck func(http.ResponseWriter, *http.Request, string, bool, bool) (securityActor, string, bool)

func validConsoleTemplate(key, body string) bool {
	if strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > 4000 || strings.ContainsAny(body, "<>\x00") {
		return false
	}
	allowed := map[string]bool{}
	for _, p := range goTemplateRequired[key] {
		allowed[p] = true
		if !strings.Contains(body, "{"+p+"}") {
			return false
		}
	}
	for _, m := range goTemplatePlaceholder.FindAllStringSubmatch(body, -1) {
		if !allowed[m[1]] {
			return false
		}
	}
	return !strings.ContainsAny(goTemplatePlaceholder.ReplaceAllString(body, ""), "{}")
}

func mountConsoleCommunication(mux *http.ServeMux, shop *sql.DB, sec securityStore, check systemActorCheck, clock func() time.Time, supportAPI *telegramAPI) {
	mux.HandleFunc("GET /api/console/templates", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := check(w, r, "templates", false, false)
		if !ok {
			return
		}
		rows, e := shop.QueryContext(r.Context(), "SELECT template_key,body,revision FROM bot_message_templates ORDER BY template_key")
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var key, body string
			var rev int
			if rows.Scan(&key, &body, &rev) != nil {
				systemFailure(w, 503)
				return
			}
			fields := goTemplateRequired[key]
			if fields == nil {
				fields = []string{}
			}
			out = append(out, map[string]any{"key": key, "body": body, "revision": rev, "fields": fields})
		}
		if rows.Err() != nil {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, out)
	})
	mux.HandleFunc("POST /api/console/templates/preview", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := check(w, r, "templates", true, false)
		if !ok {
			return
		}
		key, body := r.PostForm.Get("key"), r.PostForm.Get("body")
		var exists int
		if shop.QueryRowContext(r.Context(), "SELECT 1 FROM bot_message_templates WHERE template_key=?", key).Scan(&exists) != nil || !validConsoleTemplate(key, body) {
			systemFailure(w, 400)
			return
		}
		values := map[string]string{}
		for _, field := range goTemplateRequired[key] {
			values[field] = "[" + field + "]"
		}
		systemJSON(w, map[string]string{"preview": renderTelegramTemplate(key, body, body, values)})
	})
	mux.HandleFunc("POST /api/console/templates", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := check(w, r, "templates", true, true)
		if !ok {
			return
		}
		key, body := r.PostForm.Get("key"), r.PostForm.Get("body")
		rev, e := strconv.Atoi(r.PostForm.Get("revision"))
		if e != nil || rev < 0 || !validConsoleTemplate(key, body) {
			systemFailure(w, 400)
			return
		}
		var username string
		if sec.db.QueryRowContext(r.Context(), "SELECT username FROM admin_accounts WHERE id=? AND active=1", a.ID).Scan(&username) != nil {
			systemFailure(w, 403)
			return
		}
		e = financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			result, e := c.ExecContext(r.Context(), "UPDATE bot_message_templates SET body=?,revision=revision+1,updated_at=? WHERE template_key=? AND revision=?", body, clock().UTC().Format(time.RFC3339), key, rev)
			if e != nil {
				return e
			}
			n, _ := result.RowsAffected()
			if n != 1 {
				return errConflict
			}
			_, e = c.ExecContext(r.Context(), "INSERT INTO bot_template_audit(template_key,actor_id,actor_username,actor_role,changed_at) VALUES(?,?,?,?,?)", key, a.ID, username, a.Role, clock().UTC().Format(time.RFC3339))
			return e
		})
		if errors.Is(e, errConflict) {
			systemFailure(w, 409)
			return
		}
		if e != nil {
			systemFailure(w, 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/console/support", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := check(w, r, "support", false, false)
		if !ok {
			return
		}
		rows, e := shop.QueryContext(r.Context(), `SELECT c.customer_id,coalesce(u.name,''),c.last_message_id,c.last_incoming_id,c.read_through_id
   FROM support_conversations c LEFT JOIN users u ON u.id=c.customer_id ORDER BY c.last_message_id DESC LIMIT 200`)
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id, last, incoming, read int64
			var name string
			if rows.Scan(&id, &name, &last, &incoming, &read) != nil {
				systemFailure(w, 503)
				return
			}
			out = append(out, map[string]any{"customer_id": id, "name": name, "last_message_id": last, "unread": incoming > read})
		}
		if rows.Err() != nil {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, out)
	})
	mux.HandleFunc("GET /api/console/support/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := check(w, r, "support", false, false)
		if !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id <= 0 {
			systemFailure(w, 400)
			return
		}
		rows, e := shop.QueryContext(r.Context(), "SELECT id,direction,kind,body,created_at,delivery,coalesce(actor_username,''),coalesce(actor_role,''),CASE WHEN telegram_file_id LIKE 'mini-image-v1:%' THEN 1 ELSE 0 END FROM support_messages WHERE customer_id=? ORDER BY id DESC LIMIT 200", id)
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var mid int64
			var attachment bool
			var direction, kind, body, at, delivery, actor, role string
			if rows.Scan(&mid, &direction, &kind, &body, &at, &delivery, &actor, &role, &attachment) != nil {
				systemFailure(w, 503)
				return
			}
			out = append(out, map[string]any{"id": mid, "direction": direction, "kind": kind, "body": body, "at": at, "delivery": delivery, "actor": actor, "role": role, "attachment": attachment})
		}
		if rows.Err() != nil {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, out)
	})
	mux.HandleFunc("GET /api/console/support/{id}/messages/{message}/image", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := check(w, r, "support", false, false)
		if !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		mid, e2 := strconv.ParseInt(r.PathValue("message"), 10, 64)
		var stored string
		if e != nil || e2 != nil || id < 1 || mid < 1 || shop.QueryRowContext(r.Context(), "SELECT telegram_file_id FROM support_messages WHERE customer_id=? AND id=?", id, mid).Scan(&stored) != nil || !strings.HasPrefix(stored, "mini-image-v1:") {
			http.NotFound(w, r)
			return
		}
		data, e := miniImageOpen(sec.key, miniImagePrefix+strings.TrimPrefix(stored, "mini-image-v1:"))
		if e != nil {
			systemFailure(w, 503)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("POST /api/console/support/{id}/reply", func(w http.ResponseWriter, r *http.Request) {
		a, token, ok := check(w, r, "support", true, true)
		if !ok {
			return
		}
		if supportAPI == nil || supportAPI.token == "" {
			systemFailure(w, 503)
			return
		}
		customer, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		body := strings.TrimSpace(r.PostForm.Get("body"))
		requestID := r.PostForm.Get("request_id")
		for key := range r.PostForm {
			if key != "csrf" && key != "body" && key != "request_id" {
				systemFailure(w, 400)
				return
			}
		}
		if err != nil || customer <= 0 || body == "" || len(body) > 4000 || !supportRequestID.MatchString(requestID) {
			systemFailure(w, 400)
			return
		}
		var username string
		if sec.db.QueryRowContext(r.Context(), "SELECT username FROM admin_accounts WHERE id=? AND active=1", a.ID).Scan(&username) != nil {
			systemFailure(w, 403)
			return
		}
		authorize := func() bool {
			current, e := sec.session(r.Context(), token, clock())
			return e == nil && current.ID == a.ID && current.allows("support")
		}
		// Once claimed, a disconnected browser must not cancel settlement.
		sendCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 45*time.Second)
		defer cancel()
		nonce := "web-support:" + strconv.FormatInt(a.ID, 10) + ":" + requestID
		delivery, err := deliverSupportReply(r.Context(), shop, a, username, nonce, customer, "text", body, "", "", 0, authorize, func() error {
			return supportAPI.sendText(sendCtx, customer, body, nil)
		}, clock)
		if err != nil {
			if errors.Is(err, errConflict) {
				systemFailure(w, 409)
			} else {
				systemFailure(w, 503)
			}
			return
		}
		systemJSON(w, map[string]string{"delivery": delivery})
	})
	mux.HandleFunc("POST /api/console/support/{id}/read", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := check(w, r, "support", true, false)
		if !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id <= 0 {
			systemFailure(w, 400)
			return
		}
		e = financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			result, e := c.ExecContext(r.Context(), "UPDATE support_conversations SET read_through_id=max(read_through_id,last_incoming_id) WHERE customer_id=?", id)
			if e != nil {
				return e
			}
			n, _ := result.RowsAffected()
			if n != 1 {
				return errConflict
			}
			return systemAudit(r.Context(), c, a.ID, "support_read", strconv.FormatInt(id, 10), clock())
		})
		if e != nil {
			systemFailure(w, 409)
			return
		}
		w.WriteHeader(204)
	})
}
