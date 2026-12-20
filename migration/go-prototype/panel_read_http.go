package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type panelSummary struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	VPNHost string `json:"vpn_host"`
	Enabled bool   `json:"enabled"`
}

type panelOverview struct {
	ClientCounts        *dashboardClientCounts `json:"client_counts,omitempty"`
	ID                  int64                  `json:"id"`
	Name                string                 `json:"name"`
	VPNHost             string                 `json:"vpn_host"`
	Enabled             bool                   `json:"enabled"`
	Status              string                 `json:"status"`
	OnlineClients       *int                   `json:"online_clients"`
	Inbounds            []panelInbound         `json:"inbounds"`
	Monitoring          *monitorReading        `json:"monitoring,omitempty"`
	MonitoringUpdatedAt *int64                 `json:"monitoring_updated_at,omitempty"`
}

type panelReadCache struct {
	mu      sync.Mutex
	clients map[int64]cachedPanelClient
}
type cachedPanelClient struct {
	revision string
	client   *xuiClient
}

func (cache *panelReadCache) get(ctx context.Context, store panelStore, id int64) (*xuiClient, error) {
	p, err := readPanel(ctx, store.db, id)
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, sql.ErrNoRows
	}
	revision := p.revision()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if prior, ok := cache.clients[id]; ok && prior.revision == revision {
		return prior.client, nil
	}
	access, err := store.access(p)
	if err != nil {
		return nil, errPanelAuth
	}
	client, err := store.connect(access)
	if err != nil {
		return nil, err
	}
	if old, ok := cache.clients[id]; ok {
		old.client.http.CloseIdleConnections()
	}
	if len(cache.clients) >= 64 {
		for id, old := range cache.clients {
			old.client.http.CloseIdleConnections()
			delete(cache.clients, id)
			break
		}
	}
	cache.clients[id] = cachedPanelClient{revision, client}
	return client, nil
}

func mountPanels(mux *http.ServeMux, security securityStore, store panelStore, cache *panelReadCache, monitors *monitorReads, capacity *capacityService, clock func() time.Time, origin string) {
	register := func(path string, handler http.HandlerFunc) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			cookie, err := r.Cookie(sessionCookie)
			if err != nil || !sessionPattern.MatchString(cookie.Value) {
				http.Error(w, "authentication required", 401)
				return
			}
			actor, err := security.session(r.Context(), cookie.Value, clock())
			if err != nil || !actor.allows("panels") || strings.Contains(path, " /api/health") && !actor.allows("monitoring") {
				http.Error(w, "permission denied", 403)
				return
			}
			if r.Method != http.MethodGet {
				r.Body = http.MaxBytesReader(w, r.Body, 8192)
				if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(cookie.Value, r.PostForm.Get("csrf")) {
					http.Error(w, "invalid request", 403)
					return
				}
			}
			handler(w, r)
		})
	}
	register("GET /api/panels", func(w http.ResponseWriter, r *http.Request) {
		rows, err := store.db.QueryContext(r.Context(), `SELECT id,name,coalesce(share_host,''),coalesce(enabled,0) FROM panels ORDER BY id`)
		if err != nil {
			http.Error(w, "panel catalog unavailable", 503)
			return
		}
		defer rows.Close()
		panels := []panelSummary{}
		for rows.Next() {
			var p panelSummary
			if rows.Scan(&p.ID, &p.Name, &p.VPNHost, &p.Enabled) != nil {
				http.Error(w, "panel catalog unavailable", 503)
				return
			}
			panels = append(panels, p)
		}
		if rows.Err() != nil {
			http.Error(w, "panel catalog unavailable", 503)
			return
		}
		customerJSON(w, panels)
	})
	register("GET /api/overview", func(w http.ResponseWriter, r *http.Request) {
		var rows *sql.Rows
		var err error
		if raw := r.URL.Query().Get("panel_id"); raw != "" {
			id, parseErr := strconv.ParseInt(raw, 10, 64)
			if parseErr != nil || id < 1 {
				panelResponse(w, errInvalid)
				return
			}
			rows, err = store.db.QueryContext(r.Context(), `SELECT id,name,coalesce(share_host,''),coalesce(enabled,0) FROM panels WHERE id=?`, id)
		} else {
			rows, err = store.db.QueryContext(r.Context(), `SELECT id,name,coalesce(share_host,''),coalesce(enabled,0) FROM panels ORDER BY id`)
		}
		if err != nil {
			http.Error(w, "panel catalog unavailable", 503)
			return
		}
		defer rows.Close()
		panels := []panelOverview{}
		for rows.Next() {
			var item panelOverview
			if rows.Scan(&item.ID, &item.Name, &item.VPNHost, &item.Enabled) != nil {
				http.Error(w, "panel catalog unavailable", 503)
				return
			}
			item.Inbounds = []panelInbound{}
			item.Status = "disabled"
			if item.Enabled {
				item.Status = "unavailable"
				ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
				client, connectErr := cache.get(ctx, store, item.ID)
				if connectErr == nil {
					if inboundRows, readErr := client.inbounds(ctx); readErr == nil {
						item.Status = "connected"
						item.Inbounds = inboundRows
						item.ClientCounts = dashboardCounts(inboundRows)
						item.OnlineClients = client.onlineCount(ctx)
					}
				}
				cancel()
			}
			cookie, _ := r.Cookie(sessionCookie)
			actor, authErr := security.session(r.Context(), cookie.Value, clock())
			if authErr == nil && actor.allows("monitoring") {
				item.Monitoring = monitors.read(r.Context(), store, item.ID, clock)
				item.MonitoringUpdatedAt = monitors.lastSuccess(item.ID)
			}
			panels = append(panels, item)
		}
		if rows.Err() != nil {
			http.Error(w, "panel catalog unavailable", 503)
			return
		}
		if len(panels) == 0 && r.URL.Query().Get("panel_id") != "" {
			http.Error(w, "panel unavailable", 404)
			return
		}
		customerJSON(w, map[string]any{"panels": panels})
	})
	register("GET /api/panels/{id}/inbounds", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid panel", 400)
			return
		}
		client, err := cache.get(r.Context(), store, id)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "panel unavailable", 404)
			return
		}
		if err != nil {
			http.Error(w, "panel connection unavailable", 503)
			return
		}
		inbounds, err := client.inbounds(r.Context())
		if err != nil {
			http.Error(w, "panel connection unavailable", 503)
			return
		}
		customerJSON(w, inbounds)
	})
	register("GET /api/panels/{id}/inbounds/{inbound}/clients", func(w http.ResponseWriter, r *http.Request) {
		if !panelClientAuthorized(w, r, security, clock()) {
			return
		}
		id, a := strconv.ParseInt(r.PathValue("id"), 10, 64)
		inbound, b := strconv.ParseInt(r.PathValue("inbound"), 10, 64)
		if a != nil || b != nil || id < 1 || inbound < 1 {
			panelResponse(w, errInvalid)
			return
		}
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("search")))
		offset := 0
		if raw := r.URL.Query().Get("offset"); raw != "" {
			var err error
			offset, err = strconv.Atoi(raw)
			if err != nil || offset < 0 {
				panelResponse(w, errInvalid)
				return
			}
		}
		if len(q) > 128 {
			panelResponse(w, errInvalid)
			return
		}
		client, err := cache.get(r.Context(), store, id)
		if err != nil {
			panelResponse(w, err)
			return
		}
		rows, err := client.inbounds(r.Context())
		if err != nil {
			panelResponse(w, err)
			return
		}
		for _, row := range rows {
			if row.ID != inbound {
				continue
			}
			if row.TotalClients == nil {
				panelResponse(w, errPanelProtocol)
				return
			}
			result := make([]panelClient, 0, 50)
			matched := 0
			for _, record := range row.clients {
				if !strings.Contains(strings.ToLower(record.Name), q) {
					continue
				}
				if matched >= offset && len(result) < 50 {
					result = append(result, record)
				}
				matched++
			}
			customerJSON(w, map[string]any{"panel_id": id, "inbound_id": inbound, "matched": matched, "offset": offset, "clients": result})
			return
		}
		panelResponse(w, sql.ErrNoRows)
	})
	register("GET /api/panels/{id}/monitoring", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			panelResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		actor, err := security.session(r.Context(), cookie.Value, clock())
		if err != nil || !actor.allows("monitoring") {
			http.Error(w, "permission denied", 403)
			return
		}
		record, err := readPanel(r.Context(), store.db, id)
		if err != nil {
			panelResponse(w, err)
			return
		}
		reading := monitors.read(r.Context(), store, id, clock)
		customerJSON(w, map[string]any{"panel_id": record.ID, "available": reading != nil, "reading": reading})
	})
	register("POST /api/panels/{id}/inbounds/{inbound}/enabled", func(w http.ResponseWriter, r *http.Request) {
		id, a := strconv.ParseInt(r.PathValue("id"), 10, 64)
		inbound, b := strconv.ParseInt(r.PathValue("inbound"), 10, 64)
		value := r.PostForm.Get("enabled")
		if a != nil || b != nil || id < 1 || inbound < 1 || (value != "true" && value != "false") || r.PostForm.Get("confirm") != "change-inbound" {
			panelResponse(w, errInvalid)
			return
		}
		client, err := cache.get(r.Context(), store, id)
		if err != nil {
			panelResponse(w, err)
			return
		}
		if err := client.setInboundEnabled(r.Context(), inbound, value == "true"); err != nil {
			panelResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mountPanelClientRoutes(register, security, store, cache, clock)
	mountTransferRoutes(register, store.db, security, store, cache, capacity, clock)
	mountHealth(register, store.db, security, clock)
	register("GET /api/panels/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			panelResponse(w, errInvalid)
			return
		}
		p, err := readPanel(r.Context(), store.db, id)
		if err != nil {
			panelResponse(w, err)
			return
		}
		customerJSON(w, map[string]any{"panel": p.panelSummary, "management_url": p.URL, "username": p.Username, "auth_method": p.Mode, "private_cidr": p.Private, "revision": p.revision()})
	})
	register("POST /api/panels", func(w http.ResponseWriter, r *http.Request) { panelWrite(w, r, store, security, clock(), 0, "create") })
	register("POST /api/panels/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			panelResponse(w, errInvalid)
			return
		}
		switch action := r.PathValue("action"); action {
		case "edit", "enable", "disable", "remove", "test":
			panelWrite(w, r, store, security, clock(), id, action)
		default:
			http.NotFound(w, r)
		}
	})
}

func panelWrite(w http.ResponseWriter, r *http.Request, store panelStore, security securityStore, now time.Time, id int64, action string) {
	ctx := r.Context()
	var old, next panelRecord
	var err error
	if id > 0 {
		old, err = readPanel(ctx, store.db, id)
		if err != nil {
			panelResponse(w, err)
			return
		}
	}
	if action == "remove" && r.PostForm.Get("confirm") != "remove" {
		panelResponse(w, errInvalid)
		return
	}
	if action == "create" || action == "edit" {
		if action == "edit" && r.PostForm.Get("revision") != old.revision() {
			panelResponse(w, errConflict)
			return
		}
		input := panelEdit{Name: r.PostForm.Get("name"), VPNHost: r.PostForm.Get("vpn_host"), URL: r.PostForm.Get("management_url"), Username: r.PostForm.Get("username"), Mode: r.PostForm.Get("auth_method"), Private: r.PostForm.Get("private_cidr"), Secret: r.PostForm.Get("credential")}
		next, err = store.propose(old, input, now)
		if err != nil {
			panelResponse(w, err)
			return
		}
		if input.Secret != "" {
			if _, err = store.test(ctx, next); err != nil {
				panelResponse(w, err)
				return
			}
		}
	}
	if action == "test" {
		count, err := store.test(ctx, old)
		if err != nil {
			panelResponse(w, err)
			return
		}
		customerJSON(w, map[string]any{"inbounds": count, "authentication": old.Mode})
		return
	}
	cookie, _ := r.Cookie(sessionCookie)
	err = financeTransaction(ctx, store.db, func(c *sql.Conn) error {
		actor, err := security.session(ctx, cookie.Value, now)
		if err != nil || !actor.allows("panels") {
			return errPanelAuth
		}
		var username string
		if err := security.db.QueryRowContext(ctx, `SELECT username FROM admin_accounts WHERE id=? AND active=1`, actor.ID).Scan(&username); err != nil {
			return errPanelAuth
		}
		if action == "create" || action == "edit" {
			id, err = savePanel(ctx, c, next, old, now)
		} else {
			err = changePanel(ctx, c, id, action)
		}
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO panel_change_audit(panel_id,actor_account_id,actor_username,actor_role,action) VALUES(?,?,?,?,?)`, id, actor.ID, username, actor.Role, action)
		return err
	})
	if err != nil {
		panelResponse(w, err)
		return
	}
	if action == "create" {
		customerJSON(w, map[string]int64{"id": id})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func panelResponse(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errInvalid):
		http.Error(w, "invalid panel configuration or confirmation", 400)
	case errors.Is(err, errConflict):
		http.Error(w, "panel configuration changed or has dependencies", 409)
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "panel unavailable", 404)
	case errors.Is(err, errPanelAuth):
		http.Error(w, "panel authentication or permission denied", 403)
	case errors.Is(err, errPanelUnknown):
		http.Error(w, "remote outcome unknown; read the current state before retrying", 502)
	default:
		http.Error(w, "panel connection or API capability unavailable", 503)
	}
}
