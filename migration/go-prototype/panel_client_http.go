package main

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func mountPanelClientRoutes(register func(string, http.HandlerFunc), security securityStore, store panelStore, cache *panelReadCache, clock func() time.Time) {
	mountPanelCredentials(register, security, store, cache, clock)
	// The console catalog returns a bounded, redacted projection. Ownership is
	// established by the stored UUID and location, never by a display name.
	register("GET /api/panels/{id}/inbounds/{inbound}/client-catalog", func(w http.ResponseWriter, r *http.Request) {
		cookie, _ := r.Cookie(sessionCookie)
		actor, err := security.session(r.Context(), cookie.Value, clock())
		if err != nil || !actor.allows("keys") || !actor.allows("panels") {
			http.Error(w, "permission denied", http.StatusForbidden)
			return
		}
		panel, a := strconv.ParseInt(r.PathValue("id"), 10, 64)
		inbound, b := strconv.ParseInt(r.PathValue("inbound"), 10, 64)
		offset := 0
		if raw := r.URL.Query().Get("offset"); raw != "" {
			offset, err = strconv.Atoi(raw)
			if err != nil || offset < 0 || offset > 1000000 {
				clientError(w, errInvalid)
				return
			}
		}
		search := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("search")))
		state := r.URL.Query().Get("status")
		if a != nil || b != nil || panel < 1 || inbound < 1 || len(search) > 128 || (state != "" && state != "active" && state != "expired" && state != "disabled" && state != "unknown") {
			clientError(w, errInvalid)
			return
		}
		client, err := cache.get(r.Context(), store, panel)
		if err != nil {
			clientError(w, err)
			return
		}
		rows, observed, err := client.inboundsSnapshot(r.Context())
		if err != nil {
			clientError(w, err)
			return
		}
		for _, row := range rows {
			if row.ID != inbound {
				continue
			}
			if row.TotalClients == nil {
				clientError(w, errPanelProtocol)
				return
			}
			summary := map[string]int{"total": len(row.clients), "online": 0, "offline": 0, "unknown": 0}
			for _, item := range row.clients {
				switch item.Online {
				case "online", "offline":
					summary[item.Online]++
				default:
					summary["unknown"]++
				}
			}
			result, matched := []map[string]any{}, 0
			for _, item := range row.clients {
				status := catalogClientStatus(item)
				if !strings.Contains(strings.ToLower(item.Name), search) || (state != "" && state != status) {
					continue
				}
				matched++
				if matched <= offset || len(result) >= 50 {
					continue
				}
				entry := map[string]any{"name": item.Name, "status": status, "used_bytes": item.UsedBytes, "quota_bytes": item.QuotaBytes,
					"remaining_bytes": item.RemainingBytes, "expiry_ms": item.ExpiryMS, "remaining_days": item.RemainingDays,
					"unlimited_quota": item.UnlimitedQuota, "unlimited_validity": item.UnlimitedValidity, "device_limit": item.DeviceLimit, "online": item.Online, "ownership": "unknown"}
				// Ambiguous or missing identities do not establish ownership.
				if item.ID != "" && item.Name != "" {
					owners, e := store.db.QueryContext(r.Context(), `SELECT user_id FROM (
					 SELECT user_id,client_info FROM orders WHERE panel_id=? AND inbound_id=? AND deleted_at IS NULL AND status='completed'
					 UNION ALL SELECT user_id,client_info FROM free_keys WHERE panel_id=? AND inbound_id=? AND deleted_at IS NULL
					) WHERE json_valid(client_info) AND json_extract(CASE WHEN json_valid(client_info) THEN client_info ELSE '{}' END,'$.uuid')=?
					 AND lower(json_extract(CASE WHEN json_valid(client_info) THEN client_info ELSE '{}' END,'$.email'))=lower(?) LIMIT 2`, panel, inbound, panel, inbound, item.ID, item.Name)
					if e != nil {
						http.Error(w, "ownership unavailable", 503)
						return
					}
					var ids []int64
					for owners.Next() {
						var id sql.NullInt64
						if owners.Scan(&id) != nil {
							owners.Close()
							http.Error(w, "ownership unavailable", 503)
							return
						}
						if id.Valid {
							ids = append(ids, id.Int64)
						}
					}
					e = owners.Err()
					owners.Close()
					if e != nil {
						http.Error(w, "ownership unavailable", 503)
						return
					}
					if len(ids) == 1 {
						entry["ownership"] = "managed"
						if actor.allows("customers") {
							var name sql.NullString
							if e := store.db.QueryRowContext(r.Context(), "SELECT name FROM users WHERE id=?", ids[0]).Scan(&name); e == nil {
								entry["customer_id"], entry["customer_name"] = ids[0], name.String
							}
						}
					} else if len(ids) == 0 {
						entry["ownership"] = "unmanaged"
					}
				}
				result = append(result, entry)
			}
			customerJSON(w, map[string]any{"panel_id": panel, "inbound_id": inbound, "offset": offset, "matched": matched, "summary": summary, "clients": result, "observed_at": observed.UTC()})
			return
		}
		clientError(w, sql.ErrNoRows)
	})
	register("GET /api/panels/{id}/clients/{email}", func(w http.ResponseWriter, r *http.Request) {
		if !panelClientAuthorized(w, r, security, clock()) {
			return
		}
		panelID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || panelID < 1 || !validXUIEmail(r.PathValue("email")) {
			clientError(w, errInvalid)
			return
		}
		client, err := cache.get(r.Context(), store, panelID)
		if err != nil {
			clientError(w, err)
			return
		}
		detail, err := client.readClient(r.Context(), r.PathValue("email"))
		if err != nil {
			clientError(w, err)
			return
		}
		customerJSON(w, map[string]any{
			"panel_id": panelID, "uuid": detail.ID, "email": detail.Email, "subscription_id": detail.SubID,
			"protocol": detail.Protocol, "inbound_ids": detail.InboundIDs, "quota_bytes": detail.Quota,
			"expiry_ms": detail.Expiry, "device_limit": detail.DeviceLimit, "enabled": detail.Enabled,
			"used_bytes": detail.Up + detail.Down, "upload_bytes": detail.Up, "download_bytes": detail.Down,
			"revision": detail.revision(panelID),
		})
	})

	register("POST /api/panels/{id}/clients/{email}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if !panelClientAuthorized(w, r, security, clock()) {
			return
		}
		panelID, parseErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
		email, action := r.PathValue("email"), r.PathValue("action")
		if parseErr != nil || panelID < 1 || !validXUIEmail(email) || (action != "edit" && action != "enable" && action != "disable" && action != "delete") {
			clientError(w, errInvalid)
			return
		}
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || !sessionPattern.MatchString(cookie.Value) {
			http.Error(w, "authentication required", 401)
			return
		}
		if verified, err := security.recentVerification(r.Context(), cookie.Value, clock()); err != nil || !verified {
			http.Error(w, "recent password verification required", 403)
			return
		}
		unlock := lockPanelClient(panelID, email)
		defer unlock()
		client, err := cache.get(r.Context(), store, panelID)
		if err != nil {
			clientError(w, err)
			return
		}
		before, err := client.readClient(r.Context(), email)
		if err != nil {
			clientError(w, err)
			return
		}
		inboundID, err := strconv.ParseInt(r.PostForm.Get("inbound_id"), 10, 64)
		if err != nil || len(before.InboundIDs) != 1 || before.InboundIDs[0] != inboundID {
			clientError(w, errInvalid)
			return
		}
		revision := clientRevision(r.PostForm.Get("revision"))
		if revision == "" || revision != before.revision(panelID) {
			clientError(w, errConflict)
			return
		}
		if action == "delete" {
			if r.PostForm.Get("confirm") != "DELETE "+email {
				clientError(w, errInvalid)
				return
			}
			if err := clientDependency(r.Context(), store.db, before, panelID, inboundID); err != nil {
				clientError(w, err)
				return
			}
			if err := managedClientDependency(r.Context(), store.db, before, panelID, inboundID); err != nil {
				clientError(w, err)
				return
			}
		}
		if err := clientAudit(r.Context(), security, store.db, panelID, cookie.Value, email, action+"_requested", clock().Unix()); err != nil {
			clientError(w, err)
			return
		}
		var operationErr error
		if action == "delete" {
			operationErr = client.deleteClient(r.Context(), before, inboundID)
		} else {
			quota, expiry, devices, enabled := before.Quota, before.Expiry, before.DeviceLimit, before.Enabled
			switch action {
			case "edit":
				if raw := r.PostForm.Get("quota_gb"); raw != "0" {
					quota, operationErr = quotaFromGB(strings.TrimSpace(raw))
				} else {
					quota = 0
				}
				if operationErr == nil {
					expiry, operationErr = strconv.ParseInt(r.PostForm.Get("expiry_ms"), 10, 64)
				}
				if operationErr == nil {
					devices, operationErr = strconv.ParseInt(r.PostForm.Get("device_limit"), 10, 64)
				}
				if operationErr == nil && (expiry < 0 || expiry > maximumExpiryMS || devices < 0 || devices > 10000) {
					operationErr = errInvalid
				}
			case "enable":
				enabled = true
			case "disable":
				enabled = false
			}
			if operationErr == nil {
				if err := emergencyGuard(r.Context(), store.db, panelID); err != nil {
					financialResponse(w, err)
					return
				}
				operationErr = client.updateClient(r.Context(), before, inboundID, quota, expiry, devices, enabled)
			}
		}
		client.readMu.Lock()
		client.readAt, client.readRows, client.readOnline = time.Time{}, nil, nil
		client.readMu.Unlock()
		result := action
		if operationErr != nil {
			result = "unknown"
		}
		if err := clientAudit(r.Context(), security, store.db, panelID, cookie.Value, email, result, clock().Unix()); err != nil && operationErr == nil {
			operationErr = err
		}
		if operationErr != nil {
			clientError(w, operationErr)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func panelClientAuthorized(w http.ResponseWriter, r *http.Request, security securityStore, now time.Time) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || !sessionPattern.MatchString(cookie.Value) {
		http.Error(w, "authentication required", 401)
		return false
	}
	actor, err := security.session(r.Context(), cookie.Value, now)
	if err != nil || !actor.allows("panels") || !actor.allows("keys") {
		http.Error(w, "permission denied", 403)
		return false
	}
	return true
}

func catalogClientStatus(c panelClient) string {
	if c.Enabled == nil {
		return "unknown"
	}
	if !*c.Enabled {
		return "disabled"
	}
	if c.Expired != nil && *c.Expired {
		return "expired"
	}
	if c.Expired != nil || c.UnlimitedValidity != nil && *c.UnlimitedValidity {
		return "active"
	}
	return "unknown"
}
