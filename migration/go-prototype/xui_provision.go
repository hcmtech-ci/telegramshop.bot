package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// xuiProvision supports only the v3 client API, a local VLESS/VMess inbound,
// and a single-inbound connection link returned by 3x-UI itself. It never
// synthesizes transport/security parameters from an inbound by guesswork.
type xuiProvision struct {
	panels  panelStore
	clients *panelReadCache
}

func (p xuiProvision) ValidateTarget(ctx context.Context, panelID, inboundID int64) error {
	if p.clients == nil || panelID < 1 || inboundID < 1 {
		return errInvalid
	}
	c, err := p.clients.get(ctx, p.panels, panelID)
	if err != nil {
		return errPanelTransport
	}
	if c.access.Mode != "bearer" {
		return errPanelProtocol
	}
	var inbound protocolPanel
	if err := c.getInbound(ctx, inboundID, &inbound); err != nil {
		return err
	}
	if (inbound.Protocol != "vless" && inbound.Protocol != "vmess") || (inbound.NodeID != nil && *inbound.NodeID != 0) {
		return errPanelProtocol
	}
	return nil
}

func (p xuiProvision) Create(ctx context.Context, op provisionOperation) (provisionResult, issuedClient) {
	return p.create(ctx, op)
}

func (p xuiProvision) Reconcile(ctx context.Context, op provisionOperation) (provisionResult, issuedClient) {
	client, exists, result := p.readBack(ctx, op)
	if exists {
		if result == remoteSucceeded {
			return result, client
		}
		return remoteUnknown, issuedClient{}
	}
	// Missing remote evidence keeps the original operation unresolved.
	return remoteUnknown, issuedClient{}
}

func (p xuiProvision) readBack(ctx context.Context, op provisionOperation) (issuedClient, bool, provisionResult) {
	if p.clients == nil || op.PanelID < 1 || op.InboundID < 1 || !validXUIEmail(op.Email) {
		return issuedClient{}, false, remoteUnknown
	}
	c, err := p.clients.get(ctx, p.panels, op.PanelID)
	if err != nil || c.access.Mode != "bearer" {
		return issuedClient{}, false, remoteUnknown
	}
	status, envelope, err := c.call(ctx, http.MethodGet, "/panel/api/clients/get/"+op.Email, nil)
	if err != nil {
		return issuedClient{}, false, remoteUnknown
	}
	if status == http.StatusNotFound || status == http.StatusOK && !envelope.Success {
		// v3.12 returns 200/false for missing clients and for other errors.
		// Only a successful complete client list can establish absence before create.
		listStatus, list, listErr := c.call(ctx, http.MethodGet, "/panel/api/clients/list", nil)
		var rows []struct {
			Email string `json:"email"`
		}
		if listErr != nil || listStatus != http.StatusOK || !list.Success || json.Unmarshal(list.Object, &rows) != nil || rows == nil {
			return issuedClient{}, false, remoteUnknown
		}
		seen := make(map[string]bool, len(rows))
		for _, row := range rows {
			email := strings.ToLower(strings.TrimSpace(row.Email))
			if email == "" || seen[email] || strings.EqualFold(email, op.Email) {
				return issuedClient{}, false, remoteUnknown
			}
			seen[email] = true
		}
		return issuedClient{}, false, remoteFailed
	}
	if status != http.StatusOK || !envelope.Success {
		return issuedClient{}, false, remoteUnknown
	}
	var detail struct {
		Client   json.RawMessage `json:"client"`
		Inbounds []int64         `json:"inboundIds"`
	}
	if json.Unmarshal(envelope.Object, &detail) != nil || detail.Client == nil || len(detail.Inbounds) != 1 || detail.Inbounds[0] != op.InboundID {
		return issuedClient{}, true, remoteUnknown
	}
	var identity struct {
		UUID    string `json:"uuid"`
		Email   string `json:"email"`
		SubID   string `json:"subId"`
		Quota   *int64 `json:"totalGB"`
		Expiry  *int64 `json:"expiryTime"`
		Devices *int64 `json:"limitIp"`
		Enabled *bool  `json:"enable"`
	}
	if json.Unmarshal(detail.Client, &identity) != nil || identity.UUID != op.ClientID || identity.Email != op.Email || identity.SubID != op.SubID || identity.Quota == nil || *identity.Quota != op.QuotaBytes || identity.Expiry == nil || *identity.Expiry != op.ExpiryMS || identity.Devices == nil || *identity.Devices != op.DeviceLimit || identity.Enabled == nil || !*identity.Enabled {
		return issuedClient{}, true, remoteUnknown
	}
	linkStatus, links, err := c.callWithHost(ctx, http.MethodGet, "/panel/api/clients/links/"+op.Email, nil, "", p.vpnHost(ctx, op.PanelID))
	if err != nil || linkStatus != http.StatusOK || !links.Success {
		return issuedClient{}, true, remoteUnknown
	}
	var candidates []string
	if json.Unmarshal(links.Object, &candidates) != nil || len(candidates) != 1 {
		return issuedClient{}, true, remoteUnknown
	}
	var panel protocolPanel
	if err := c.getInbound(ctx, op.InboundID, &panel); err != nil || panel.Protocol != "vless" && panel.Protocol != "vmess" || panel.NodeID != nil && *panel.NodeID != 0 {
		return issuedClient{}, true, remoteUnknown
	}
	if !validXUIConnectionURI(candidates[0], panel.Protocol, p.vpnHost(ctx, op.PanelID), op.ClientID) {
		return issuedClient{}, true, remoteUnknown
	}
	status, traffic, err := c.call(ctx, http.MethodGet, "/panel/api/clients/traffic/"+op.Email, nil)
	var stats panelStats
	if err != nil || status != http.StatusOK || !traffic.Success || json.Unmarshal(traffic.Object, &stats) != nil || stats.Email != op.Email || trafficSum(stats.Up, stats.Down) == nil {
		return issuedClient{}, true, remoteUnknown
	}
	issued := issuedClient{ID: identity.UUID, Email: identity.Email, SubID: identity.SubID, URI: candidates[0], QuotaBytes: *identity.Quota, ExpiryMS: *identity.Expiry, DeviceLimit: *identity.Devices}
	issued.SubscriptionURL = probeXUISubscription(ctx, c, op.PanelID, issued)
	return issued, true, remoteSucceeded
}

func assignedClientEmail(name string, telegramID int64, stableHash string) string {
	prefix := strings.Join(strings.Fields(strings.TrimSpace(name)), "-")
	prefix = strings.NewReplacer("?", "-", "#", "-", "/", "-", "\\", "-").Replace(prefix)
	if prefix == "" {
		prefix = "TG-" + strconv.FormatInt(telegramID, 10)
	}
	suffix := "-" + strconv.FormatInt(telegramID, 10) + "-" + stableHash[:12]
	limit := 128 - len(suffix)
	var bounded strings.Builder
	for _, r := range prefix {
		if bounded.Len()+len(string(r)) > limit {
			break
		}
		bounded.WriteRune(r)
	}
	prefix = strings.TrimRight(bounded.String(), "-.")
	if prefix == "" {
		prefix = "TG"
	}
	return prefix + suffix
}

func validXUIEmail(value string) bool {
	if value == "" || value == "." || value == ".." || len(value) > 128 || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if r == '/' || r == '\\' || r == '?' || r == '#' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func (p xuiProvision) vpnHost(ctx context.Context, id int64) string {
	panel, err := readPanel(ctx, p.panels.db, id)
	if err != nil {
		return ""
	}
	return panel.VPNHost
}

type protocolPanel struct {
	ID       int64  `json:"id"`
	Protocol string `json:"protocol"`
	NodeID   *int64 `json:"nodeId"`
	Enabled  *bool  `json:"enable"`
}

func (c *xuiClient) getInbound(ctx context.Context, id int64, target *protocolPanel) error {
	if id < 1 || target == nil {
		return errInvalid
	}
	status, envelope, err := c.call(ctx, http.MethodGet, "/panel/api/inbounds/get/"+strconv.FormatInt(id, 10), nil)
	if err != nil || status != http.StatusOK || !envelope.Success || json.Unmarshal(envelope.Object, target) != nil || target.ID != id || target.Enabled == nil || !*target.Enabled {
		return errPanelProtocol
	}
	return nil
}

func validXUIConnectionURI(raw, protocol, host, uuid string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || strings.ContainsAny(raw, "\r\n\x00") || !strings.EqualFold(parsed.Scheme, protocol) {
		return false
	}
	if protocol == "vless" {
		return parsed.Hostname() != "" && strings.EqualFold(parsed.Hostname(), host) && parsed.Port() != "" && parsed.User != nil && parsed.User.Username() == uuid
	}
	if protocol != "vmess" {
		return false
	}
	encoded := strings.TrimPrefix(raw, "vmess://")
	data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
	if err != nil {
		data, err = base64.StdEncoding.DecodeString(encoded)
	}
	if err != nil {
		return false
	}
	var payload struct {
		Address string          `json:"add"`
		Port    json.RawMessage `json:"port"`
		ID      string          `json:"id"`
	}
	if json.Unmarshal(data, &payload) != nil || !strings.EqualFold(payload.Address, host) || payload.ID != uuid || len(payload.Port) == 0 {
		return false
	}
	var port string
	if json.Unmarshal(payload.Port, &port) != nil {
		var number int
		if json.Unmarshal(payload.Port, &number) != nil || number < 1 || number > 65535 {
			return false
		}
		return true
	}
	value, err := strconv.Atoi(port)
	return err == nil && value > 0 && value <= 65535
}

func (p xuiProvision) create(ctx context.Context, op provisionOperation) (provisionResult, issuedClient) {
	if p.clients == nil || op.PanelID < 1 || op.InboundID < 1 || op.Customer < 1 || op.ClientID == "" || !validXUIEmail(op.Email) || op.SubID == "" || (op.ExpiryMS < 0 || op.ExpiryMS == 0 && !op.UnlimitedValidity) || op.QuotaBytes < 0 || op.DeviceLimit < 1 {
		return remoteFailed, issuedClient{}
	}
	c, err := p.clients.get(ctx, p.panels, op.PanelID)
	if err != nil || c.access.Mode != "bearer" {
		return remoteUnknown, issuedClient{}
	}
	var inbound protocolPanel
	if err := c.getInbound(ctx, op.InboundID, &inbound); err != nil {
		return remoteFailed, issuedClient{}
	}
	if (inbound.Protocol != "vless" && inbound.Protocol != "vmess") || (inbound.NodeID != nil && *inbound.NodeID != 0) {
		return remoteFailed, issuedClient{}
	}
	// Check the unique stable email before creation. A conflicting object is
	// never overwritten or adopted.
	if prior, exists, result := p.readBack(ctx, op); exists {
		if result == remoteSucceeded {
			return result, prior
		}
		return remoteUnknown, issuedClient{}
	} else if result != remoteFailed {
		return remoteUnknown, issuedClient{}
	}
	client := map[string]any{
		"id": op.ClientID, "email": op.Email, "subId": op.SubID,
		"enable": true, "totalGB": op.QuotaBytes, "expiryTime": op.ExpiryMS,
		"limitIp": op.DeviceLimit, "tgId": op.Customer,
	}
	body, err := json.Marshal(map[string]any{"client": client, "inboundIds": []int64{op.InboundID}})
	if err != nil {
		return remoteFailed, issuedClient{}
	}
	status, response, err := c.call(ctx, http.MethodPost, "/panel/api/clients/add", body)
	c.readMu.Lock()
	c.readAt, c.readRows, c.readOnline = time.Time{}, nil, nil
	c.readMu.Unlock()
	if err != nil {
		return remoteUnknown, issuedClient{}
	}
	if status < 200 || status >= 300 || !response.Success {
		// Even an error response may follow a partial write; only a verified
		// readback can decide success. Absence remains unresolved for an Admin.
		if prior, exists, result := p.readBack(ctx, op); exists && result == remoteSucceeded {
			return result, prior
		}
		return remoteUnknown, issuedClient{}
	}
	if prior, exists, result := p.readBack(ctx, op); exists && result == remoteSucceeded {
		return result, prior
	}
	return remoteUnknown, issuedClient{}
}
