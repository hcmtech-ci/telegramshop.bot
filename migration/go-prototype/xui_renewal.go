package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// v3 bearer renewals are limited to existing UUID-backed clients on one inbound.
type xuiRenewal struct {
	panels  panelStore
	clients *panelReadCache
}

func (a xuiRenewal) Read(ctx context.Context, op renewalOperation) (renewalEvidence, error) {
	_, _, e, err := a.read(ctx, op)
	return e, err
}

func (a xuiRenewal) read(ctx context.Context, op renewalOperation) (*xuiClient, map[string]json.RawMessage, renewalEvidence, error) {
	bad := renewalEvidence{}
	if !validXUIEmail(op.Email) {
		return nil, nil, bad, errPanelProtocol
	}
	var encoded string
	var err error
	if op.ID > 0 {
		err = a.panels.db.QueryRowContext(ctx, `SELECT o.client_info FROM key_renewals r JOIN orders o ON r.key_kind='o' AND o.id=r.key_id
	WHERE r.id=? AND r.user_id=? AND o.user_id=? AND o.panel_id=? AND o.inbound_id=? AND o.status='completed' AND o.deleted_at IS NULL
	UNION ALL SELECT f.client_info FROM key_renewals r JOIN free_keys f ON r.key_kind='f' AND f.id=r.key_id
	WHERE r.id=? AND r.user_id=? AND f.user_id=? AND f.panel_id=? AND f.inbound_id=? AND f.deleted_at IS NULL`, op.ID, op.Customer, op.Customer, op.Panel, op.Inbound, op.ID, op.Customer, op.Customer, op.Panel, op.Inbound).Scan(&encoded)
	} else if op.KeyKind == "o" {
		err = a.panels.db.QueryRowContext(ctx, `SELECT client_info FROM orders WHERE id=? AND user_id=? AND panel_id=? AND inbound_id=? AND status='completed' AND deleted_at IS NULL`, op.KeyID, op.Customer, op.Panel, op.Inbound).Scan(&encoded)
	} else if op.KeyKind == "f" {
		err = a.panels.db.QueryRowContext(ctx, `SELECT client_info FROM free_keys WHERE id=? AND user_id=? AND panel_id=? AND inbound_id=? AND deleted_at IS NULL`, op.KeyID, op.Customer, op.Panel, op.Inbound).Scan(&encoded)
	} else {
		return nil, nil, bad, errPanelProtocol
	}
	var saved issuedClient
	if err != nil || json.Unmarshal([]byte(encoded), &saved) != nil || saved.Email != op.Email || saved.ID == "" || saved.SubID == "" {
		return nil, nil, bad, errPanelProtocol
	}
	c, err := a.clients.get(ctx, a.panels, op.Panel)
	if err != nil {
		return nil, nil, bad, err
	}
	if c.access.Mode != "bearer" {
		return nil, nil, bad, errPanelProtocol
	}
	status, inbound, err := c.call(ctx, http.MethodGet, "/panel/api/inbounds/get/"+strconv.FormatInt(op.Inbound, 10), nil)
	var target struct {
		ID       int64  `json:"id"`
		Protocol string `json:"protocol"`
		NodeID   *int64 `json:"nodeId"`
	}
	if err != nil || status != 200 || !inbound.Success || json.Unmarshal(inbound.Object, &target) != nil || target.ID != op.Inbound || (target.NodeID != nil && *target.NodeID != 0) || (target.Protocol != "vless" && target.Protocol != "vmess") {
		return nil, nil, bad, errPanelProtocol
	}
	status, response, err := c.call(ctx, http.MethodGet, "/panel/api/clients/get/"+op.Email, nil)
	var detail struct {
		Client   json.RawMessage `json:"client"`
		Inbounds []int64         `json:"inboundIds"`
	}
	if err != nil || status != 200 || !response.Success || json.Unmarshal(response.Object, &detail) != nil || len(detail.Inbounds) != 1 || detail.Inbounds[0] != op.Inbound {
		return nil, nil, bad, errPanelProtocol
	}
	var identity struct {
		UUID    string `json:"uuid"`
		Email   string `json:"email"`
		SubID   string `json:"subId"`
		Quota   *int64 `json:"totalGB"`
		Expiry  *int64 `json:"expiryTime"`
		Enabled *bool  `json:"enable"`
	}
	if json.Unmarshal(detail.Client, &identity) != nil || identity.UUID != saved.ID || identity.Email != saved.Email || identity.SubID != saved.SubID || identity.Quota == nil || identity.Expiry == nil || identity.Enabled == nil {
		return nil, nil, bad, errPanelProtocol
	}
	status, response, err = c.call(ctx, http.MethodGet, "/panel/api/clients/traffic/"+op.Email, nil)
	var traffic panelStats
	if err != nil || status != 200 || !response.Success || json.Unmarshal(response.Object, &traffic) != nil || traffic.Email != op.Email || trafficSum(traffic.Up, traffic.Down) == nil {
		return nil, nil, bad, errPanelProtocol
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(detail.Client, &raw) != nil || raw == nil {
		return nil, nil, bad, errPanelProtocol
	}
	digest := hashText(strings.Join([]string{strconv.FormatInt(op.Panel, 10), strconv.FormatInt(op.Inbound, 10), target.Protocol, saved.ID, saved.Email, saved.SubID, strconv.FormatBool(*identity.Enabled)}, "\x00"))
	return c, raw, renewalEvidence{digest, renewalSnapshot{*identity.Quota, *identity.Expiry, *traffic.Up, *traffic.Down}}, nil
}

func (a xuiRenewal) Update(ctx context.Context, op renewalOperation, d renewalDecision) (provisionResult, renewalEvidence) {
	c, raw, current, err := a.read(ctx, op)
	if err != nil || current.Identity != d.Before.Identity || current.Snapshot.Quota != d.Before.Snapshot.Quota || current.Snapshot.Expiry != d.Before.Snapshot.Expiry || current.Snapshot.Up < d.Before.Snapshot.Up || current.Snapshot.Down < d.Before.Snapshot.Down {
		return remoteUnknown, renewalEvidence{}
	}
	for _, field := range []string{"up", "down", "allTime", "traffic"} {
		delete(raw, field)
	}
	raw["id"] = raw["uuid"]
	raw["totalGB"] = json.RawMessage(strconv.FormatInt(d.Target.Quota, 10))
	raw["expiryTime"] = json.RawMessage(strconv.FormatInt(d.Target.Expiry, 10))
	payload, err := json.Marshal(raw)
	if err != nil {
		return remoteUnknown, renewalEvidence{}
	}
	status, response, err := c.call(ctx, http.MethodPost, "/panel/api/clients/update/"+op.Email+"?inboundIds="+strconv.FormatInt(op.Inbound, 10), payload)
	c.readMu.Lock()
	c.readAt = time.Time{}
	c.readRows = nil
	c.readMu.Unlock()
	if err != nil || status != 200 || !response.Success {
		return remoteUnknown, renewalEvidence{}
	}
	return a.Compare(ctx, op, d)
}

func (a xuiRenewal) Compare(ctx context.Context, op renewalOperation, d renewalDecision) (provisionResult, renewalEvidence) {
	current, err := a.Read(ctx, op)
	if err != nil || current.Identity != d.Before.Identity || current.Snapshot.Quota != d.Target.Quota || current.Snapshot.Expiry != d.Target.Expiry || current.Snapshot.Up < d.Before.Snapshot.Up || current.Snapshot.Down < d.Before.Snapshot.Down {
		return remoteUnknown, renewalEvidence{}
	}
	return remoteSucceeded, current
}
