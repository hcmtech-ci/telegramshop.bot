package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const miniImagePrefix = "mini-image-v1:"

var miniNonce = regexp.MustCompile("^[A-Za-z0-9_-]{16,128}$")

func mountMiniCustomer(mux *http.ServeMux, store financeStore, token, origin string, clock func() time.Time, panels panelStore, cache *panelReadCache, provision provisionRemote) {
	if token == "" || origin == "" {
		return
	}
	register := func(pattern string, write bool, fn func(http.ResponseWriter, *http.Request, int64, string)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			raw := r.Header.Values("X-Telegram-Init-Data")
			if len(raw) != 1 {
				http.Error(w, "Telegram authorization required", 401)
				return
			}
			id, err := telegramCustomer(raw[0], token, clock())
			if err != nil {
				http.Error(w, "Telegram authorization required", 401)
				return
			}
			if r.URL.Path != "/api/mini/session" && !validMiniSession(r.Context(), store.shop, raw[0], r.Header.Get("X-Mini-Session"), clock()) {
				http.Error(w, "Reopen the app from Telegram", 401)
				return
			}
			if write && (!validOrigin(r, origin) || !validAutomationCSRF(raw[0], token, r.Header.Get("X-CSRF-Token"))) {
				http.Error(w, "invalid request", 403)
				return
			}
			if !write && ((r.Header.Get("Origin") != "" && !validOrigin(r, origin)) || r.Header.Get("Sec-Fetch-Site") == "cross-site") {
				http.Error(w, "invalid request origin", 403)
				return
			}
			allowed, err := customerHTTPAllowed(r.Context(), store.shop, id, clock())
			if err != nil || !allowed {
				http.Error(w, "customer service unavailable", 503)
				return
			}
			fn(w, r, id, raw[0])
		})
	}
	register("GET /api/mini/session", false, func(w http.ResponseWriter, r *http.Request, id int64, raw string) {
		miniToken, sessionErr := startMiniSession(r.Context(), store.shop, raw, clock())
		if sessionErr != nil {
			http.Error(w, "Reopen the app from Telegram", 401)
			return
		}
		values, _ := url.ParseQuery(raw)
		var user struct {
			First    string `json:"first_name"`
			Last     string `json:"last_name"`
			Username string `json:"username"`
		}
		if json.Unmarshal([]byte(values.Get("user")), &user) != nil {
			http.Error(w, "invalid identity", 401)
			return
		}
		name := strings.TrimSpace(user.First + " " + user.Last)
		if name == "" {
			name = user.Username
		}
		if name == "" {
			name = "TG-" + strconv.FormatInt(id, 10)
		}
		if len(name) > 256 || len(user.Username) > 128 {
			http.Error(w, "invalid identity", 401)
			return
		}
		_, err := store.shop.ExecContext(r.Context(), "INSERT INTO users(id,name,username,created) VALUES(?,?,NULLIF(?,''),?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,username=coalesce(excluded.username,users.username)", id, name, user.Username, clock().UTC().Format(time.RFC3339Nano))
		if err != nil {
			http.Error(w, "profile unavailable", 503)
			return
		}
		balance, err := walletBalance(r.Context(), store.shop, id)
		if err != nil {
			http.Error(w, "wallet unavailable", 503)
			return
		}
		customerJSON(w, map[string]any{"telegram_id": strconv.FormatInt(id, 10), "name": name, "username": user.Username, "balance_mmk": strconv.FormatInt(balance, 10), "csrf_token": automationCSRF(raw, token), "session_token": miniToken})
	})
	// Forward only the explicitly listed customer contracts. The underlying handlers
	// independently recheck Telegram identity and ownership.
	for _, route := range []struct {
		pattern string
		write   bool
	}{
		{"GET wallet", false}, {"GET server-groups", false}, {"GET server-groups/{group_id}/plans", false},
		{"GET keys/{kind}/{id}", false}, {"GET keys/{kind}/{id}/renewal-plans", false}, {"POST keys/{kind}/{id}/renewals", true},
		{"POST checkout", true}, {"GET orders/{id}", false}, {"GET automation", false}, {"GET automation/executions", false}, {"POST automation/mandates", true}, {"POST automation/mandates/{id}/revoke", true},
	} {
		parts := strings.SplitN(route.pattern, " ", 2)
		pattern := parts[0] + " /api/mini/" + parts[1]
		register(pattern, route.write, func(w http.ResponseWriter, r *http.Request, _ int64, _ string) {
			clone := r.Clone(r.Context())
			u := *r.URL
			u.Path = "/api/customer/" + strings.TrimPrefix(r.URL.Path, "/api/mini/")
			u.RawPath = ""
			clone.URL = &u
			mux.ServeHTTP(w, clone)
		})
	}
	// Customer group summaries contain only aggregate, verified capacity.
	register("GET /api/mini/groups", false, func(w http.ResponseWriter, r *http.Request, _ int64, _ string) {
		rows, err := store.shop.QueryContext(r.Context(), "SELECT id,display_name,country_code FROM server_groups WHERE status='active' ORDER BY priority,stable_id")
		if err != nil {
			http.Error(w, "groups unavailable", 503)
			return
		}
		type group struct {
			ID        int64  `json:"id"`
			Name      string `json:"name"`
			Country   string `json:"country_code"`
			State     string `json:"state"`
			Available *int   `json:"available"`
		}
		result := []group{}
		for rows.Next() {
			var g group
			if rows.Scan(&g.ID, &g.Name, &g.Country) != nil {
				rows.Close()
				http.Error(w, "groups unavailable", 503)
				return
			}
			result = append(result, g)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			http.Error(w, "groups unavailable", 503)
			return
		}
		for i := range result {
			result[i].State = "temporarily_unavailable"
			if store.capacity != nil {
				ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
				s, e := store.capacity.groupCapacity(ctx, result[i].ID)
				cancel()
				if e == nil && s.Fresh {
					result[i].State = s.State
					n := s.Available
					result[i].Available = &n
				}
			}
		}
		customerJSON(w, result)
	})
	register("GET /api/mini/keys", false, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		rows, err := store.shop.QueryContext(r.Context(), "SELECT 'order',id,coalesce(plan,''),coalesce(panel_id,0),coalesce(inbound_id,0),coalesce((SELECT g.country_code FROM panel_group_assignments a JOIN server_groups g ON g.id=a.group_id WHERE a.panel_id=orders.panel_id),'') FROM orders WHERE user_id=? AND status='completed' AND deleted_at IS NULL AND client_info IS NOT NULL UNION ALL SELECT 'free',id,coalesce(plan,''),coalesce(panel_id,0),coalesce(inbound_id,0),coalesce((SELECT g.country_code FROM panel_group_assignments a JOIN server_groups g ON g.id=a.group_id WHERE a.panel_id=free_keys.panel_id),'') FROM free_keys WHERE user_id=? AND deleted_at IS NULL AND client_info IS NOT NULL ORDER BY 2 DESC LIMIT 100", id, id)
		if err != nil {
			http.Error(w, "keys unavailable", 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var kind, plan, country string
			var key, panel, inbound int64
			if rows.Scan(&kind, &key, &plan, &panel, &inbound, &country) != nil {
				http.Error(w, "keys unavailable", 503)
				return
			}
			item := map[string]any{"kind": kind, "id": key, "plan": plan, "panel_id": panel, "inbound_id": inbound, "country_code": country}
			if kind == "order" {
				// The managed key for a purchased subscription is the completed order.
				item["order_id"] = key
			}
			out = append(out, item)
		}
		if rows.Err() != nil {
			http.Error(w, "keys unavailable", 503)
			return
		}
		customerJSON(w, out)
	})
	register("GET /api/mini/keys/{kind}/{id}/usage", false, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		key, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		kind := r.PathValue("kind")
		if err != nil || key < 1 || (kind != "order" && kind != "free") {
			http.Error(w, "invalid key", 400)
			return
		}
		query := "SELECT client_info,coalesce(panel_id,0),coalesce(inbound_id,0) FROM orders WHERE id=? AND user_id=? AND status='completed' AND deleted_at IS NULL"
		if kind == "free" {
			query = "SELECT client_info,coalesce(panel_id,0),coalesce(inbound_id,0) FROM free_keys WHERE id=? AND user_id=? AND deleted_at IS NULL"
		}
		var data string
		var panel, inbound int64
		if store.shop.QueryRowContext(r.Context(), query, key, id).Scan(&data, &panel, &inbound) != nil {
			http.NotFound(w, r)
			return
		}
		var saved issuedClient
		if json.Unmarshal([]byte(data), &saved) != nil || cache == nil || panel < 1 || inbound < 1 {
			customerJSON(w, map[string]any{"state": "unavailable"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		client, e := cache.get(ctx, panels, panel)
		if e != nil {
			customerJSON(w, map[string]any{"state": "unavailable"})
			return
		}
		current, e := client.readClient(ctx, saved.Email)
		if e != nil || !keyMatchesPanelClient(current, panel, inbound, saved) {
			customerJSON(w, map[string]any{"state": "unavailable"})
			return
		}
		used := trafficSum(&current.Up, &current.Down)
		if used == nil {
			customerJSON(w, map[string]any{"state": "unavailable"})
			return
		}
		customerJSON(w, map[string]any{"state": "verified", "used_bytes": *used, "quota_bytes": current.Quota, "expiry_ms": current.Expiry, "enabled": current.Enabled})
	})
	register("GET /api/mini/keys/{kind}/{id}/qr", false, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		key, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		kind := r.PathValue("kind")
		if err != nil || key < 1 || (kind != "order" && kind != "free") {
			http.Error(w, "invalid key", 400)
			return
		}
		q := "SELECT client_info,coalesce(panel_id,0),coalesce(inbound_id,0) FROM orders WHERE id=? AND user_id=? AND status='completed' AND deleted_at IS NULL"
		if kind == "free" {
			q = "SELECT client_info,coalesce(panel_id,0),coalesce(inbound_id,0) FROM free_keys WHERE id=? AND user_id=? AND deleted_at IS NULL"
		}
		var raw string
		var panel, inbound int64
		var saved issuedClient
		if store.shop.QueryRowContext(r.Context(), q, key, id).Scan(&raw, &panel, &inbound) != nil || json.Unmarshal([]byte(raw), &saved) != nil {
			http.NotFound(w, r)
			return
		}
		value := saved.URI
		if r.URL.Query().Get("type") == "subscription" {
			value = saved.SubscriptionURL
			if cache != nil {
				value = resolveXUISubscription(r.Context(), panels, cache, panel, inbound, saved)
			}
		}
		if len(value) == 0 || len(value) > 2048 {
			http.NotFound(w, r)
			return
		}
		data, e := qrcode.Encode(value, qrcode.Medium, 256)
		if e != nil {
			http.Error(w, "QR unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data)
	})
	mountMiniRecords(register, store, token, clock, provision)
}

type miniRegister func(string, bool, func(http.ResponseWriter, *http.Request, int64, string))

func miniImage(r *http.Request) ([]byte, error) {
	f, _, err := r.FormFile("image")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 2<<20+1))
	if err != nil || len(raw) > 2<<20 {
		return nil, errInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return nil, errInvalid
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errInvalid
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil || out.Len() > 2<<20 {
		return nil, errInvalid
	}
	return out.Bytes(), nil
}

func miniImageOpen(key, stored string) ([]byte, error) {
	if !strings.HasPrefix(stored, miniImagePrefix) {
		return nil, errors.New("not a mini image")
	}
	return openFernet(key, strings.TrimPrefix(stored, miniImagePrefix), 3000000)
}
