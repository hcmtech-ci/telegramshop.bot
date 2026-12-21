package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Public subscription bases are explicitly configured per panel. Management
// URLs and VPN hosts do not establish the subscription service's public origin.
func xuiSubscriptionURL(panelID int64, subID string) string {
	if panelID < 1 || len(subID) < 1 || len(subID) > 128 {
		return ""
	}
	for _, r := range subID {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return ""
		}
	}
	var bases map[string]string
	if json.Unmarshal([]byte(os.Getenv("HCM_XUI_SUBSCRIPTION_BASES")), &bases) != nil {
		return ""
	}
	raw := bases[strconv.FormatInt(panelID, 10)]
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || !strings.HasSuffix(u.Path, "/") || strings.Contains(u.Path, `\`) {
		return ""
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return ""
		}
	}
	u.Path += subID
	return u.String()
}

// Read only the configured public endpoint, without panel credentials, cookies
// or redirects. The panel transport enforces the existing DNS/IP restrictions.
func probeXUISubscription(ctx context.Context, client *xuiClient, panelID int64, saved issuedClient) string {
	endpoint := xuiSubscriptionURL(panelID, saved.SubID)
	if endpoint == "" || saved.URI == "" || client == nil || client.http == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "HCM-Subscription-Verification/1")
	h := &http.Client{Transport: client.http.Transport, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := h.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(body) > 65536 {
		return ""
	}
	text := strings.TrimSpace(string(body))
	if !sameXUIConnectionURI(text, saved.URI) {
		decoded, e := base64.StdEncoding.DecodeString(text)
		if e != nil {
			decoded, e = base64.RawStdEncoding.DecodeString(text)
		}
		if e != nil || !sameXUIConnectionURI(strings.TrimSpace(string(decoded)), saved.URI) {
			return ""
		}
	}
	return endpoint
}

// Existing credentials are checked against the same remote client before
// resolving a subscription. This path never creates or reserves anything.
func resolveXUISubscription(ctx context.Context, panels panelStore, cache *panelReadCache, panel, inbound int64, saved issuedClient) string {
	if cache == nil || inbound < 1 || saved.ID == "" || saved.Email == "" || os.Getenv("HCM_XUI_SUBSCRIPTION_BASES") == "" {
		return ""
	}
	client, err := cache.get(ctx, panels, panel)
	if err != nil {
		return ""
	}
	currentState, err := client.readClient(ctx, saved.Email)
	if err != nil || !currentState.Enabled || currentState.ID != saved.ID || currentState.Email != saved.Email || (saved.SubID != "" && currentState.SubID != saved.SubID) || len(currentState.InboundIDs) != 1 || currentState.InboundIDs[0] != inbound {
		return ""
	}
	if xuiSubscriptionURL(panel, currentState.SubID) == "" {
		return ""
	}
	p := xuiProvision{panels, cache}
	op := provisionOperation{PanelID: panel, InboundID: inbound, ClientID: saved.ID, Email: saved.Email, SubID: currentState.SubID, QuotaBytes: currentState.Quota, ExpiryMS: currentState.Expiry, DeviceLimit: currentState.DeviceLimit}
	current, _, state := p.readBack(ctx, op)
	if state != remoteSucceeded || (saved.URI != "" && !sameXUIConnectionURI(current.URI, saved.URI)) {
		return ""
	}
	return current.SubscriptionURL
}
