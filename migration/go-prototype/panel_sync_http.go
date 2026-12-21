package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

func mountPanelSync(register func(string, http.HandlerFunc), shop *sql.DB, security securityStore, syncer *panelSyncService, clock func() time.Time) {
	register("GET /api/sync/settings", func(w http.ResponseWriter, r *http.Request) {
		settings, err := readGlobalSyncSettings(r.Context(), shop)
		if err != nil {
			syncError(w, err)
			return
		}
		customerJSON(w, settings)
	})
	register("POST /api/sync/settings", func(w http.ResponseWriter, r *http.Request) {
		enabled, ok := parseSyncBool(r.PostForm.Get("automatic_enabled"))
		if !ok {
			syncError(w, errInvalid)
			return
		}
		settings := globalSyncSettings{AutomaticEnabled: enabled, IntervalSeconds: formInt(r.PostForm.Get("interval_seconds")), TimeoutSeconds: formInt(r.PostForm.Get("timeout_seconds")), RetryLimit: formInt(r.PostForm.Get("retry_limit")), RetryCooldownSeconds: formInt(r.PostForm.Get("retry_cooldown_seconds")), MaxConcurrency: formInt(r.PostForm.Get("max_concurrency"))}
		cookie, _ := r.Cookie(sessionCookie)
		if err := syncer.updateSettings(r.Context(), security, cookie.Value, 0, &settings, nil, clock()); err != nil {
			syncError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("GET /api/panels/{id}/sync-settings", func(w http.ResponseWriter, r *http.Request) {
		id, err := syncPanelID(r.PathValue("id"))
		if err != nil {
			syncError(w, err)
			return
		}
		settings, err := syncer.config(r.Context(), id)
		if err != nil {
			syncError(w, err)
			return
		}
		customerJSON(w, settings)
	})
	register("POST /api/panels/{id}/sync-settings", func(w http.ResponseWriter, r *http.Request) {
		id, err := syncPanelID(r.PathValue("id"))
		if err != nil {
			syncError(w, err)
			return
		}
		enabled, ok := parseSyncBool(r.PostForm.Get("automatic_enabled"))
		if !ok {
			syncError(w, errInvalid)
			return
		}
		settings := panelSyncConfig{PanelID: id, AutomaticEnabled: enabled, IntervalSeconds: formInt(r.PostForm.Get("interval_seconds")), TimeoutSeconds: formInt(r.PostForm.Get("timeout_seconds")), RetryLimit: formInt(r.PostForm.Get("retry_limit")), RetryCooldownSeconds: formInt(r.PostForm.Get("retry_cooldown_seconds"))}
		cookie, _ := r.Cookie(sessionCookie)
		if err := syncer.updateSettings(r.Context(), security, cookie.Value, id, nil, &settings, clock()); err != nil {
			syncError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/panels/{id}/sync", func(w http.ResponseWriter, r *http.Request) {
		id, err := syncPanelID(r.PathValue("id"))
		if err != nil {
			syncError(w, err)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		now := clock()
		if err := syncer.manualRateLimit(r.Context(), id, security, cookie.Value, now); err != nil {
			syncError(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
		defer cancel()
		result, err := syncer.syncPanel(ctx, id, "manual")
		if err != nil {
			syncError(w, err)
			return
		}
		customerJSON(w, result)
	})
	register("GET /api/panels/{id}/sync-status", func(w http.ResponseWriter, r *http.Request) {
		id, err := syncPanelID(r.PathValue("id"))
		if err != nil {
			syncError(w, err)
			return
		}
		settings, err := syncer.config(r.Context(), id)
		if err != nil {
			syncError(w, err)
			return
		}
		var observed sql.NullString
		var complete, clients, managed int
		var caps, inbounds string
		err = shop.QueryRowContext(r.Context(), `SELECT observed_at,complete,client_count,managed_client_count,capabilities_json,inbounds_json FROM go_panel_sync_observations WHERE panel_id=?`, id).Scan(&observed, &complete, &clients, &managed, &caps, &inbounds)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			syncError(w, err)
			return
		}
		fresh := false
		age := int64(0)
		var inboundData any = []any{}
		var capabilityData any = map[string]any{"api_version": "unavailable"}
		if observed.Valid {
			at, e := time.Parse(time.RFC3339Nano, observed.String)
			if e == nil {
				age = int64(clock().Sub(at).Seconds())
				until, validUntil := time.Parse(time.RFC3339Nano, settings.EvidenceFreshUntil)
				fresh = complete == 1 && validUntil == nil && clock().Before(until) && age >= 0 && age <= int64(capacityFreshness.Seconds())
			}
			_ = json.Unmarshal([]byte(inbounds), &inboundData)
			_ = json.Unmarshal([]byte(caps), &capabilityData)
		}
		var open int
		if err := shop.QueryRowContext(r.Context(), "SELECT count(*) FROM go_sync_conflicts WHERE panel_id=? AND state='open'", id).Scan(&open); err != nil {
			syncError(w, err)
			return
		}
		capacityData := map[string]any{"availability": "temporarily_unavailable", "fresh": false}
		if syncer != nil {
			if view, e := syncer.storedCapacityView(r.Context(), id, clock()); e == nil {
				availability := "available"
				if view.OverCapacity {
					availability = "over_capacity"
				} else if view.Full {
					availability = "full"
				}
				capacityData = map[string]any{"availability": availability, "fresh": true, "summary": view}
			}
		}
		customerJSON(w, map[string]any{"settings": settings, "evidence": map[string]any{"observed_at": nullableString(observed), "fresh": fresh, "age_seconds": age, "complete": complete == 1, "client_count": clients, "managed_client_count": managed, "inbounds": inboundData, "capabilities": capabilityData}, "capacity": capacityData, "open_conflict_count": open})
	})
	register("GET /api/panels/{id}/sync-history", func(w http.ResponseWriter, r *http.Request) {
		id, err := syncPanelID(r.PathValue("id"))
		if err != nil {
			syncError(w, err)
			return
		}
		rows, err := shop.QueryContext(r.Context(), `SELECT id,trigger,status,started_at,completed_at,inbound_count,client_count,conflict_count,error_code FROM go_sync_history WHERE panel_id=? ORDER BY id DESC LIMIT 100`, id)
		if err != nil {
			syncError(w, err)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id int64
			var trigger, status, started, code string
			var completed sql.NullString
			var inbounds, clients, conflicts int
			if err := rows.Scan(&id, &trigger, &status, &started, &completed, &inbounds, &clients, &conflicts, &code); err != nil {
				syncError(w, err)
				return
			}
			out = append(out, map[string]any{"id": id, "trigger": trigger, "status": status, "started_at": started, "completed_at": nullableString(completed), "inbound_count": inbounds, "client_count": clients, "conflict_count": conflicts, "error_code": code})
		}
		if err := rows.Err(); err != nil {
			syncError(w, err)
			return
		}
		customerJSON(w, map[string]any{"history": out})
	})
	register("GET /api/sync/conflicts", func(w http.ResponseWriter, r *http.Request) {
		panel := int64(0)
		if raw := r.URL.Query().Get("panel_id"); raw != "" {
			id, err := syncPanelID(raw)
			if err != nil {
				syncError(w, err)
				return
			}
			panel = id
		}
		query := `SELECT id,panel_id,inbound_id,kind,severity,state,details_json,first_seen,last_seen,occurrences FROM go_sync_conflicts`
		args := []any{}
		if panel > 0 {
			query += " WHERE panel_id=?"
			args = append(args, panel)
		}
		query += " ORDER BY CASE severity WHEN 'critical' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END,last_seen DESC LIMIT 500"
		rows, err := shop.QueryContext(r.Context(), query, args...)
		if err != nil {
			syncError(w, err)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id, panelID, inbound int64
			var kind, severity, state, details, first, last string
			var occurrences int
			if err := rows.Scan(&id, &panelID, &inbound, &kind, &severity, &state, &details, &first, &last, &occurrences); err != nil {
				syncError(w, err)
				return
			}
			var safeDetails any = map[string]any{}
			_ = json.Unmarshal([]byte(details), &safeDetails)
			out = append(out, map[string]any{"id": id, "panel_id": panelID, "inbound_id": inbound, "kind": kind, "severity": severity, "state": state, "details": safeDetails, "first_seen": first, "last_seen": last, "occurrences": occurrences})
		}
		if err := rows.Err(); err != nil {
			syncError(w, err)
			return
		}
		customerJSON(w, map[string]any{"conflicts": out})
	})
	register("POST /api/sync/conflicts/{id}/acknowledge", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			syncError(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		now := clock()
		err = financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			actor, username, e := mutationActor(r.Context(), security, cookie.Value, now)
			if e != nil {
				return errPanelAuth
			}
			var panel int64
			if e = c.QueryRowContext(r.Context(), "SELECT panel_id FROM go_sync_conflicts WHERE id=? AND state='open'", id).Scan(&panel); e != nil {
				return e
			}
			if _, e = c.ExecContext(r.Context(), "UPDATE go_sync_conflicts SET state='acknowledged' WHERE id=? AND state='open'", id); e != nil {
				return e
			}
			_, e = c.ExecContext(r.Context(), `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,created_at) VALUES(?,NULL,?,?,?,'panel_sync:conflict_acknowledged',?)`, panel, actor.ID, username, actor.Role, now.UTC().Format(time.RFC3339Nano))
			return e
		})
		if err != nil {
			syncError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func nullableString(v sql.NullString) any {
	if !v.Valid {
		return nil
	}
	return v.String
}
