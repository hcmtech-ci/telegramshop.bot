package main

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed mini-ui/*
var miniFiles embed.FS

func mountMiniUI(mux *http.ServeMux) {
	assets, _ := fs.Sub(miniFiles, "mini-ui")
	files := http.FileServer(http.FS(assets))
	flags, _ := fs.Sub(consoleFiles, "console-ui/flags")
	mux.Handle("GET /mini/flags/", http.StripPrefix("/mini/flags/", http.FileServer(http.FS(flags))))
	mux.HandleFunc("GET /mini", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/mini/", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("GET /mini/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' https://telegram.org; style-src 'self'; img-src 'self' blob: data:; connect-src 'self'; frame-ancestors https://*.telegram.org; base-uri 'none'; form-action 'self'; object-src 'none'")
		http.StripPrefix("/mini/", files).ServeHTTP(w, r)
	})
}
