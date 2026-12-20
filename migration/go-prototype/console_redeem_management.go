package main

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Codes are sent in the request body so credentials do not enter URL logs.
func mountConsoleRedeemManagement(mux *http.ServeMux, store financeStore, clock func() time.Time, origin string) {
	mux.HandleFunc("POST /api/console/redeem-codes/manage", func(w http.ResponseWriter, r *http.Request) {
		actor, token, ok := consoleF05Actor(w, r, store.security, clock, origin, "keys", true)
		if !ok {
			return
		}
		code := strings.ToUpper(strings.TrimSpace(r.PostForm.Get("code")))
		action := r.PostForm.Get("action")
		if len(code) < 6 || len(code) > 64 || !strings.HasPrefix(code, "FREE-") {
			http.Error(w, "invalid code", 400)
			return
		}
		for _, ch := range code[5:] {
			if !(ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
				http.Error(w, "invalid code", 400)
				return
			}
		}
		switch action {
		case "history", "edit", "enable", "disable", "delete":
		default:
			http.Error(w, "invalid action", 400)
			return
		}
		var expiry any
		if action == "edit" && r.PostForm.Get("expires_at") != "" {
			t, err := time.Parse(time.RFC3339, r.PostForm.Get("expires_at"))
			if err != nil || !t.After(clock()) {
				http.Error(w, "invalid expiry", 400)
				return
			}
			expiry = t.UTC().Format(time.RFC3339Nano)
		}
		if action == "delete" && r.PostForm.Get("confirm") != "DELETE" {
			http.Error(w, "confirmation required", 400)
			return
		}
		events := []map[string]any{}
		var next int64
		var before int64
		if raw := r.PostForm.Get("before"); raw != "" {
			var err error
			before, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || before < 1 {
				http.Error(w, "invalid cursor", 400)
				return
			}
		}
		err := financeTransaction(r.Context(), store.shop, func(c *sql.Conn) error {
			current, err := store.security.session(r.Context(), token, clock())
			if err != nil || current.ID != actor.ID || !current.allows("keys") {
				return errInvalid
			}
			var keyID, used, limit, active int64
			var usedBy sql.NullInt64
			var usedAt, oldExpiry sql.NullString
			err = c.QueryRowContext(r.Context(), `SELECT free_key_id,coalesce(use_count,0),usage_limit,is_active,used_by,used_at,expires_at FROM redeem_codes WHERE code=?`, code).Scan(&keyID, &used, &limit, &active, &usedBy, &usedAt, &oldExpiry)
			if err != nil {
				if err == sql.ErrNoRows {
					return errConflict
				}
				return err
			}
			if action == "history" {
				rows, err := c.QueryContext(r.Context(), "SELECT id,action,created_at FROM go_redeem_events WHERE code=? AND (?=0 OR id<?) ORDER BY id DESC LIMIT 101", code, before, before)
				if err != nil {
					return err
				}
				defer rows.Close()
				for rows.Next() {
					var id int64
					var a, at string
					if err := rows.Scan(&id, &a, &at); err != nil {
						return err
					}
					if len(events) == 100 {
						break
					}
					events = append(events, map[string]any{"action": a, "created_at": at})
					next = id
				}
				if len(events) < 100 {
					next = 0
				}
				return rows.Err()
			}
			var operations, claims, shared, assigned int
			if err = c.QueryRowContext(r.Context(), "SELECT count(*) FROM go_free_key_operations WHERE code=? OR free_key_id=?", code, keyID).Scan(&operations); err != nil {
				return err
			}
			if err = c.QueryRowContext(r.Context(), "SELECT count(*) FROM go_redeem_events WHERE code=? AND action IN ('claimed','completed','reconciled')", code).Scan(&claims); err != nil {
				return err
			}
			if err = c.QueryRowContext(r.Context(), "SELECT count(*) FROM redeem_codes WHERE free_key_id=? AND code<>?", keyID, code).Scan(&shared); err != nil {
				return err
			}
			if err = c.QueryRowContext(r.Context(), "SELECT count(*) FROM free_keys WHERE id=? AND (coalesce(user_id,0)<>0 OR panel_id IS NOT NULL OR inbound_id IS NOT NULL OR coalesce(client_info,'')<>'')", keyID).Scan(&assigned); err != nil {
				return err
			}
			unused := used == 0 && !usedBy.Valid && !usedAt.Valid && operations == 0 && claims == 0 && shared == 0 && assigned == 0
			switch action {
			case "delete":
				if !unused {
					return errConflict
				}
				var batch string
				if err = c.QueryRowContext(r.Context(), "SELECT coalesce(batch_id,'') FROM redeem_codes WHERE code=?", code).Scan(&batch); err != nil {
					return err
				}
				if batch != "" {
					if err = systemAudit(r.Context(), c, actor.ID, "redeem_batch_deleted", hashText(batch), clock()); err != nil {
						return err
					}
				}
				_, err = c.ExecContext(r.Context(), "DELETE FROM redeem_codes WHERE code=?", code)
			case "edit":
				if !unused {
					return errConflict
				}
				_, err = c.ExecContext(r.Context(), "UPDATE redeem_codes SET expires_at=? WHERE code=?", expiry, code)
			case "enable":
				if !unused || used >= limit {
					return errConflict
				}
				if oldExpiry.Valid && oldExpiry.String != "" {
					t, e := time.Parse(time.RFC3339, oldExpiry.String)
					if e != nil || !t.After(clock()) {
						return errConflict
					}
				}
				_, err = c.ExecContext(r.Context(), "UPDATE redeem_codes SET is_active=1 WHERE code=?", code)
			case "disable":
				_, err = c.ExecContext(r.Context(), "UPDATE redeem_codes SET is_active=0 WHERE code=?", code)
			}
			if err != nil {
				return err
			}
			// Keep the template and all redemption evidence. Store only a hash of
			// the credential in the durable admin audit.
			if action != "delete" {
				event := map[string]string{"edit": "configured", "enable": "activated", "disable": "deactivated"}[action]
				if _, err = c.ExecContext(r.Context(), "INSERT INTO go_redeem_events(code,free_key_id,customer_id,action,created_at,detail) VALUES(?,?,0,?,?,?)", code, keyID, event, clock().UTC().Format(time.RFC3339Nano), "console admin="+strconv.FormatInt(actor.ID, 10)); err != nil {
					return err
				}
			}
			return systemAudit(r.Context(), c, actor.ID, "redeem_"+action, hashText(code), clock())
		})
		if err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, map[string]any{"ok": true, "events": events, "next": next})
	})
}
