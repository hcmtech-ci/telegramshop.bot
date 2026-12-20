package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

// Credentials are read from the verified completed order, never from a new
// remote client. Access requires recent verification and an audit record.
func mountManualCredential(mux *http.ServeMux, store financeStore, clock func() time.Time,
	authorize func(http.ResponseWriter, *http.Request, string, bool) (string, bool), provision provisionRemote) {
	mux.HandleFunc("POST /api/finance/manual-issues/{id}/credential", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := authorize(w, r, "keys", true)
		if !ok {
			return
		}
		actor, _, err := store.financialActor(r.Context(), token, "customers", clock())
		if err != nil {
			http.Error(w, "permission denied", 403)
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		kind, format := r.PostForm.Get("kind"), r.PostForm.Get("format")
		if err != nil || id < 1 || (kind != "direct" && kind != "subscription") || (format != "copy" && format != "qr" && format != "status") {
			http.Error(w, "invalid request", 400)
			return
		}
		var raw, clientID, email, subID, quota string
		var expiry, devices, panel, inbound, order int64
		err = store.shop.QueryRowContext(r.Context(), "SELECT o.id,coalesce(o.client_info,''),p.client_id,p.client_email,p.subscription_id,coalesce(o.quota_gb,''),coalesce(p.target_expiry_ms,0),coalesce(o.device_limit,0),coalesce(o.panel_id,0),coalesce(o.inbound_id,0) FROM manual_key_issues m JOIN orders o ON o.id=m.order_id JOIN go_provisioning_operations p ON p.order_id=o.id WHERE m.id=? AND m.status='issued' AND o.status='completed' AND p.state='completed' AND o.deleted_at IS NULL", id).Scan(&order, &raw, &clientID, &email, &subID, &quota, &expiry, &devices, &panel, &inbound)
		var saved issuedClient
		if err != nil || json.Unmarshal([]byte(raw), &saved) != nil || saved.ID == "" || saved.ID != clientID || saved.Email != email || saved.SubID != subID {
			http.Error(w, "verified credential unavailable", 404)
			return
		}
		modes, modeErr := readUnlimitedTerms(r.Context(), store.shop, "orders", order)
		expected, _, quotaErr := termValues(quota, 1, unlimitedTerms{UnlimitedData: modes.UnlimitedData})
		if modeErr != nil || quotaErr != nil || saved.QuotaBytes != expected || (expiry <= 0 && !modes.UnlimitedValidity) || (modes.UnlimitedValidity && expiry != 0) || saved.ExpiryMS != expiry || devices <= 0 || saved.DeviceLimit != devices {
			http.Error(w, "verified terms unavailable", 404)
			return
		}
		value := saved.URI
		if kind == "subscription" {
			value = saved.SubscriptionURL
			if p, ok := provision.(xuiProvision); ok {
				value = resolveXUISubscription(r.Context(), p.panels, p.clients, panel, inbound, saved)
			}
			u, e := url.Parse(value)
			if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
				value = ""
			}
		}
		if format == "status" {
			available := len(value) > 0 && len(value) <= 2048 && !strings.ContainsAny(value, string([]byte{13, 10, 0}))
			response := map[string]any{"available": available}
			if available {
				response["preview"] = credentialPreview(value)
			}
			customerJSON(w, response)
			return
		}
		if len(value) == 0 || len(value) > 2048 || strings.ContainsAny(value, string([]byte{13, 10, 0})) {
			http.Error(w, "credential unavailable", 404)
			return
		}
		var png []byte
		if format == "qr" {
			png, err = qrcode.Encode(value, qrcode.Medium, 256)
			if err != nil {
				http.Error(w, "QR unavailable", 503)
				return
			}
		}
		err = financeTransaction(r.Context(), store.shop, func(c *sql.Conn) error {
			return addManualIssueAudit(r.Context(), c, store.security, id, actor, "credential_"+kind+"_"+format, clock().UTC().Format(time.RFC3339Nano))
		})
		if err != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		if format == "qr" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
			return
		}
		customerJSON(w, map[string]string{"value": value})
	})
}
