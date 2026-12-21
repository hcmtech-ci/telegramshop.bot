package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

func mountPanelCredentials(register func(string, http.HandlerFunc), security securityStore, panels panelStore, cache *panelReadCache, clock func() time.Time) {
	register("POST /api/panels/{id}/clients/{email}/credentials", func(w http.ResponseWriter, r *http.Request) {
		if !panelClientAuthorized(w, r, security, clock()) {
			return
		}
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			http.Error(w, "authentication required", 401)
			return
		}
		panel, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		inbound, e := strconv.ParseInt(r.PostForm.Get("inbound_id"), 10, 64)
		email, kind, format := r.PathValue("email"), r.PostForm.Get("kind"), r.PostForm.Get("format")
		if err != nil || e != nil || panel < 1 || inbound < 1 || !validXUIEmail(email) || (kind != "direct" && kind != "subscription") || (format != "status" && format != "copy" && format != "qr") {
			http.Error(w, "invalid request", 400)
			return
		}
		if format != "status" {
			if verified, err := security.recentVerification(r.Context(), cookie.Value, clock()); err != nil || !verified {
				http.Error(w, "recent password verification required", 403)
				return
			}
		}
		unavailable := func() {
			if format == "status" {
				customerJSON(w, map[string]bool{"available": false})
			} else {
				http.Error(w, "credential unavailable", 404)
			}
		}
		client, err := cache.get(r.Context(), panels, panel)
		if err != nil {
			unavailable()
			return
		}
		current, err := client.readClient(r.Context(), email)
		if err != nil || !current.Enabled || len(current.InboundIDs) != 1 || current.InboundIDs[0] != inbound {
			unavailable()
			return
		}
		record, err := readPanel(r.Context(), panels.db, panel)
		if err != nil {
			unavailable()
			return
		}
		status, links, err := client.callWithHost(r.Context(), http.MethodGet, "/panel/api/clients/links/"+email, nil, "", record.VPNHost)
		var candidates []string
		if err != nil || status != 200 || !links.Success || json.Unmarshal(links.Object, &candidates) != nil || len(candidates) != 1 || !validXUIConnectionURI(candidates[0], current.Protocol, record.VPNHost, current.ID) {
			unavailable()
			return
		}
		value := candidates[0]
		if kind == "subscription" {
			value = probeXUISubscription(r.Context(), client, panel, issuedClient{ID: current.ID, Email: current.Email, SubID: current.SubID, URI: value})
		}
		if format == "status" {
			available := value != "" && len(value) <= 2048 && !strings.ContainsAny(value, "\r\n\x00")
			response := map[string]any{"available": available}
			if available {
				response["preview"] = credentialPreview(value)
			}
			customerJSON(w, response)
			return
		}
		if value == "" || len(value) > 2048 || strings.ContainsAny(value, "\r\n\x00") {
			unavailable()
			return
		}
		var qr []byte
		if format == "qr" {
			qr, err = qrcode.Encode(value, qrcode.Medium, 256)
			if err != nil {
				http.Error(w, "QR unavailable", 503)
				return
			}
		}
		if err = clientAudit(r.Context(), security, panels.db, panel, cookie.Value, email, "credential_"+kind+"_"+format, clock().Unix()); err != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		if format == "qr" {
			customerJSON(w, map[string]string{"qr": base64.StdEncoding.EncodeToString(qr)})
			return
		}
		customerJSON(w, map[string]string{"value": value})
	})
}
