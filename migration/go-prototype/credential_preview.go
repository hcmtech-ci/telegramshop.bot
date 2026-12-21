package main

import (
	"net/url"
	"strings"
)

// credentialPreview exposes only an allowlisted scheme.
func credentialPreview(value string) string {
	u, err := url.Parse(value)
	if err != nil {
		return "••••••••"
	}
	switch strings.ToLower(u.Scheme) {
	case "vless", "vmess", "trojan", "ss", "https":
		if strings.HasPrefix(strings.ToLower(value), strings.ToLower(u.Scheme)+"://") {
			return strings.ToLower(u.Scheme) + "://…"
		}
	}
	return "••••••••"
}
