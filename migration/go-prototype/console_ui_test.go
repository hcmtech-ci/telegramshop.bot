package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestConsoleCountryFlags(t *testing.T) {
	flags, err := fs.Glob(consoleFiles, "console-ui/flags/??.svg")
	if err != nil || len(flags) != 249 {
		t.Fatalf("embedded flags: %d, %v", len(flags), err)
	}
	mux := http.NewServeMux()
	mountConsoleUI(mux, securityStore{}, time.Now)
	for _, flag := range flags {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/console/flags/"+flag[len("console-ui/flags/"):], nil))
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Fatalf("flag %s: %d", flag, w.Code)
		}
	}
}

func TestConsoleUIFoundation(t *testing.T) {
	mux := http.NewServeMux()
	mountConsoleUI(mux, securityStore{}, time.Now)
	for _, path := range []string{"/console/", "/console/system.css", "/console/console.js", "/console/api.js", "/console/components.js", "/console/hcm-pearl-desktop.jpg", "/console/hcm-pearl-mobile.jpg", "/console/hcm-graphite-desktop.jpg", "/console/hcm-graphite-mobile.jpg"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" {
			t.Fatal(path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/console/session", nil))
	if w.Code != 401 {
		t.Fatal("unauthenticated session", w.Code)
	}
}
