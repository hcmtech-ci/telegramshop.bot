package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"
)

func mountCapacity(mux *http.ServeMux, security securityStore, shop *sql.DB, capacity *capacityService, clock func() time.Time, origin string, syncers ...*panelSyncService) {
	register := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			cookie, err := r.Cookie(sessionCookie)
			if err != nil || !sessionPattern.MatchString(cookie.Value) {
				http.Error(w, "authentication required", http.StatusUnauthorized)
				return
			}
			actor, err := security.session(r.Context(), cookie.Value, clock())
			if err != nil || !actor.allows("panels") {
				http.Error(w, "permission denied", http.StatusForbidden)
				return
			}
			if r.Method != http.MethodGet {
				r.Body = http.MaxBytesReader(w, r.Body, 8192)
				if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(cookie.Value, r.PostForm.Get("csrf")) {
					http.Error(w, "invalid request", http.StatusForbidden)
					return
				}
			}
			handler(w, r)
		})
	}
	// These operational reads use the same live Admin session and panels
	// permission check above. Telegram customer authorization is not accepted.
	register("GET /api/panels/{id}/allocation-status", allocationStatusHandler(shop, capacity))
	register("GET /api/panels/{id}/capacity-alert-settings", capacitySettingsHandler(shop))
	register("GET /api/allocation/alerts", capacityAlertHistoryHandler(shop))
	// Expiry retention and manual-review endpoints share the Admin session and
	// panels permission checks. They expose no remote-deletion controls.
	register("GET /api/key-retention/settings", keyRetentionSettingsHandler(shop))
	register("POST /api/key-retention/settings", keyRetentionWriteHandler(shop, security, clock))
	register("GET /api/key-retention/history", keyCleanupHistoryHandler(shop))
	register("GET /api/key-retention/preview/{kind}/{id}", keyCleanupPreviewHandler(shop, capacity, clock))
	register("POST /api/key-retention/review/{kind}/{id}", cleanupReviewWriteHandler(shop, security, clock))
	mountAllocationManagement(register, shop, security, capacity, clock)
	register("GET /api/capacity", func(w http.ResponseWriter, r *http.Request) {
		rows, err := shop.QueryContext(r.Context(), `SELECT id FROM panels ORDER BY id`)
		if err != nil {
			http.Error(w, "capacity data unavailable", http.StatusServiceUnavailable)
			return
		}
		result := []capacityView{}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				http.Error(w, "capacity data unavailable", http.StatusServiceUnavailable)
				return
			}
			view, _, readErr := capacity.snapshot(r.Context(), id)
			if readErr != nil {
				view = capacity.unavailable(r.Context(), id)
			}
			result = append(result, view)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			http.Error(w, "capacity data unavailable", http.StatusServiceUnavailable)
			return
		}
		rows.Close()
		customerJSON(w, map[string]any{"panels": result, "external_panel_changes_can_race_a_sync": true})
	})
	register("GET /api/panels/{id}/capacity", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			serverGroupResponse(w, errInvalid)
			return
		}
		view, _, err := capacity.snapshot(r.Context(), id)
		if err != nil {
			view = capacity.unavailable(r.Context(), id)
		}
		customerJSON(w, view)
	})
	register("POST /api/capacity/defaults", func(w http.ResponseWriter, r *http.Request) {
		panelLimit, pErr := strconv.Atoi(r.PostForm.Get("max_panel_clients"))
		inboundLimit, iErr := strconv.Atoi(r.PostForm.Get("max_inbound_clients"))
		if pErr != nil || iErr != nil || !validCapacityLimit(panelLimit) || !validCapacityLimit(inboundLimit) {
			serverGroupResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		if err := writeCapacityDefaults(r.Context(), shop, security, cookie.Value, panelLimit, inboundLimit, clock()); err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/panels/{id}/capacity", func(w http.ResponseWriter, r *http.Request) {
		panelID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		limit, parseErr := strconv.Atoi(r.PostForm.Get("max_clients"))
		if err != nil || panelID < 1 || parseErr != nil || !validCapacityLimit(limit) {
			capacityResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		if err := writeCapacityLimit(r.Context(), shop, security, cookie.Value, panelID, 0, &limit, clock()); err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/panels/{id}/capacity/reset", func(w http.ResponseWriter, r *http.Request) {
		panelID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || panelID < 1 {
			capacityResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		if err := writeCapacityLimit(r.Context(), shop, security, cookie.Value, panelID, 0, nil, clock()); err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/panels/{id}/inbounds/{inbound}/capacity", func(w http.ResponseWriter, r *http.Request) {
		panelID, pErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
		inboundID, iErr := strconv.ParseInt(r.PathValue("inbound"), 10, 64)
		limit, lErr := strconv.Atoi(r.PostForm.Get("max_clients"))
		if pErr != nil || iErr != nil || panelID < 1 || inboundID < 1 || lErr != nil || !validCapacityLimit(limit) {
			capacityResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		if err := writeCapacityLimit(r.Context(), shop, security, cookie.Value, panelID, inboundID, &limit, clock()); err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/panels/{id}/inbounds/{inbound}/capacity/reset", func(w http.ResponseWriter, r *http.Request) {
		panelID, pErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
		inboundID, iErr := strconv.ParseInt(r.PathValue("inbound"), 10, 64)
		if pErr != nil || iErr != nil || panelID < 1 || inboundID < 1 {
			capacityResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		if err := writeCapacityLimit(r.Context(), shop, security, cookie.Value, panelID, inboundID, nil, clock()); err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	syncer := &panelSyncService{shop: shop, panels: capacity.panels, cache: capacity.cache, capacity: capacity, now: clock}
	if len(syncers) > 0 && syncers[0] != nil {
		syncer = syncers[0]
	}
	mountPanelSync(register, shop, security, syncer, clock)
}

func validCapacityLimit(value int) bool { return value >= 0 && value <= 1000000 }

func (s *capacityService) unavailable(ctx context.Context, panelID int64) capacityView {
	view := capacityView{PanelID: panelID, Status: "unavailable", Fresh: false, Inbounds: []inboundCapacity{}}
	var stamp string
	if err := s.shop.QueryRowContext(ctx, `SELECT synced_at FROM panel_capacity_sync WHERE panel_id=?`, panelID).Scan(&stamp); err == nil {
		view.LastSuccessfulSync = stamp
		if parsed, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
			age := int64(time.Since(parsed).Seconds())
			if age >= 0 {
				view.DataAgeSeconds = &age
			}
		}
	}
	return view
}

func writeCapacityDefaults(ctx context.Context, shop *sql.DB, security securityStore, token string, panelLimit, inboundLimit int, now time.Time) error {
	if !validCapacityLimit(panelLimit) || !validCapacityLimit(inboundLimit) {
		return errInvalid
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return errPanelAuth
		}
		var oldPanel, oldInbound int
		if err := c.QueryRowContext(ctx, `SELECT max_panel_clients,max_inbound_clients FROM capacity_defaults WHERE id=1`).Scan(&oldPanel, &oldInbound); err != nil {
			return err
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `UPDATE capacity_defaults SET max_panel_clients=?,max_inbound_clients=?,updated_by=?,updated_at=? WHERE id=1`, panelLimit, inboundLimit, actor.ID, stamp); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,old_limit,new_limit,created_at)
			VALUES(0,NULL,?,?,?,'defaults_changed',?, ?,?)`, actor.ID, username, actor.Role, oldPanel, panelLimit, stamp)
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,old_limit,new_limit,created_at)
			VALUES(0,NULL,?,?,?,'defaults_changed_inbound',?, ?,?)`, actor.ID, username, actor.Role, oldInbound, inboundLimit, stamp)
		return err
	})
}

func writeCapacityLimit(ctx context.Context, shop *sql.DB, security securityStore, token string, panelID, inboundID int64, limit *int, now time.Time) error {
	if panelID < 1 || inboundID < 0 || limit != nil && !validCapacityLimit(*limit) {
		return errInvalid
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return errPanelAuth
		}
		var panelExists int
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM panels WHERE id=?)`, panelID).Scan(&panelExists); err != nil {
			return err
		}
		if panelExists != 1 {
			return sql.ErrNoRows
		}
		old := sql.NullInt64{}
		if inboundID == 0 {
			err = c.QueryRowContext(ctx, `SELECT max_clients FROM panel_capacity_limits WHERE panel_id=?`, panelID).Scan(&old)
		} else {
			err = c.QueryRowContext(ctx, `SELECT max_clients FROM inbound_capacity_limits WHERE panel_id=? AND inbound_id=?`, panelID, inboundID).Scan(&old)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		action := "limit_reset"
		if limit != nil {
			action = "limit_changed"
			if inboundID == 0 {
				_, err = c.ExecContext(ctx, `INSERT INTO panel_capacity_limits(panel_id,max_clients,updated_by,updated_at) VALUES(?,?,?,?) ON CONFLICT(panel_id) DO UPDATE SET max_clients=excluded.max_clients,updated_by=excluded.updated_by,updated_at=excluded.updated_at`, panelID, *limit, actor.ID, stamp)
			} else {
				_, err = c.ExecContext(ctx, `INSERT INTO inbound_capacity_limits(panel_id,inbound_id,max_clients,updated_by,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(panel_id,inbound_id) DO UPDATE SET max_clients=excluded.max_clients,updated_by=excluded.updated_by,updated_at=excluded.updated_at`, panelID, inboundID, *limit, actor.ID, stamp)
			}
		} else if inboundID == 0 {
			_, err = c.ExecContext(ctx, `DELETE FROM panel_capacity_limits WHERE panel_id=?`, panelID)
		} else {
			_, err = c.ExecContext(ctx, `DELETE FROM inbound_capacity_limits WHERE panel_id=? AND inbound_id=?`, panelID, inboundID)
		}
		if err != nil {
			return err
		}
		var newValue any
		if limit != nil {
			newValue = *limit
		}
		_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,old_limit,new_limit,created_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, panelID, nullablePositive(inboundID), actor.ID, username, actor.Role, action, nullIntValue(old), newValue, stamp)
		return err
	})
}

func nullIntValue(value sql.NullInt64) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}

func capacityResponse(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errInvalid):
		http.Error(w, "invalid capacity setting", http.StatusBadRequest)
	case errors.Is(err, errPanelAuth):
		http.Error(w, "permission denied", http.StatusForbidden)
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "panel unavailable", http.StatusNotFound)
	default:
		http.Error(w, "capacity operation unavailable", http.StatusServiceUnavailable)
	}
}
