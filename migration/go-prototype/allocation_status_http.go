package main

import (
	"database/sql"
	"net/http"
	"strconv"
)

// Handlers in this file are registered only through mountCapacity's Admin
// session and panels permission guard. They never access client credentials.
func allocationStatusHandler(shop *sql.DB, service *capacityService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			capacityResponse(w, errInvalid)
			return
		}
		ctx := r.Context()
		var enabled bool
		var priority int
		var mode string
		if err := shop.QueryRowContext(ctx, `SELECT enabled,coalesce((SELECT mode FROM panel_allocation_controls WHERE panel_id=p.id),'active'),coalesce((SELECT priority FROM panel_allocation_priorities WHERE panel_id=p.id),1000) FROM panels p WHERE p.id=?`, id).Scan(&enabled, &mode, &priority); err != nil {
			capacityResponse(w, err)
			return
		}
		health, availability := "unknown", "temporarily_unavailable"
		view := service.unavailable(ctx, id)
		if enabled {
			remote, err := service.remote(ctx, id)
			if err == nil {
				health = "reachable"
				if current, err := service.capacityView(ctx, remote, false); err == nil {
					view = current
				}
			}
		}
		rows, err := shop.QueryContext(ctx, "SELECT inbound_id,accept_new FROM inbound_allocation_controls WHERE panel_id=? ORDER BY inbound_id", id)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		overrides := map[int64]bool{}
		for rows.Next() {
			var inbound int64
			var accept bool
			if err := rows.Scan(&inbound, &accept); err != nil {
				rows.Close()
				capacityResponse(w, err)
				return
			}
			overrides[inbound] = accept
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			capacityResponse(w, err)
			return
		}
		type inboundStatus struct {
			ID           int64  `json:"inbound_id"`
			Accept       bool   `json:"accept_new"`
			Eligible     bool   `json:"eligible"`
			Availability string `json:"availability"`
			Priority     int    `json:"priority"`
		}
		priorities := map[int64]int{}
		pr, err := shop.QueryContext(ctx, "SELECT inbound_id,priority FROM inbound_allocation_priorities WHERE panel_id=?", id)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		for pr.Next() {
			var inbound int64
			var priority int
			if err := pr.Scan(&inbound, &priority); err != nil {
				pr.Close()
				capacityResponse(w, err)
				return
			}
			priorities[inbound] = priority
		}
		err = pr.Err()
		pr.Close()
		if err != nil {
			capacityResponse(w, err)
			return
		}
		inbounds := []inboundStatus{}
		for _, in := range view.Inbounds {
			accept, ok := overrides[in.InboundID]
			if !ok {
				accept = true
			}
			state := "temporarily_unavailable"
			if view.Fresh && in.Eligible && accept && mode == "active" && enabled {
				state = "full"
				if availability != "available" {
					availability = "full"
				}
				if !in.Full && !view.Full {
					state = "available"
					availability = "available"
				}
			}
			priority, ok := priorities[in.InboundID]
			if !ok {
				priority = 1000
			}
			inbounds = append(inbounds, inboundStatus{in.InboundID, accept, in.Eligible, state, priority})
		}
		customerJSON(w, map[string]any{"panel_id": id, "enabled": enabled, "mode": mode, "priority": priority, "health": health, "availability": availability, "inbound_default_accept_new": true, "inbound_overrides": overrides, "inbounds": inbounds, "capacity": view})
	}
}

func capacitySettingsHandler(shop *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			capacityResponse(w, errInvalid)
			return
		}
		var panel int64
		if err := shop.QueryRowContext(r.Context(), "SELECT id FROM panels WHERE id=?", id).Scan(&panel); err != nil {
			capacityResponse(w, err)
			return
		}
		rows, err := shop.QueryContext(r.Context(), `WITH scopes AS (
			SELECT 0 AS inbound_id UNION SELECT inbound_id FROM capacity_alert_settings WHERE panel_id=? UNION SELECT inbound_id FROM capacity_alert_state WHERE panel_id=?)
			SELECT scopes.inbound_id,s.warning_clients,coalesce(s.cooldown_seconds,900),coalesce(a.state,'unknown'),coalesce(a.last_observed,'')
			FROM scopes LEFT JOIN capacity_alert_settings s ON s.panel_id=? AND s.inbound_id=scopes.inbound_id
			LEFT JOIN capacity_alert_state a ON a.panel_id=? AND a.inbound_id=scopes.inbound_id ORDER BY scopes.inbound_id`, id, id, id, id)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		defer rows.Close()
		result := []map[string]any{}
		for rows.Next() {
			var inbound, cooldown int64
			var warning sql.NullInt64
			var state, at string
			if err := rows.Scan(&inbound, &warning, &cooldown, &state, &at); err != nil {
				capacityResponse(w, err)
				return
			}
			result = append(result, map[string]any{"inbound_id": inbound, "warning_clients": nullIntValue(warning), "cooldown_seconds": cooldown, "last_state": state, "last_observed": at})
		}
		if err := rows.Err(); err != nil {
			capacityResponse(w, err)
			return
		}
		customerJSON(w, result)
	}
}

func capacityAlertHistoryHandler(shop *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := shop.QueryContext(r.Context(), `SELECT id,kind,created_at,coalesce(delivered_at,''),attempt_count FROM go_notification_outbox
			WHERE id LIKE 'capacity:%' OR id LIKE 'allocation-mode:%' ORDER BY created_at DESC,id DESC LIMIT 100`)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		defer rows.Close()
		result := []map[string]any{}
		for rows.Next() {
			var id, kind, created, processed string
			var attempts int
			if err := rows.Scan(&id, &kind, &created, &processed, &attempts); err != nil {
				capacityResponse(w, err)
				return
			}
			result = append(result, map[string]any{"id": id, "kind": kind, "created_at": created, "processed_at": processed, "failed_attempts": attempts})
		}
		if err := rows.Err(); err != nil {
			capacityResponse(w, err)
			return
		}
		customerJSON(w, result)
	}
}
