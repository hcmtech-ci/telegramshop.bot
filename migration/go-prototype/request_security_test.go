package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestRequestSecurityPrimitives(t *testing.T) {
	r := httptest.NewRequest("POST", "https://admin.example.test/test", nil)
	r.RemoteAddr = "127.0.0.1:4321"
	r.Header.Set("Origin", "https://admin.example.test")
	r.Header.Set("X-Forwarded-For", "192.0.2.7")
	if !validOrigin(r, "https://admin.example.test") || validOrigin(r, "https://elsewhere.example.test") {
		t.Fatal("origin check")
	}
	r.Header.Add("Origin", "https://elsewhere.example.test")
	if validOrigin(r, "https://admin.example.test") {
		t.Fatal("duplicate Origin accepted")
	}
	localhost := netip.MustParseAddr("127.0.0.1")
	if clientIP(r, nil) != localhost {
		t.Fatal("untrusted forwarding accepted")
	}
	if got := clientIP(r, map[netip.Addr]bool{localhost: true}); got.String() != "192.0.2.7" {
		t.Fatal("trusted forwarding ignored")
	}
	r.Header.Add("X-Forwarded-For", "192.0.2.8")
	if clientIP(r, map[netip.Addr]bool{localhost: true}) != localhost {
		t.Fatal("duplicate forwarding accepted")
	}
	mac := hmac.New(sha256.New, []byte("sample-session"))
	mac.Write([]byte("shop-settings-write-v1"))
	token := hex.EncodeToString(mac.Sum(nil))
	if !validCSRF("sample-session", token) || validCSRF("different-session", token) {
		t.Fatal("session-bound CSRF check")
	}
}
