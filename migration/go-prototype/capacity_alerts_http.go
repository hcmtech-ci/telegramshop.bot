package main

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"time"
)

func mountCapacityAlertSettings(register func(string, http.HandlerFunc), shop *sql.DB, security securityStore, clock func() time.Time) {
	write := func(w http.ResponseWriter, r *http.Request) {
		panel, e1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
		warning, e2 := strconv.Atoi(r.PostForm.Get("warning_clients"))
		cooldown, e3 := strconv.Atoi(r.PostForm.Get("cooldown_seconds"))
		var inbound int64
		var err error
		if raw := r.PathValue("inbound"); raw != "" {
			inbound, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || inbound < 1 {
				capacityResponse(w, errInvalid)
				return
			}
		}
		if e1 != nil || e2 != nil || e3 != nil || panel < 1 || warning < 1 || cooldown < 60 || cooldown > 86400 {
			capacityResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		if err := writeCapacityAlertSettings(r.Context(), shop, security, cookie.Value, panel, inbound, warning, cooldown, clock()); err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	register("POST /api/panels/{id}/capacity-alert-settings", write)
	register("POST /api/panels/{id}/inbounds/{inbound}/capacity-alert-settings", write)
}

func writeCapacityAlertSettings(ctx context.Context, shop *sql.DB, security securityStore, token string, panel, inbound int64, warning, cooldown int, now time.Time) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return errPanelAuth
		}
		var limit int
		if inbound == 0 {
			err = c.QueryRowContext(ctx, `SELECT coalesce(l.max_clients,d.max_panel_clients) FROM panels p CROSS JOIN capacity_defaults d LEFT JOIN panel_capacity_limits l ON p.id=l.panel_id WHERE p.id=?`, panel).Scan(&limit)
		} else {
			err = c.QueryRowContext(ctx, `SELECT coalesce(l.max_clients,d.max_inbound_clients) FROM panels p CROSS JOIN capacity_defaults d LEFT JOIN inbound_capacity_limits l ON p.id=l.panel_id AND l.inbound_id=? WHERE p.id=?`, inbound, panel).Scan(&limit)
		}
		if err != nil {
			return err
		}
		if warning < 1 || warning > limit || cooldown < 60 || cooldown > 86400 {
			return errInvalid
		}
		var oldWarning, oldCooldown int
		if err := c.QueryRowContext(ctx, `SELECT coalesce((SELECT warning_clients FROM capacity_alert_settings WHERE panel_id=? AND inbound_id=?),?),coalesce((SELECT cooldown_seconds FROM capacity_alert_settings WHERE panel_id=? AND inbound_id=?),900)`, panel, inbound, min(70, limit), panel, inbound).Scan(&oldWarning, &oldCooldown); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO capacity_alert_settings VALUES(?,?,?,?) ON CONFLICT(panel_id,inbound_id) DO UPDATE SET warning_clients=excluded.warning_clients,cooldown_seconds=excluded.cooldown_seconds`, panel, inbound, warning, cooldown); err != nil {
			return err
		}
		for _, change := range []struct {
			key      string
			old, new int
		}{{"capacity_warning_changed", oldWarning, warning}, {"capacity_cooldown_changed", oldCooldown, cooldown}} {
			if _, err := c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,old_limit,new_limit,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, panel, nullablePositive(inbound), actor.ID, username, actor.Role, change.key, change.old, change.new, now.UTC().Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
		return nil
	})
}
