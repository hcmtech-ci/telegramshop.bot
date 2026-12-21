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

func mountCustomerFinance(mux *http.ServeMux, store financeStore, botToken string, clock func() time.Time, panels panelStore, cache *panelReadCache, validator targetValidator, miniAppURL ...string) {
	register := func(pattern string, handler func(http.ResponseWriter, *http.Request, int64)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			headers := r.Header.Values("X-Telegram-Init-Data")
			if len(headers) != 1 {
				http.Error(w, "Telegram authorization required", 401)
				return
			}
			if len(miniAppURL) > 0 && configuredMiniOrigin(miniAppURL[0]) != "" {
				if !validMiniSession(r.Context(), store.shop, headers[0], r.Header.Get("X-Mini-Session"), clock()) {
					http.Error(w, "Telegram session required", 401)
					return
				}
				if r.Method != "GET" && (!validOrigin(r, configuredMiniOrigin(miniAppURL[0])) || !validAutomationCSRF(headers[0], botToken, r.Header.Get("X-CSRF-Token"))) {
					http.Error(w, "invalid request", 403)
					return
				}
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
	register("GET /api/customer/server-groups/{group_id}/plans", func(w http.ResponseWriter, r *http.Request, _ int64) {
		group, err := strconv.ParseInt(r.PathValue("group_id"), 10, 64)
		if err != nil || group < 1 {
			financialResponse(w, errInvalid)
			return
		}
		var active int
		if err := store.shop.QueryRowContext(r.Context(), "SELECT count(*) FROM server_groups WHERE id=? AND status='active'", group).Scan(&active); err != nil {
			financialResponse(w, err)
			return
		}
		if active == 0 {
			http.Error(w, "server group unavailable", http.StatusNotFound)
			return
		}
		rows, err := store.shop.QueryContext(r.Context(), `SELECT gp.id,gp.group_id,g.display_name,gp.code,gp.name,gp.quota_gb,gp.validity_days,gp.price_mmk,gp.device_limit,gp.unlimited_data,gp.unlimited_validity
			FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id
			WHERE gp.group_id=? AND gp.active=1 AND g.status='active' ORDER BY gp.code,gp.id`, group)
		if err != nil {
			financialResponse(w, err)
			return
		}
		defer rows.Close()
		type offer struct {
			unlimitedTerms
			ID           int64  `json:"id"`
			GroupID      int64  `json:"group_id"`
			GroupName    string `json:"group_name"`
			Code         string `json:"code"`
			Name         string `json:"name"`
			QuotaGB      string `json:"quota_gb"`
			ValidityDays int64  `json:"validity_days"`
			PriceMMK     int64  `json:"price_mmk"`
			DeviceLimit  int64  `json:"device_limit"`
		}
		items := []offer{}
		for rows.Next() {
			var item offer
			if err := rows.Scan(&item.ID, &item.GroupID, &item.GroupName, &item.Code, &item.Name, &item.QuotaGB, &item.ValidityDays, &item.PriceMMK, &item.DeviceLimit, &item.UnlimitedData, &item.UnlimitedValidity); err != nil {
				financialResponse(w, err)
				return
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, items)
	})
	register("GET /api/customer/keys/{kind}/{id}/renewal-plans", func(w http.ResponseWriter, r *http.Request, customer int64) {
		kind := r.PathValue("kind")
		keyID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || keyID < 1 {
			financialResponse(w, errInvalid)
			return
		}
		group, err := customerKeyGroupID(r.Context(), store.shop, customer, kind, keyID)
		if err != nil {
			financialResponse(w, err)
			return
		}
		rows, err := store.shop.QueryContext(r.Context(), `SELECT id,group_id,name,quota_gb,validity_days,price_mmk,device_limit,unlimited_data,unlimited_validity
			FROM group_plans WHERE group_id=? AND active=1 ORDER BY code,id`, group)
		if err != nil {
			financialResponse(w, err)
			return
		}
		defer rows.Close()
		type renewalOffer struct {
			unlimitedTerms
			ID           int64  `json:"id"`
			GroupID      int64  `json:"group_id"`
			Name         string `json:"name"`
			QuotaGB      string `json:"quota_gb"`
			ValidityDays int64  `json:"validity_days"`
			PriceMMK     int64  `json:"price_mmk"`
			DeviceLimit  int64  `json:"device_limit"`
		}
		offers := []renewalOffer{}
		for rows.Next() {
			var offer renewalOffer
			if err := rows.Scan(&offer.ID, &offer.GroupID, &offer.Name, &offer.QuotaGB, &offer.ValidityDays, &offer.PriceMMK, &offer.DeviceLimit, &offer.UnlimitedData, &offer.UnlimitedValidity); err != nil {
				financialResponse(w, err)
				return
			}
			offers = append(offers, offer)
		}
		if err := rows.Err(); err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, offers)
	})
	register("POST /api/customer/keys/{kind}/{id}/renewals", func(w http.ResponseWriter, r *http.Request, customer int64) {
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		if err := r.ParseForm(); err != nil {
			financialResponse(w, errInvalid)
			return
		}
		kind := r.PathValue("kind")
		keyID, idErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
		offerID, offerErr := strconv.ParseInt(r.PostForm.Get("group_plan_id"), 10, 64)
		quote, quoteErr := strconv.ParseInt(r.PostForm.Get("quoted_price_mmk"), 10, 64)
		if idErr != nil || offerErr != nil || quoteErr != nil || keyID < 1 || offerID < 1 || quote < 1 {
			financialResponse(w, errInvalid)
			return
		}
		renewalID, created, err := requestGroupPlanRenewalRecord(r.Context(), store.shop, customer, kind, keyID, offerID, quote, clock())
		if err != nil {
			financialResponse(w, err)
			return
		}
		if created {
			bot := goTelegramBot{shop: store.shop, admin: store.security, now: clock}
			message := bot.template(r.Context(), "admin_renewal_notice", "Renewal တောင်းဆိုမှု #{renewal_id} · Customer {customer_id} · Key {kind} #{key_id}", map[string]string{"renewal_id": strconv.FormatInt(renewalID, 10), "customer_id": strconv.FormatInt(customer, 10), "kind": kind, "key_id": strconv.FormatInt(keyID, 10)})
			_ = bot.notifyAdmins(r.Context(), "renewals", message)
		}
		customerJSON(w, map[string]string{"renewal_id": strconv.FormatInt(renewalID, 10), "status": "pending"})
	})
	register("POST /api/customer/checkout", func(w http.ResponseWriter, r *http.Request, id int64) {
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		if err := r.ParseForm(); err != nil {
			financialResponse(w, errInvalid)
			return
		}
		if rawOffer := r.PostForm.Get("group_plan_id"); rawOffer != "" {
			offerID, offerErr := strconv.ParseInt(rawOffer, 10, 64)
			group, groupErr := strconv.ParseInt(r.PostForm.Get("group_id"), 10, 64)
			if offerErr != nil || groupErr != nil || offerID < 1 || group < 1 || r.PostForm.Has("panel_id") || r.PostForm.Has("inbound_id") {
				financialResponse(w, errInvalid)
				return
			}
			rawQuote := r.PostForm.Get("quoted_price_mmk")
			quote, quoteErr := strconv.ParseInt(rawQuote, 10, 64)
			if quoteErr != nil || quote < 1 {
				financialResponse(w, errInvalid)
				return
			}
			order, err := store.checkoutGroupPlan(r.Context(), id, offerID, group, quote, r.PostForm.Get("idempotency_key"), clock())
			if err != nil {
				financialResponse(w, err)
				return
			}
			customerJSON(w, map[string]string{"order_id": strconv.FormatInt(order, 10)})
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
		result := map[string]any{"plan": name, "status": status, "amount_mmk": strconv.FormatInt(amount, 10)}
		if status == "completed" {
			var group, days, devices int64
			var groupName, country, quota, raw string
			err := store.shop.QueryRowContext(r.Context(), `SELECT coalesce(o.server_group_id,0),coalesce(g.display_name,''),coalesce(g.country_code,''),coalesce(o.quota_gb,''),coalesce(o.validity_days,0),coalesce(o.device_limit,0),coalesce(o.client_info,'')
			 FROM orders o LEFT JOIN server_groups g ON g.id=o.server_group_id WHERE o.id=? AND o.user_id=? AND o.deleted_at IS NULL`, order, id).Scan(&group, &groupName, &country, &quota, &days, &devices, &raw)
			var client issuedClient
			modes, modeErr := readUnlimitedTerms(r.Context(), store.shop, "orders", order)
			if err != nil || modeErr != nil || json.Unmarshal([]byte(raw), &client) != nil || client.ID == "" {
				http.Error(w, "verified order details unavailable", 503)
				return
			}
			result["group_name"], result["country_code"] = groupName, country
			result["quota_gb"], result["validity_days"], result["device_limit"] = quota, days, devices
			result["unlimited_data"], result["unlimited_validity"], result["expiry_ms"] = modes.UnlimitedData, modes.UnlimitedValidity, client.ExpiryMS
		}
		customerJSON(w, result)
	})
	register("GET /api/customer/keys/{kind}/{id}", func(w http.ResponseWriter, r *http.Request, id int64) {
		key, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || key <= 0 {
			financialResponse(w, errInvalid)
			return
		}
		query := `SELECT client_info,coalesce(panel_id,0),coalesce(inbound_id,0) FROM orders WHERE id=? AND user_id=? AND status='completed' AND deleted_at IS NULL AND client_info IS NOT NULL`
		switch r.PathValue("kind") {
		case "order":
		case "free":
			query = `SELECT client_info,coalesce(panel_id,0),coalesce(inbound_id,0) FROM free_keys WHERE id=? AND user_id=? AND deleted_at IS NULL AND client_info IS NOT NULL`
		default:
			financialResponse(w, errInvalid)
			return
		}
		var data string
		var panel, inbound int64
		if err := store.shop.QueryRowContext(r.Context(), query, key, id).Scan(&data, &panel, &inbound); err != nil {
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
		if cache != nil {
			var saved issuedClient
			if json.Unmarshal([]byte(data), &saved) != nil {
				result.Subscription = ""
			} else {
				result.Subscription = resolveXUISubscription(r.Context(), panels, cache, panel, inbound, saved)
			}
		}
		if r.URL.Query().Get("preview") == "1" {
			preview := func(value string) map[string]any {
				if value == "" || len(value) > 2048 || strings.ContainsAny(value, "\r\n\x00") {
					return map[string]any{"available": false}
				}
				return map[string]any{"available": true, "preview": credentialPreview(value)}
			}
			w.Header().Set("Cache-Control", "no-store")
			customerJSON(w, map[string]any{"direct": preview(result.Config), "subscription": preview(result.Subscription)})
			return
		}
		customerJSON(w, result)
	})
	publicMiniURL := ""
	if len(miniAppURL) > 0 && miniAppURL[0] != "" {
		if parsed, err := url.Parse(miniAppURL[0]); err == nil && parsed.Scheme == "https" && parsed.Host != "" {
			publicMiniURL = parsed.Scheme + "://" + parsed.Host
		}
	}
	mountAutomationCustomer(mux, store.shop, botToken, clock, publicMiniURL, true)
}

func customerJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}
