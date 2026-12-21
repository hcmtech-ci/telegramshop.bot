package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"time"
)

//go:embed console-ui/*
var consoleFiles embed.FS

func mountConsoleUI(mux *http.ServeMux, store securityStore, clock func() time.Time) {
	assets, _ := fs.Sub(consoleFiles, "console-ui")
	files := http.FileServer(http.FS(assets))
	mux.HandleFunc("GET /console/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		http.StripPrefix("/console/", files).ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /api/console/session", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, e := r.Cookie(sessionCookie)
		if e != nil || !sessionPattern.MatchString(cookie.Value) {
			http.Error(w, "authentication required", 401)
			return
		}
		actor, e := store.session(r.Context(), cookie.Value, clock())
		if e != nil {
			http.Error(w, "authentication required", 401)
			return
		}
		permissions := map[string]bool{}
		for _, p := range []string{"customers", "keys", "renewals", "panels", "plans", "payments", "wallet", "monitoring", "owner", "security", "support", "templates", "broadcast", "manual_keys", "kbzpay"} {
			permissions[p] = actor.allows(p)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"role": actor.Role, "permissions": permissions, "csrf": csrfValue(cookie.Value), "profiles": []string{"Lightweight", "Standard", "Advanced", "Custom"}})
	})
}
