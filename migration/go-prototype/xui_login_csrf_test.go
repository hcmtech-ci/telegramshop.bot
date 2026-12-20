package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestXUILoginCSRF(t *testing.T) {
	for _, valid := range []bool{true, false} {
		t.Run(fmt.Sprint(valid), func(t *testing.T) {
			loginCalls := 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/csrf-token":
					http.SetCookie(w, &http.Cookie{Name: "prelogin", Value: "fixture", Path: "/", Secure: true})
					if valid {
						fmt.Fprint(w, `{"success":true,"obj":"fixture-token"}`)
					} else {
						fmt.Fprint(w, `{"success":false}`)
					}
				case "/login":
					loginCalls++
					_, err := r.Cookie("prelogin")
					if err != nil || r.Header.Get("X-CSRF-Token") != "fixture-token" {
						http.Error(w, "forbidden", http.StatusForbidden)
						return
					}
					fmt.Fprint(w, `{"success":true}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client, err := xuiWithTransport(panelAccess{URL: server.URL, Mode: "session", Username: "fixture", Password: "fixture"}, server.Client().Transport)
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.authenticate(context.Background(), 0)
			if valid && (err != nil || loginCalls != 1) {
				t.Fatal("valid token login failed", err)
			}
			if !valid && (err == nil || loginCalls != 0) {
				t.Fatal("invalid token must prevent login")
			}
		})
	}
}
