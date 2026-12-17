package main

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func mountPanelClientRoutes(register func(string, http.HandlerFunc), security securityStore, store panelStore, cache *panelReadCache, clock func() time.Time) {
	register("GET /api/panels/{id}/clients/{email}", func(w http.ResponseWriter, r *http.Request) {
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
