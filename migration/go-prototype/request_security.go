package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
)

func validOrigin(r *http.Request, origin string) bool {
	values := r.Header.Values("Origin")
	return origin != "" && len(values) == 1 && values[0] == origin
}
func validCSRF(session, supplied string) bool {
	if session == "" || len(supplied) != 64 {
		return false
	}
	return hmac.Equal([]byte(supplied), []byte(csrfValue(session)))
}

func csrfValue(session string) string {
	mac := hmac.New(sha256.New, []byte(session))
	mac.Write([]byte("shop-settings-write-v1"))
	return hex.EncodeToString(mac.Sum(nil))
}
func clientIP(r *http.Request, trusted map[netip.Addr]bool) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	peer = peer.Unmap()
	values := r.Header.Values("X-Forwarded-For")
	if trusted[peer] && len(values) == 1 {
		if candidate, err := netip.ParseAddr(values[0]); err == nil && candidate.Zone() == "" {
			return candidate.Unmap()
		}
	}
	return peer
}
