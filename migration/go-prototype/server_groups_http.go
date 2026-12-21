package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var groupIDPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
var groupCountryPattern = regexp.MustCompile(`^[A-Z]{2}$`)

func mountServerGroups(mux *http.ServeMux, security securityStore, shop *sql.DB, clock func() time.Time, origin string) {
	register := func(path string, handler http.HandlerFunc) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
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
	register("GET /api/server-groups", func(w http.ResponseWriter, r *http.Request) {
		groups, err := listServerGroups(r.Context(), shop)
		if err != nil {
			http.Error(w, "server groups unavailable", http.StatusServiceUnavailable)
			return
		}
		customerJSON(w, map[string]any{"groups": groups})
	})
	register("GET /api/server-groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			serverGroupResponse(w, errInvalid)
			return
		}
		group, err := readServerGroup(r.Context(), shop, id)
		if err != nil {
			serverGroupResponse(w, err)
			return
		}
		group.Panels, err = groupPanels(r.Context(), shop, id)
		if err != nil {
			serverGroupResponse(w, err)
			return
		}
		customerJSON(w, map[string]any{"group": group})
	})
	register("GET /api/panels/{id}/group", func(w http.ResponseWriter, r *http.Request) {
		panelID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || panelID < 1 {
			serverGroupResponse(w, errInvalid)
			return
		}
		var exists int
		if err := shop.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM panels WHERE id=?)", panelID).Scan(&exists); err != nil {
			serverGroupResponse(w, err)
			return
		}
		if exists == 0 {
			serverGroupResponse(w, sql.ErrNoRows)
			return
		}
		var groupID *int64
		var stableID *string
		var countryCode *string
		var status *string
		var id int64
		var stable, country, state string
		err = shop.QueryRowContext(r.Context(), `SELECT g.id,g.stable_id,g.country_code,g.status FROM panel_group_assignments a
			JOIN server_groups g ON g.id=a.group_id WHERE a.panel_id=?`, panelID).Scan(&id, &stable, &country, &state)
		if err == nil {
			groupID, stableID, countryCode, status = &id, &stable, &country, &state
		} else if !errors.Is(err, sql.ErrNoRows) {
			serverGroupResponse(w, err)
			return
		}
		customerJSON(w, map[string]any{"panel_id": panelID, "group_id": groupID, "stable_id": stableID, "country_code": countryCode, "status": status})
	})
	register("POST /api/server-groups", func(w http.ResponseWriter, r *http.Request) {
		input := serverGroupInput{StableID: r.PostForm.Get("stable_id"), DisplayName: r.PostForm.Get("display_name"), CountryCode: r.PostForm.Get("country_code"), Priority: formInt(r.PostForm.Get("priority")), Status: r.PostForm.Get("status")}
		if !validServerGroup(input, true) {
			serverGroupResponse(w, errInvalid)
			return
		}
		id, err := writeServerGroup(r.Context(), shop, security, r, clock(), "create", 0, input)
		if err != nil {
			serverGroupResponse(w, err)
			return
		}
		customerJSON(w, map[string]int64{"id": id})
	})
	register("POST /api/server-groups/{id}/edit", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		input := serverGroupInput{DisplayName: r.PostForm.Get("display_name"), CountryCode: r.PostForm.Get("country_code"), Priority: formInt(r.PostForm.Get("priority")), Status: r.PostForm.Get("status")}
		if err != nil || id < 1 || !validServerGroup(input, false) {
			serverGroupResponse(w, errInvalid)
			return
		}
		input.StableID = r.PostForm.Get("stable_id") // required as an immutable identity check
		if !groupIDPattern.MatchString(input.StableID) {
			serverGroupResponse(w, errInvalid)
			return
		}
		if _, err := writeServerGroup(r.Context(), shop, security, r, clock(), "edit", id, input); err != nil {
			serverGroupResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/server-groups/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		status := r.PostForm.Get("status")
		stableID := r.PostForm.Get("stable_id")
		if err != nil || id < 1 || !groupIDPattern.MatchString(stableID) || status != "active" && status != "paused" {
			serverGroupResponse(w, errInvalid)
			return
		}
		input := serverGroupInput{StableID: stableID, Status: status}
		if _, err := writeServerGroup(r.Context(), shop, security, r, clock(), "status", id, input); err != nil {
			serverGroupResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/server-groups/{id}/delete", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 || r.PostForm.Get("confirm") != "delete" {
			serverGroupResponse(w, errInvalid)
			return
		}
		if err := deleteServerGroup(r.Context(), shop, security, r, clock(), id); err != nil {
			serverGroupResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/panels/{id}/group", func(w http.ResponseWriter, r *http.Request) {
		panelID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		groupID, parseErr := strconv.ParseInt(r.PostForm.Get("group_id"), 10, 64)
		if err != nil || parseErr != nil || panelID < 1 || groupID < 0 {
			serverGroupResponse(w, errInvalid)
			return
		}
		if err := assignPanelGroup(r.Context(), shop, security, r, clock(), panelID, groupID); err != nil {
			serverGroupResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func formInt(raw string) int {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return -1
	}
	return value
}

func validServerGroup(input serverGroupInput, creating bool) bool {
	if creating && (len(input.StableID) < 2 || len(input.StableID) > 40 || !groupIDPattern.MatchString(input.StableID)) {
		return false
	}
	if strings.TrimSpace(input.DisplayName) == "" || len(input.DisplayName) > 120 || strings.TrimSpace(input.DisplayName) != input.DisplayName || strings.ContainsAny(input.DisplayName, "\x00\r\n") {
		return false
	}
	if !groupCountryPattern.MatchString(input.CountryCode) {
		return false
	}
	if input.Priority < 0 || input.Priority > 1000000 {
		return false
	}
	return input.Status == "active" || input.Status == "paused"
}

func listServerGroups(ctx context.Context, db *sql.DB) ([]serverGroup, error) {
	rows, err := db.QueryContext(ctx, `SELECT g.id,g.stable_id,g.display_name,g.country_code,g.priority,g.status,g.created_at,g.updated_at,
		p.id,coalesce(p.name,''),coalesce(p.share_host,''),coalesce(p.enabled,0)
		FROM server_groups g LEFT JOIN panel_group_assignments a ON a.group_id=g.id LEFT JOIN panels p ON p.id=a.panel_id
		ORDER BY g.priority,g.id,p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]serverGroup, 0)
	byID := make(map[int64]int)
	for rows.Next() {
		var g serverGroup
		var panelID sql.NullInt64
		var panelName, host sql.NullString
		var enabled sql.NullBool
		if err := rows.Scan(&g.ID, &g.StableID, &g.DisplayName, &g.CountryCode, &g.Priority, &g.Status, &g.CreatedAt, &g.UpdatedAt, &panelID, &panelName, &host, &enabled); err != nil {
			return nil, err
		}
		index, exists := byID[g.ID]
		if !exists {
			g.Panels = []panelSummary{}
			groups = append(groups, g)
			index = len(groups) - 1
			byID[g.ID] = index
		}
		if panelID.Valid {
			groups[index].Panels = append(groups[index].Panels, panelSummary{ID: panelID.Int64, Name: panelName.String, VPNHost: host.String, Enabled: enabled.Bool})
		}
	}
	return groups, rows.Err()
}

func groupPanels(ctx context.Context, db *sql.DB, groupID int64) ([]panelSummary, error) {
	rows, err := db.QueryContext(ctx, `SELECT p.id,coalesce(p.name,''),coalesce(p.share_host,''),coalesce(p.enabled,0)
		FROM panel_group_assignments a JOIN panels p ON p.id=a.panel_id WHERE a.group_id=? ORDER BY p.id`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []panelSummary{}
	for rows.Next() {
		var item panelSummary
		if err := rows.Scan(&item.ID, &item.Name, &item.VPNHost, &item.Enabled); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func readServerGroup(ctx context.Context, db schemaReader, id int64) (serverGroup, error) {
	var group serverGroup
	err := db.QueryRowContext(ctx, `SELECT id,stable_id,display_name,country_code,priority,status,created_at,updated_at FROM server_groups WHERE id=?`, id).
		Scan(&group.ID, &group.StableID, &group.DisplayName, &group.CountryCode, &group.Priority, &group.Status, &group.CreatedAt, &group.UpdatedAt)
	return group, err
}

func mutationActor(ctx context.Context, security securityStore, token string, now time.Time) (securityActor, string, error) {
	actor, err := security.session(ctx, token, now)
	if err != nil || !actor.allows("panels") {
		return securityActor{}, "", errPanelAuth
	}
	var username string
	if err := security.db.QueryRowContext(ctx, `SELECT username FROM admin_accounts WHERE id=? AND active=1`, actor.ID).Scan(&username); err != nil {
		return securityActor{}, "", errPanelAuth
	}
	return actor, username, nil
}

func auditServerGroup(ctx context.Context, c *sql.Conn, group serverGroup, actor securityActor, username, action string, details any, now time.Time) error {
	encoded, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, `INSERT INTO server_group_audit(group_id,stable_id,display_name,actor_account_id,actor_username,actor_role,action,details,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, group.ID, group.StableID, group.DisplayName, actor.ID, username, actor.Role, action, string(encoded), now.UTC().Format(time.RFC3339Nano))
	return err
}

func writeServerGroup(ctx context.Context, shop *sql.DB, security securityStore, r *http.Request, now time.Time, action string, id int64, input serverGroupInput) (int64, error) {
	token, err := requestSessionToken(r)
	if err != nil {
		return 0, err
	}
	var output int64
	err = financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return err
		}
		if action == "create" {
			var exists int
			if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM server_groups WHERE stable_id=?)", input.StableID).Scan(&exists); err != nil {
				return err
			}
			if exists != 0 {
				return errConflict
			}
			stamp := now.UTC().Format(time.RFC3339Nano)
			result, err := c.ExecContext(ctx, `INSERT INTO server_groups(stable_id,display_name,country_code,priority,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`, input.StableID, input.DisplayName, input.CountryCode, input.Priority, input.Status, stamp, stamp)
			if err != nil {
				return err
			}
			output, err = result.LastInsertId()
			if err != nil {
				return err
			}
			group, err := readServerGroup(ctx, c, output)
			if err != nil {
				return err
			}
			return auditServerGroup(ctx, c, group, actor, username, action, map[string]any{"country_code": input.CountryCode, "priority": input.Priority, "status": input.Status}, now)
		}
		group, err := readServerGroup(ctx, c, id)
		if err != nil {
			return err
		}
		if input.StableID != group.StableID {
			return errInvalid
		}
		if r.PostForm.Get("revision") != group.UpdatedAt {
			return errConflict
		}
		before := map[string]any{"display_name": group.DisplayName, "country_code": group.CountryCode, "priority": group.Priority, "status": group.Status}
		switch action {
		case "edit":
			if _, err := c.ExecContext(ctx, `UPDATE server_groups SET display_name=?,country_code=?,priority=?,status=?,updated_at=? WHERE id=?`, input.DisplayName, input.CountryCode, input.Priority, input.Status, now.UTC().Format(time.RFC3339Nano), id); err != nil {
				return err
			}
		case "status":
			if _, err := c.ExecContext(ctx, `UPDATE server_groups SET status=?,updated_at=? WHERE id=?`, input.Status, now.UTC().Format(time.RFC3339Nano), id); err != nil {
				return err
			}
		default:
			return errInvalid
		}
		group, err = readServerGroup(ctx, c, id)
		if err != nil {
			return err
		}
		details := map[string]any{"before": before, "after": map[string]any{"display_name": group.DisplayName, "country_code": group.CountryCode, "priority": group.Priority, "status": group.Status}}
		return auditServerGroup(ctx, c, group, actor, username, action, details, now)
	})
	return output, err
}

func requestSessionToken(r *http.Request) (string, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || !sessionPattern.MatchString(cookie.Value) {
		return "", errPanelAuth
	}
	return cookie.Value, nil
}

func deleteServerGroup(ctx context.Context, shop *sql.DB, security securityStore, r *http.Request, now time.Time, id int64) error {
	token, err := requestSessionToken(r)
	if err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return err
		}
		group, err := readServerGroup(ctx, c, id)
		if err != nil {
			return err
		}
		var assigned int
		if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM panel_group_assignments WHERE group_id=?)", id).Scan(&assigned); err != nil {
			return err
		}
		if assigned != 0 {
			return errConflict
		}
		if r.PostForm.Get("revision") != group.UpdatedAt {
			return errConflict
		}
		if err := auditServerGroup(ctx, c, group, actor, username, "delete", map[string]any{}, now); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, "DELETE FROM server_groups WHERE id=?", id)
		return err
	})
}

func assignPanelGroup(ctx context.Context, shop *sql.DB, security securityStore, r *http.Request, now time.Time, panelID, groupID int64) error {
	token, err := requestSessionToken(r)
	if err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return err
		}
		var panel panelSummary
		if err := c.QueryRowContext(ctx, `SELECT id,coalesce(name,''),coalesce(share_host,''),coalesce(enabled,0) FROM panels WHERE id=?`, panelID).Scan(&panel.ID, &panel.Name, &panel.VPNHost, &panel.Enabled); err != nil {
			return err
		}
		var previous int64
		previousErr := c.QueryRowContext(ctx, "SELECT group_id FROM panel_group_assignments WHERE panel_id=?", panelID).Scan(&previous)
		if previousErr != nil && !errors.Is(previousErr, sql.ErrNoRows) {
			return previousErr
		}
		var oldGroup serverGroup
		if previousErr == nil {
			oldGroup, err = readServerGroup(ctx, c, previous)
			if err != nil {
				return err
			}
		}
		var newGroup serverGroup
		if groupID > 0 {
			newGroup, err = readServerGroup(ctx, c, groupID)
			if err != nil {
				return err
			}
			if previous == groupID {
				return nil
			}
			_, err = c.ExecContext(ctx, `INSERT INTO panel_group_assignments(panel_id,group_id,assigned_by,assigned_at) VALUES(?,?,?,?)
				ON CONFLICT(panel_id) DO UPDATE SET group_id=excluded.group_id,assigned_by=excluded.assigned_by,assigned_at=excluded.assigned_at`, panelID, groupID, actor.ID, now.UTC().Format(time.RFC3339Nano))
		} else {
			if previousErr != nil {
				return nil
			}
			_, err = c.ExecContext(ctx, "DELETE FROM panel_group_assignments WHERE panel_id=?", panelID)
		}
		if err != nil {
			return err
		}
		oldStable, newStable := "", ""
		if previousErr == nil {
			oldStable = oldGroup.StableID
		}
		if groupID > 0 {
			newStable = newGroup.StableID
		}
		details := map[string]any{"panel_id": panel.ID, "panel_name": panel.Name, "from_group": oldStable, "to_group": newStable}
		groupForAudit := newGroup
		if groupID == 0 {
			groupForAudit = oldGroup
		}
		if groupForAudit.ID == 0 {
			return errInvalid
		}
		return auditServerGroup(ctx, c, groupForAudit, actor, username, "panel_assignment", details, now)
	})
}

func serverGroupResponse(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errInvalid):
		http.Error(w, "invalid server group request", http.StatusBadRequest)
	case errors.Is(err, errConflict):
		http.Error(w, "server group has dependencies or changed; reload and retry", http.StatusConflict)
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "server group or panel unavailable", http.StatusNotFound)
	case errors.Is(err, errPanelAuth):
		http.Error(w, "permission denied", http.StatusForbidden)
	default:
		http.Error(w, "server group operation unavailable", http.StatusServiceUnavailable)
	}
}
