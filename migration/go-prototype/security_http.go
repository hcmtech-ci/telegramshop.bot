package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"time"
)

const sessionCookie = "__Host-admin_session"

var sessionPattern = regexp.MustCompile("^[A-Za-z0-9_-]{43}$")

// securityAPI owns the authentication and account-security routes.
func securityAPI(store securityStore, origin string, trusted map[netip.Addr]bool, clock func() time.Time, notify ...func(context.Context, int64) error) http.Handler {
	mux := http.NewServeMux()
	passwordWork := make(chan struct{}, 1)
	setCookie := func(w http.ResponseWriter, value string, age int) {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: value, Path: "/", MaxAge: age, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	}
	cookie := func(r *http.Request) string {
		c, err := r.Cookie(sessionCookie)
		if err != nil || !sessionPattern.MatchString(c.Value) {
			return ""
		}
		return c.Value
	}
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if !validOrigin(r, origin) || r.ParseForm() != nil {
			http.Error(w, "invalid request", 403)
			return
		}
		select {
		case passwordWork <- struct{}{}:
			defer func() { <-passwordWork }()
		default:
			http.Error(w, "try shortly", 429)
			return
		}
		addr := clientIP(r, trusted)
		ip := ""
		if addr.IsValid() {
			ip = addr.String()
		}
		token, err := store.loginFrom(r.Context(), r.PostForm.Get("username"), r.PostForm.Get("password"), r.PostForm.Get("factor"), ip, clock())
		if errors.Is(err, errThrottled) {
			w.Header().Set("Retry-After", "300")
			http.Error(w, "try shortly", 429)
			return
		}
		if err != nil {
			if errors.Is(err, errInvalid) {
				recipient, auditErr := store.failedVerification(r.Context(), clock())
				if auditErr == nil && recipient != 0 && len(notify) == 1 && notify[0] != nil {
					ctx, cancel := context.WithTimeout(r.Context(), time.Second)
					_ = notify[0](ctx, recipient)
					cancel()
				}
			}
			http.Error(w, "credentials rejected", 401)
			return
		}
		if previous := cookie(r); previous != "" {
			if err := store.revoke(r.Context(), previous); err != nil {
				http.Error(w, "session unavailable", 503)
				return
			}
		}
		setCookie(w, token, 8*60*60)
		w.WriteHeader(http.StatusNoContent)
	})
	protect := func(permission string, restrictedOK bool, handler func(http.ResponseWriter, *http.Request, string, securityActor)) {
		route := permission
		if permission == "owner" {
			route = "owner"
		}
		mux.HandleFunc("GET /api/"+route, func(w http.ResponseWriter, r *http.Request) {
			token := cookie(r)
			if token == "" {
				http.Error(w, "authentication required", 401)
				return
			}
			actor, err := store.session(r.Context(), token, clock())
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					http.Error(w, "authentication required", 401)
				} else {
					http.Error(w, "session unavailable", 503)
				}
				return
			}
			if !restrictedOK && !actor.allows(permission) {
				http.Error(w, "access denied", 403)
				return
			}
			handler(w, r, token, actor)
		})
	}
	for _, perm := range []string{"owner", "customers", "security"} {
		protect(perm, perm == "security", func(w http.ResponseWriter, r *http.Request, token string, actor securityActor) {
			w.Header().Set("Content-Type", "application/json")
			payload := map[string]any{"enrollment_required": actor.Required && !actor.Factor}
			if perm == "security" {
				payload["csrf"] = csrfValue(token)
			}
			_ = json.NewEncoder(w).Encode(payload)
		})
	}
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		token := cookie(r)
		if token == "" {
			http.Error(w, "authentication required", 401)
			return
		}
		if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(token, r.PostForm.Get("csrf")) {
			http.Error(w, "invalid request", 403)
			return
		}
		if _, err := store.session(r.Context(), token, clock()); err != nil {
			http.Error(w, "authentication required", 401)
			return
		}
		if err := store.revoke(r.Context(), token); err != nil {
			http.Error(w, "session unavailable", 503)
			return
		}
		setCookie(w, "", -1)
		w.WriteHeader(http.StatusNoContent)
	})
	securityWrites(mux, store, origin, trusted, clock, passwordWork, cookie, setCookie)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
