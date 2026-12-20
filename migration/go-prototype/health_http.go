package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func queueHealth(ctx context.Context, c *sql.Conn, admin *sql.DB, p healthPolicy, panel int64, event, key string, at int64) error {
	if p.Recipients == "off" || admin == nil {
		return nil
	}
	// Recipient eligibility is checked again when draining the durable queue.
	rows, err := admin.QueryContext(ctx, `SELECT DISTINCT telegram_id FROM admin_accounts a WHERE active=1 AND typeof(telegram_id)='integer' AND telegram_id>0 AND (role='owner' OR (?='panels' AND role='admin' AND NOT EXISTS(SELECT 1 FROM admin_denied_permissions WHERE account_id=a.id AND permission IN ('panels','monitoring'))))`, p.Recipients)
	if err != nil {
		return err
	}
	defer rows.Close()
	template := "health_" + event
	fallback := "ဆာဗာ {panel} အခြေအနေ — {event}"
	if _, err = c.ExecContext(ctx, "INSERT OR IGNORE INTO bot_message_templates(template_key,body) VALUES(?,?)", template, fallback); err != nil {
		return err
	}
	var body string
	if err = c.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key=?", template).Scan(&body); err != nil {
		return err
	}
	if !strings.Contains(body, "{panel}") || !strings.Contains(body, "{event}") || len(body) > 3000 {
		body = fallback
	}
	label := fmt.Sprint(panel)
	if panel == 0 {
		label = "Global"
	}
	body = renderTelegramTemplate(template, body, fallback, map[string]string{"panel": label, "event": event})
	kind := "health_panels"
	if p.Recipients == "owner" {
		kind = "health_owner"
	}
	for rows.Next() {
		var recipient int64
		if err = rows.Scan(&recipient); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, "INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES(?,?,?,?,?)", fmt.Sprintf("health:%s:%d", key, recipient), recipient, kind, body, time.Unix(at, 0).UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return rows.Err()
}

type healthReport struct {
	Panel                                                  int64
	Mode                                                   string
	GlobalStop, PanelStop                                  bool
	StopRevision                                           int64
	Policy                                                 healthPolicy
	Monitoring, Fresh                                      bool
	Latest                                                 healthSample
	PendingOrders, PendingFree, PendingRenewals, Conflicts int
}

func stopState(ctx context.Context, d schemaReader, id int64) (bool, int64, error) {
	var active bool
	var rev int64
	err := d.QueryRowContext(ctx, "SELECT active,id FROM emergency_events WHERE scope=? ORDER BY id DESC LIMIT 1", id).Scan(&active, &rev)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return active, rev, err
}
func reportHealth(ctx context.Context, d schemaReader, id int64, now time.Time) (healthReport, error) {
	r := healthReport{Panel: id, Mode: "global"}
	var err error
	g, err := healthSettings(ctx, d, 0)
	if err != nil {
		return r, err
	}
	r.Policy, err = healthSettings(ctx, d, id)
	if err != nil {
		return r, err
	}
	r.GlobalStop, r.StopRevision, err = stopState(ctx, d, 0)
	if err != nil {
		return r, err
	}
	r.Monitoring = g.Enabled && r.Policy.Enabled
	if id > 0 {
		r.PanelStop, r.StopRevision, err = stopState(ctx, d, id)
		if err != nil {
			return r, err
		}
		err = d.QueryRowContext(ctx, `SELECT CASE WHEN p.enabled=1 THEN coalesce(a.mode,'active') ELSE 'disabled' END FROM panels p LEFT JOIN panel_allocation_controls a ON a.panel_id=p.id WHERE p.id=?`, id).Scan(&r.Mode)
		if err != nil {
			return r, err
		}
		if r.Mode == "disabled" {
			r.Monitoring = false
		}
		r.Latest, r.Fresh, err = latestHealth(ctx, d, id)
		if err != nil {
			return r, err
		}
		r.Fresh = r.Fresh && r.Monitoring && r.Latest.At <= now.Unix() && now.Unix()-r.Latest.At <= int64(2*r.Policy.Interval)
		if !r.Fresh {
			r.Latest.State = "stale"
			if r.Latest.At == 0 {
				r.Latest.State = "unknown"
			}
		}
	}
	err = d.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM go_provisioning_operations WHERE (?1=0 OR panel_id=?1) AND state IN ('reserved','working','unknown')),
 (SELECT count(*) FROM go_free_key_operations WHERE (?1=0 OR panel_id=?1) AND state IN ('reserved','working','unknown')),
 (SELECT count(*) FROM key_renewals WHERE (?1=0 OR panel_id=?1) AND status IN ('pending','reserved','recovery')),
 (SELECT count(*) FROM go_sync_conflicts WHERE (?1=0 OR panel_id=?1) AND state!='resolved')`, id).Scan(&r.PendingOrders, &r.PendingFree, &r.PendingRenewals, &r.Conflicts)
	return r, err
}
func healthChange(ctx context.Context, db *sql.DB, security securityStore, token string, id int64, action, reason string, rev int64, p healthPolicy, now time.Time) error {
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		actor, name, err := mutationActor(ctx, security, token, now)
		if err != nil || !actor.allows("monitoring") || id == 0 && actor.Role != "owner" {
			return errPanelAuth
		}
		if ok, e := security.recentVerification(ctx, token, now); e != nil || !ok {
			return errPanelAuth
		}
		r, err := reportHealth(ctx, c, id, now)
		if err != nil {
			return err
		}
		if action == "settings" {
			if !p.valid() {
				return errInvalid
			}
			if rev != r.Policy.Revision {
				return errConflict
			}
			p.Revision = rev + 1
			p.GlobalRevision = 0
			encoded, _ := json.Marshal(p)
			var count int
			if err = c.QueryRowContext(ctx, "SELECT count(*) FROM health_audit WHERE actor=? AND at>?", actor.ID, now.Unix()-60).Scan(&count); err != nil {
				return err
			}
			if count >= 20 {
				return errThrottled
			}
			if _, err = c.ExecContext(ctx, "INSERT OR REPLACE INTO health_policy VALUES(?,?,?)", id, p.Revision, string(encoded)); err != nil {
				return err
			}
			if _, err = c.ExecContext(ctx, "UPDATE health_latest SET valid=0 WHERE ?=0 OR panel=?", id, id); err != nil {
				return err
			}
			_, err = c.ExecContext(ctx, "INSERT INTO health_audit(scope,actor,at,settings) VALUES(?,?,?,?)", id, actor.ID, now.Unix(), string(encoded))
			return err
		}
		if action != "stop" && action != "release" || strings.TrimSpace(reason) == "" || len(reason) > 500 || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
			return errInvalid
		}
		active := action == "stop"
		if (id == 0 && r.GlobalStop == active) || (id > 0 && r.PanelStop == active) {
			return nil
		}
		if rev != r.StopRevision {
			return errConflict
		}
		result, err := c.ExecContext(ctx, "INSERT INTO emergency_events(scope,active,actor,username,reason,at) VALUES(?,?,?,?,?,?)", id, active, actor.ID, name, reason, now.Unix())
		if err != nil {
			return err
		}
		seq, _ := result.LastInsertId()
		return queueHealth(ctx, c, security.db, r.Policy, id, "emergency_"+action, fmt.Sprintf("stop-%d", seq), now.Unix())
	})
}
func mountHealth(register func(string, http.HandlerFunc), db *sql.DB, security securityStore, clock func() time.Time) {
	register("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		after, err := optionalPositiveQuery(r, "after")
		if err != nil {
			http.Error(w, "invalid cursor", 400)
			return
		}
		rows, err := db.QueryContext(ctx, "SELECT id FROM panels WHERE id>? ORDER BY id LIMIT 50", after)
		if err != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				break
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err != nil || rows.Err() != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		list := []healthReport{}
		for _, id := range ids {
			v, e := reportHealth(ctx, db, id, clock())
			if e != nil {
				http.Error(w, "unavailable", 503)
				return
			}
			list = append(list, v)
		}
		customerJSON(w, list)
	})
	register("GET /api/health/{scope}", func(w http.ResponseWriter, r *http.Request) {
		id, e := healthScope(r)
		if e != nil {
			http.Error(w, "invalid scope", 400)
			return
		}
		result, e := reportHealth(r.Context(), db, id, clock())
		if e != nil {
			transferAPIError(w, transferHTTPStatus(e), transferErrorCode(e))
			return
		}
		customerJSON(w, result)
	})
	register("GET /api/health/{scope}/{series}", func(w http.ResponseWriter, r *http.Request) {
		id, e := healthScope(r)
		if e != nil {
			http.Error(w, "invalid scope", 400)
			return
		}
		q := map[string]string{
			"samples": "SELECT sampled,data FROM health_samples WHERE panel=? AND sampled<? ORDER BY sampled DESC LIMIT 240",
			"hours":   "SELECT hour*3600,data FROM health_hours WHERE panel=? AND hour<=(?-1)/3600 ORDER BY hour DESC LIMIT 240",
			"alerts":  "SELECT id,json_object('at',at,'event',event,'queued',notified) FROM health_events WHERE panel=? AND id<? ORDER BY id DESC LIMIT 100",
			"audit":   "SELECT id,json_object('at',at,'active',active,'actor',actor,'username',username,'reason',reason) FROM emergency_events WHERE scope=? AND id<? ORDER BY id DESC LIMIT 100",
		}[r.PathValue("series")]
		before, e := optionalPositiveQuery(r, "before")
		if q == "" || e != nil {
			http.Error(w, "invalid series", 400)
			return
		}
		if before == 0 {
			before = 1 << 62
		}
		rows, e := db.QueryContext(r.Context(), q, id, before)
		if e != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		defer rows.Close()
		result := []map[string]any{}
		for rows.Next() {
			var cursor int64
			var data string
			if rows.Scan(&cursor, &data) != nil || !json.Valid([]byte(data)) {
				http.Error(w, "unavailable", 503)
				return
			}
			result = append(result, map[string]any{"cursor": cursor, "data": json.RawMessage(data)})
		}
		if rows.Err() != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		customerJSON(w, result)
	})
	register("POST /api/health/{scope}/{action}", func(w http.ResponseWriter, r *http.Request) {
		id, e := healthScope(r)
		action := r.PathValue("action")
		rev, err := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		if e != nil || err != nil || rev < 0 || r.PostForm.Get("confirm") != strings.ToUpper(action)+" "+r.PathValue("scope") {
			http.Error(w, "invalid confirmation", 400)
			return
		}
		var p healthPolicy
		if action == "settings" {
			raw := r.PostForm.Get("settings")
			dec := json.NewDecoder(strings.NewReader(raw))
			dec.DisallowUnknownFields()
			if !json.Valid([]byte(raw)) || dec.Decode(&p) != nil || !p.valid() {
				http.Error(w, "invalid settings", 400)
				return
			}
		}
		cookie, _ := r.Cookie(sessionCookie)
		err = healthChange(r.Context(), db, security, cookie.Value, id, action, r.PostForm.Get("reason"), rev, p, clock())
		if err == errThrottled {
			http.Error(w, "slow down", 429)
			return
		}
		if err != nil {
			transferAPIError(w, transferHTTPStatus(err), transferErrorCode(err))
			return
		}
		w.WriteHeader(204)
	})
}
func healthScope(r *http.Request) (int64, error) {
	if r.PathValue("scope") == "global" {
		return 0, nil
	}
	return syncPanelID(r.PathValue("scope"))
}
