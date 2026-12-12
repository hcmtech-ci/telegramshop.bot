package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

func customerHTTPAllowed(ctx context.Context, shop *sql.DB, customer int64, now time.Time) (bool, error) {
	var maintenance string
	err := shop.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='maintenance_mode'").Scan(&maintenance)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if maintenance == "1" {
		return false, nil
	}
	var until sql.NullString
	err = shop.QueryRowContext(ctx, "SELECT blocked_until FROM users WHERE id=?", customer).Scan(&until)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if until.Valid && until.String != "" {
		stamp, parseErr := time.Parse(time.RFC3339Nano, until.String)
		if parseErr == nil && stamp.After(now) {
			return false, nil
		}
	}
	return true, nil
}

func telegramCustomer(raw, key string, now time.Time) (int64, error) {
	if key == "" || len(raw) == 0 || len(raw) > 8192 {
		return 0, errInvalid
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return 0, errInvalid
	}
	for name, value := range values {
		if name == "" || strings.ContainsAny(name, "\r\n=") || len(value) != 1 || strings.ContainsAny(value[0], "\r\n") {
			return 0, errInvalid
		}
	}
	provided, err := hex.DecodeString(values.Get("hash"))
	if err != nil || len(provided) != sha256.Size {
		return 0, errInvalid
	}
	values.Del("hash")
	components := make([]string, 0, len(values))
	for name, value := range values {
		components = append(components, name+"="+value[0])
	}
	sort.Strings(components)
	seed := hmac.New(sha256.New, []byte("WebAppData"))
	seed.Write([]byte(key))
	sig := hmac.New(sha256.New, seed.Sum(nil))
	sig.Write([]byte(strings.Join(components, "\n")))
	if !hmac.Equal(provided, sig.Sum(nil)) {
		return 0, errInvalid
	}
	stamp, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil || stamp < now.Unix()-300 || stamp > now.Unix()+15 {
		return 0, errInvalid
	}
	var customer struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal([]byte(values.Get("user")), &customer) != nil || customer.ID <= 0 {
		return 0, errInvalid
	}
	return customer.ID, nil
}

type customerEligibleTarget struct {
	PanelID     int64  `json:"panel_id"`
	PanelName   string `json:"panel_name"`
	VPNHost     string `json:"vpn_host"`
	InboundID   int64  `json:"inbound_id"`
	InboundName string `json:"inbound_name"`
	Protocol    string `json:"protocol"`
}

func mountCustomerFinance(mux *http.ServeMux, store financeStore, botToken string, clock func() time.Time, panels panelStore, cache *panelReadCache, validator targetValidator) {
	register := func(pattern string, handler func(http.ResponseWriter, *http.Request, int64)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			headers := r.Header.Values("X-Telegram-Init-Data")
			if len(headers) != 1 {
				http.Error(w, "Telegram authorization required", 401)
				return
			}
			id, err := telegramCustomer(headers[0], botToken, clock())
			if err != nil {
				http.Error(w, "Telegram authorization required", 401)
				return
			}
			allowed, gateErr := customerHTTPAllowed(r.Context(), store.shop, id, clock())
			if gateErr != nil {
				http.Error(w, "customer access unavailable", 503)
				return
			}
			if !allowed {
				http.Error(w, "customer service temporarily unavailable", 503)
				return
			}
			handler(w, r, id)
		})
	}
	register("GET /api/customer/wallet", func(w http.ResponseWriter, r *http.Request, id int64) {
		amount, err := walletBalance(r.Context(), store.shop, id)
		if err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, map[string]string{"balance_mmk": strconv.FormatInt(amount, 10)})
	})
	register("GET /api/customer/eligible-targets", func(w http.ResponseWriter, r *http.Request, _ int64) {
		rows, err := store.shop.QueryContext(r.Context(), `SELECT id,name,coalesce(share_host,''),enabled FROM panels WHERE enabled=1 ORDER BY id`)
		if err != nil {
			http.Error(w, "eligible servers unavailable", 503)
			return
		}
		type panelChoice struct {
			id         int64
			name, host string
		}
		choices := []panelChoice{}
		for rows.Next() {
			var item panelChoice
			var enabled bool
			if err := rows.Scan(&item.id, &item.name, &item.host, &enabled); err != nil {
				_ = rows.Close()
				http.Error(w, "eligible servers unavailable", 503)
				return
			}
			if enabled {
				choices = append(choices, item)
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			http.Error(w, "eligible servers unavailable", 503)
			return
		}
		_ = rows.Close()
		result := []customerEligibleTarget{}
		for _, choice := range choices {
			client, err := cache.get(r.Context(), panels, choice.id)
			if err != nil || client.access.Mode != "bearer" {
				continue
			}
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			inbounds, err := client.inbounds(ctx)
			cancel()
			if err != nil {
				continue
			}
			for _, inbound := range inbounds {
				if !inbound.Enabled || (inbound.Protocol != "vless" && inbound.Protocol != "vmess") {
					continue
				}
				var details protocolPanel
				ctx, cancel = context.WithTimeout(r.Context(), 4*time.Second)
				err = client.getInbound(ctx, inbound.ID, &details)
				cancel()
				if err != nil || (details.NodeID != nil && *details.NodeID != 0) {
					continue
				}
				result = append(result, customerEligibleTarget{choice.id, choice.name, choice.host, inbound.ID, inbound.Name, inbound.Protocol})
			}
		}
		customerJSON(w, result)
	})
	register("GET /api/customer/server-groups", func(w http.ResponseWriter, r *http.Request, _ int64) {
		rows, err := store.shop.QueryContext(r.Context(), `SELECT id,display_name,country_code
			FROM server_groups WHERE status='active' ORDER BY priority,stable_id`)
		if err != nil {
			financialResponse(w, err)
			return
		}
		defer rows.Close()
		type groupChoice struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Country string `json:"country_code"`
		}
		groups := []groupChoice{}
		for rows.Next() {
			var group groupChoice
			if err := rows.Scan(&group.ID, &group.Name, &group.Country); err != nil {
				financialResponse(w, err)
				return
			}
			groups = append(groups, group)
		}
		if err := rows.Err(); err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, groups)
	})
	register("POST /api/customer/checkout", func(w http.ResponseWriter, r *http.Request, id int64) {
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		if err := r.ParseForm(); err != nil {
			financialResponse(w, errInvalid)
			return
		}
		plan, pErr := strconv.ParseInt(r.PostForm.Get("plan_id"), 10, 64)
		mmk, mErr := strconv.ParseInt(r.PostForm.Get("price_mmk"), 10, 64)
		if raw := r.PostForm.Get("group_id"); raw != "" {
			group, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || pErr != nil || mErr != nil || r.PostForm.Has("panel_id") || r.PostForm.Has("inbound_id") {
				financialResponse(w, errInvalid)
				return
			}
			order, err := store.checkoutGroup(r.Context(), id, plan, mmk, group, r.PostForm.Get("idempotency_key"), clock())
			if err != nil {
				financialResponse(w, err)
				return
			}
			customerJSON(w, map[string]string{"order_id": strconv.FormatInt(order, 10)})
			return
		}
		panelID, panelErr := strconv.ParseInt(r.PostForm.Get("panel_id"), 10, 64)
		inboundID, inboundErr := strconv.ParseInt(r.PostForm.Get("inbound_id"), 10, 64)
		if pErr != nil || mErr != nil || panelErr != nil || inboundErr != nil || validator == nil || panelID < 1 || inboundID < 1 {
			financialResponse(w, errInvalid)
			return
		}
		validateCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		validateErr := validator.ValidateTarget(validateCtx, panelID, inboundID)
		cancel()
		if validateErr != nil {
			financialResponse(w, errInvalid)
			return
		}
		order, err := store.checkoutTargeted(r.Context(), id, plan, mmk, r.PostForm.Get("idempotency_key"), panelID, inboundID, clock())
		if err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, map[string]string{"order_id": strconv.FormatInt(order, 10)})
	})
	register("GET /api/customer/orders/{id}", func(w http.ResponseWriter, r *http.Request, id int64) {
		order, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || order <= 0 {
			financialResponse(w, errInvalid)
			return
		}
		var name, status string
		var amount int64
		err = store.shop.QueryRowContext(r.Context(), `SELECT plan,status,amount FROM orders WHERE id=? AND user_id=?`, order, id).Scan(&name, &status, &amount)
		if err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, map[string]string{"plan": name, "status": status, "amount_mmk": strconv.FormatInt(amount, 10)})
	})
	register("GET /api/customer/keys/{kind}/{id}", func(w http.ResponseWriter, r *http.Request, id int64) {
		key, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || key <= 0 {
			financialResponse(w, errInvalid)
			return
		}
		query := `SELECT client_info FROM orders WHERE id=? AND user_id=? AND status='completed' AND deleted_at IS NULL AND client_info IS NOT NULL`
		switch r.PathValue("kind") {
		case "order":
		case "free":
			query = `SELECT client_info FROM free_keys WHERE id=? AND user_id=? AND deleted_at IS NULL AND client_info IS NOT NULL`
		default:
			financialResponse(w, errInvalid)
			return
		}
		var data string
		if err := store.shop.QueryRowContext(r.Context(), query, key, id).Scan(&data); err != nil {
			financialResponse(w, err)
			return
		}
		var result struct {
			Subscription string `json:"subscription_url"`
			Config       string `json:"uri"`
		}
		if json.Unmarshal([]byte(data), &result) != nil {
			http.Error(w, "key details unavailable", 503)
			return
		}
		customerJSON(w, result)
	})
}

func customerJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}
