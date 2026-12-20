package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

func securityWrites(mux *http.ServeMux, store securityStore, origin string, trusted map[netip.Addr]bool,
	clock func() time.Time, work chan struct{}, cookie func(*http.Request) string, setCookie func(http.ResponseWriter, string, int)) {
	mux.HandleFunc("GET /api/security/qr", func(w http.ResponseWriter, r *http.Request) {
		token, now := cookie(r), clock()
		a, err := readFactorSession(r.Context(), store.db, token, now)
		if err != nil || token == "" || a.Encrypted != "" {
			http.NotFound(w, r)
			return
		}
		var encrypted string
		err = store.db.QueryRowContext(r.Context(), "SELECT secret_enc FROM factor_enrollments WHERE token_hash=? AND expires_at>?", hashText(token), now.Unix()).Scan(&encrypted)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		secret, err := openFernet(store.key, encrypted, 4096)
		if err != nil {
			http.Error(w, "enrollment unavailable", 503)
			return
		}
		uri := "otpauth://totp/HCM%20Manager:" + url.PathEscape(a.Username) + "?" +
			(url.Values{"issuer": {"HCM Manager"}, "secret": {string(secret)}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}).Encode()
		png, err := qrcode.Encode(uri, qrcode.Medium, 256)
		if err != nil {
			http.Error(w, "enrollment unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	write := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		token := cookie(r)
		if token == "" {
			http.Error(w, "authentication required", 401)
			return "", false
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(token, r.PostForm.Get("csrf")) {
			http.Error(w, "invalid request", 403)
			return "", false
		}
		return token, true
	}
	mux.HandleFunc("POST /api/security/{operation}", func(w http.ResponseWriter, r *http.Request) {
		token, ok := write(w, r)
		if !ok {
			return
		}
		op := r.PathValue("operation")
		switch op {
		case "enroll", "confirm", "reauthenticate", "disable", "regenerate":
		default:
			http.NotFound(w, r)
			return
		}
		select {
		case work <- struct{}{}:
			defer func() { <-work }()
		default:
			http.Error(w, "try shortly", 429)
			return
		}
		ip := ""
		if addr := clientIP(r, trusted); addr.IsValid() {
			ip = addr.String()
		}
		result, err := store.factorChange(r.Context(), token, op, r.PostForm.Get("password"), r.PostForm.Get("factor"), ip, clock())
		if errors.Is(err, errThrottled) {
			w.Header().Set("Retry-After", "300")
			http.Error(w, "try shortly", 429)
			return
		}
		if err != nil {
			http.Error(w, "verification failed", 403)
			return
		}
		if result.Token != "" {
			setCookie(w, result.Token, 8*60*60)
		}
		payload := map[string]any{}
		if result.Secret != "" {
			payload["secret"] = result.Secret
		}
		if len(result.Codes) > 0 {
			payload["codes"] = result.Codes
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	})
	mux.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		sessions, err := store.sessionList(r.Context(), cookie(r), clock())
		if err != nil {
			http.Error(w, "session unavailable", 403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sessions)
	})
	mux.HandleFunc("POST /api/sessions/{action}", func(w http.ResponseWriter, r *http.Request) {
		token, ok := write(w, r)
		if !ok {
			return
		}
		var err error
		switch r.PathValue("action") {
		case "revoke-others":
			err = store.revokeOtherSessions(r.Context(), token, clock())
		case "revoke":
			err = store.revokeSelectedSessions(r.Context(), token, r.PostForm.Get("session"), clock())
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "session unavailable", 403)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/owner/{operation}", func(w http.ResponseWriter, r *http.Request) {
		token, ok := write(w, r)
		if !ok {
			return
		}
		var value any
		var target int64
		op := r.PathValue("operation")
		switch op {
		case "policy":
			field := r.PostForm.Get("required")
			if field != "0" && field != "1" {
				http.Error(w, "invalid policy", 400)
				return
			}
			value = field == "1"
		case "telegram", "deactivate", "permissions":
			var err error
			target, err = strconv.ParseInt(r.PostForm.Get("account"), 10, 64)
			if err != nil || target <= 0 {
				http.Error(w, "invalid account", 400)
				return
			}
			raw := strings.TrimSpace(r.PostForm.Get("telegram_id"))
			if op == "telegram" && raw != "" {
				id, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || id <= 0 {
					http.Error(w, "invalid Telegram ID", 400)
					return
				}
				value = id
			}
			if op == "permissions" {
				value = r.PostForm["permission"]
			}
		default:
			http.NotFound(w, r)
			return
		}
		if err := store.adminChange(r.Context(), token, op, target, value, clock()); err != nil {
			http.Error(w, "operation denied", 403)
			return
		}
		w.WriteHeader(204)
	})
}
