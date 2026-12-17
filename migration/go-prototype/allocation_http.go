package main

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"time"
)

func mountAllocationManagement(register func(string, http.HandlerFunc), shop *sql.DB, security securityStore, capacity *capacityService, clock func() time.Time) {
	mountCapacityAlertSettings(register, shop, security, clock)
	mountAllocationControls(register, shop, security, clock)
	groupView := func(w http.ResponseWriter, r *http.Request) {
		group, err := strconv.ParseInt(r.PathValue("group"), 10, 64)
		if err != nil || group < 1 {
			capacityResponse(w, errInvalid)
			return
		}
		view, err := capacity.groupCapacity(r.Context(), group)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		if r.PathValue("view") == "preview" {
			customerJSON(w, map[string]any{"group_id": group, "state": view.State, "fresh": view.Fresh, "advisory": true, "candidate": view.Candidate})
			return
		}
		view.Candidate = nil
		customerJSON(w, view)
	}
	register("GET /api/server-groups/{group}/allocation-capacity", groupView)
	register("GET /api/server-groups/{group}/allocation/{view}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("view") != "preview" {
			http.NotFound(w, r)
			return
		}
		groupView(w, r)
	})
	setPriority := func(w http.ResponseWriter, r *http.Request) {
		panel, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		priority, pErr := strconv.Atoi(r.PostForm.Get("priority"))
		if err != nil || pErr != nil || panel < 1 || !validCapacityLimit(priority) {
			capacityResponse(w, errInvalid)
			return
		}
		var inbound int64
		if raw := r.PathValue("inbound"); raw != "" {
			inbound, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || inbound < 1 {
				capacityResponse(w, errInvalid)
				return
			}
		}
		cookie, _ := r.Cookie(sessionCookie)
		if err := writeAllocationPriority(r.Context(), shop, security, cookie.Value, panel, inbound, priority, clock()); err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	register("POST /api/panels/{id}/allocation-priority", setPriority)
	register("POST /api/panels/{id}/inbounds/{inbound}/allocation-priority", setPriority)
	register("GET /api/allocation/decisions", func(w http.ResponseWriter, r *http.Request) {
		rows, err := shop.QueryContext(r.Context(), `SELECT group_id,panel_id,inbound_id,created_at
			FROM allocation_decisions ORDER BY rowid DESC LIMIT 100`)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		defer rows.Close()
		type decision struct {
			Group   int64  `json:"group_id"`
			Panel   int64  `json:"panel_id"`
			Inbound int64  `json:"inbound_id"`
			At      string `json:"created_at"`
		}
		results := []decision{}
		for rows.Next() {
			var row decision
			if err := rows.Scan(&row.Group, &row.Panel, &row.Inbound, &row.At); err != nil {
				capacityResponse(w, err)
				return
			}
			results = append(results, row)
		}
		if err := rows.Err(); err != nil {
			capacityResponse(w, err)
			return
		}
		customerJSON(w, results)
	})
}

func writeAllocationPriority(ctx context.Context, shop *sql.DB, security securityStore, token string, panel, inbound int64, priority int, now time.Time) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return errPanelAuth
		}
		var found int64
		if err := c.QueryRowContext(ctx, "SELECT id FROM panels WHERE id=?", panel).Scan(&found); err != nil {
			return err
		}
		var old int
		if inbound == 0 {
			err = c.QueryRowContext(ctx, "SELECT coalesce((SELECT priority FROM panel_allocation_priorities WHERE panel_id=?),1000)", panel).Scan(&old)
			if err == nil {
				_, err = c.ExecContext(ctx, "INSERT INTO panel_allocation_priorities VALUES(?,?) ON CONFLICT(panel_id) DO UPDATE SET priority=excluded.priority", panel, priority)
			}
		} else {
			err = c.QueryRowContext(ctx, "SELECT coalesce((SELECT priority FROM inbound_allocation_priorities WHERE panel_id=? AND inbound_id=?),1000)", panel, inbound).Scan(&old)
			if err == nil {
				_, err = c.ExecContext(ctx, "INSERT INTO inbound_allocation_priorities VALUES(?,?,?) ON CONFLICT(panel_id,inbound_id) DO UPDATE SET priority=excluded.priority", panel, inbound, priority)
			}
		}
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,old_limit,new_limit,created_at)
			VALUES(?,?,?,?,?,'allocation_priority_changed',?,?,?)`, panel, nullablePositive(inbound), actor.ID, username, actor.Role, old, priority, now.UTC().Format(time.RFC3339Nano))
		return err
	})
}
