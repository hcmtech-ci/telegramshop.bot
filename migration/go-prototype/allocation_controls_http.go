package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

func mountAllocationControls(register func(string, http.HandlerFunc), shop *sql.DB, security securityStore, clock func() time.Time) {
	write := func(w http.ResponseWriter, r *http.Request) {
		panel, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || panel < 1 {
			capacityResponse(w, errInvalid)
			return
		}
		var inbound int64
		value := r.PostForm.Get("mode")
		if raw := r.PathValue("inbound"); raw != "" {
			inbound, err = strconv.ParseInt(raw, 10, 64)
			value = r.PostForm.Get("accept_new")
			if err != nil || inbound < 1 || (value != "0" && value != "1") {
				capacityResponse(w, errInvalid)
				return
			}
		} else if value != "active" && value != "draining" && value != "maintenance" {
			capacityResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		if err := writeAllocationControl(r.Context(), shop, security, cookie.Value, panel, inbound, value, clock()); err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	register("POST /api/panels/{id}/allocation-mode", write)
	register("POST /api/panels/{id}/inbounds/{inbound}/allocation-control", write)
}

func writeAllocationControl(ctx context.Context, shop *sql.DB, security securityStore, token string, panel, inbound int64, value string, now time.Time) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return errPanelAuth
		}
		var id int64
		if err := c.QueryRowContext(ctx, "SELECT id FROM panels WHERE id=?", panel).Scan(&id); err != nil {
			return err
		}
		var old string
		if inbound == 0 {
			err = c.QueryRowContext(ctx, "SELECT coalesce((SELECT mode FROM panel_allocation_controls WHERE panel_id=?),'active')", panel).Scan(&old)
			if err == nil {
				if old == value {
					return nil
				}
				_, err = c.ExecContext(ctx, "INSERT INTO panel_allocation_controls VALUES(?,?) ON CONFLICT(panel_id) DO UPDATE SET mode=excluded.mode", panel, value)
			}
		} else {
			err = c.QueryRowContext(ctx, "SELECT coalesce((SELECT accept_new FROM inbound_allocation_controls WHERE panel_id=? AND inbound_id=?),1)", panel, inbound).Scan(&old)
			if err == nil {
				_, err = c.ExecContext(ctx, "INSERT INTO inbound_allocation_controls VALUES(?,?,?) ON CONFLICT(panel_id,inbound_id) DO UPDATE SET accept_new=excluded.accept_new", panel, inbound, value)
			}
		}
		if err != nil {
			return err
		}
		audit, err := c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,created_at)
		 VALUES(?,?,?,?,?,?,?)`, panel, nullablePositive(inbound), actor.ID, username, actor.Role, "allocation_control:"+old+"->"+value, now.UTC().Format(time.RFC3339Nano))
		if err == nil && inbound == 0 {
			id, err := audit.LastInsertId()
			if err != nil {
				return err
			}
			return queueAllocationModeNotices(ctx, c, security, panel, id, old, value, now)
		}
		return err
	})
}

var allocationModeTemplates = map[string]string{
	"allocation_drain_entered":       "Panel #{panel} တွင် Drain Mode ဖွင့်ထားပါပြီ။",
	"allocation_drain_left":          "Panel #{panel} တွင် Drain Mode ပိတ်ထားပါပြီ။",
	"allocation_maintenance_entered": "Panel #{panel} တွင် Maintenance Mode ဖွင့်ထားပါပြီ။",
	"allocation_maintenance_left":    "Panel #{panel} တွင် Maintenance Mode ပိတ်ထားပါပြီ။",
}

func queueAllocationModeNotices(ctx context.Context, c *sql.Conn, security securityStore, panel, audit int64, old, next string, now time.Time) error {
	var owner int64
	err := security.db.QueryRowContext(ctx, "SELECT telegram_id FROM admin_accounts WHERE role='owner' AND active=1 AND telegram_id>0").Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var events []string
	switch old {
	case "draining":
		events = append(events, "allocation_drain_left")
	case "maintenance":
		events = append(events, "allocation_maintenance_left")
	}
	switch next {
	case "draining":
		events = append(events, "allocation_drain_entered")
	case "maintenance":
		events = append(events, "allocation_maintenance_entered")
	}
	for sequence, event := range events {
		var body string
		if err := c.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key=?", event).Scan(&body); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		body = renderTelegramTemplate(event, body, allocationModeTemplates[event], map[string]string{"panel": strconv.FormatInt(panel, 10)})
		id := fmt.Sprintf("allocation-mode:%d:%d", audit, sequence)
		if _, err := c.ExecContext(ctx, "INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES(?,?,?,?,?)", id, owner, event, body, now.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return nil
}
