package main

import (
	"encoding/json"
	"math"
	"strings"
	"time"
)

type panelClient struct {
	DeviceLimit       *int64 `json:"device_limit"`
	ID                string `json:"id"`
	InboundID         int64  `json:"inbound_id"`
	Name              string `json:"name"`
	Enabled           *bool  `json:"enabled"`
	UsedBytes         *int64 `json:"used_bytes"`
	QuotaBytes        *int64 `json:"quota_bytes"`
	RemainingBytes    *int64 `json:"remaining_bytes"`
	ExpiryMS          *int64 `json:"expiry_ms"`
	RemainingDays     *int64 `json:"remaining_days"`
	UnlimitedQuota    *bool  `json:"unlimited_quota"`
	UnlimitedValidity *bool  `json:"unlimited_validity"`
	Expired           *bool  `json:"expired"`
	Exhausted         *bool  `json:"exhausted"`
	Online            string `json:"online"`
	SubscriptionID    string `json:"-"`
	UploadBytes       *int64 `json:"-"`
	DownloadBytes     *int64 `json:"-"`
}

type panelConfigClient struct {
	DeviceLimit *int64 `json:"limitIp"`
	ID          string `json:"id"`
	Email       string `json:"email"`
	SubID       string `json:"subId"`
	Enable      *bool  `json:"enable"`
	Quota       *int64 `json:"totalGB"`
	Expiry      *int64 `json:"expiryTime"`
}

type panelStats struct {
	Email string `json:"email"`
	Up    *int64 `json:"up"`
	Down  *int64 `json:"down"`
}

func trafficSum(up, down *int64) *int64 {
	if up == nil || down == nil || *up < 0 || *down < 0 || *up > math.MaxInt64-*down {
		return nil
	}
	n := *up + *down
	return &n
}

func normalizePanelInbounds(data json.RawMessage, now time.Time) ([]panelInbound, error) {
	var raw []struct {
		panelInbound
		Settings json.RawMessage `json:"settings"`
		Stats    []panelStats    `json:"clientStats"`
	}
	if json.Unmarshal(data, &raw) != nil || raw == nil {
		return nil, errPanelProtocol
	}
	rows := make([]panelInbound, 0, len(raw))
	for _, item := range raw {
		row := item.panelInbound
		if row.ID <= 0 {
			return nil, errPanelProtocol
		}
		row.TotalTraffic = trafficSum(row.Up, row.Down)
		settings := item.Settings
		if len(settings) > 0 && settings[0] == '"' {
			var encoded string
			if json.Unmarshal(settings, &encoded) == nil {
				settings = json.RawMessage(encoded)
			}
		}
		var config struct {
			Clients []panelConfigClient `json:"clients"`
		}
		if json.Unmarshal(settings, &config) == nil && config.Clients != nil {
			n := len(config.Clients)
			row.TotalClients = &n
			row.clients = normalizePanelClients(row.ID, config.Clients, item.Stats, now)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func normalizePanelClients(id int64, config []panelConfigClient, stats []panelStats, now time.Time) []panelClient {
	usage := make(map[string]*panelStats, len(stats))
	for _, entry := range stats {
		name := strings.ToLower(entry.Email)
		if _, exists := usage[name]; exists {
			usage[name] = nil
			continue
		}
		usage[name] = &entry
	}
	counts := make(map[string]int, len(config))
	for _, entry := range config {
		counts[strings.ToLower(entry.Email)]++
	}
	clients := make([]panelClient, 0, len(config))
	for _, entry := range config {
		name := strings.ToLower(entry.Email)
		item := panelClient{ID: entry.ID, InboundID: id, Name: entry.Email, Enabled: entry.Enable, DeviceLimit: entry.DeviceLimit, Online: "unavailable", SubscriptionID: entry.SubID}
		if entry.Email != "" && counts[name] == 1 {
			if stats := usage[name]; stats != nil {
				item.UploadBytes, item.DownloadBytes = stats.Up, stats.Down
				item.UsedBytes = trafficSum(stats.Up, stats.Down)
			}
		}
		if entry.Quota != nil && *entry.Quota >= 0 {
			item.QuotaBytes = entry.Quota
			unlimited := *entry.Quota == 0
			item.UnlimitedQuota = &unlimited
			if !unlimited && item.UsedBytes != nil {
				remaining := max(*entry.Quota-*item.UsedBytes, 0)
				item.RemainingBytes = &remaining
				exhausted := remaining == 0
				item.Exhausted = &exhausted
			}
		}
		if entry.Expiry != nil && *entry.Expiry >= 0 && *entry.Expiry <= maximumExpiryMS {
			unlimited := *entry.Expiry == 0
			item.UnlimitedValidity = &unlimited
			if !unlimited {
				item.ExpiryMS = entry.Expiry
				remaining := max(*entry.Expiry-now.UnixMilli(), 0)
				days := (remaining + dayMS - 1) / dayMS
				item.RemainingDays = &days
				expired := remaining == 0
				item.Expired = &expired
			}
		}
		clients = append(clients, item)
	}
	return clients
}

func mapPanelOnline(rows []panelInbound, online map[string]bool) {
	attachments := map[string]int{}
	complete := true
	for _, row := range rows {
		if row.TotalClients == nil {
			complete = false
		}
		for _, client := range row.clients {
			attachments[strings.ToLower(client.Name)]++
		}
	}
	for i := range rows {
		row := &rows[i]
		if row.TotalClients == nil {
			continue
		}
		known := true
		count := 0
		for j := range row.clients {
			client := &row.clients[j]
			name := strings.ToLower(client.Name)
			switch {
			case name == "":
				known = false
			case !online[name]:
				client.Online = "offline"
			case complete && attachments[name] == 1:
				client.Online = "online"
				count++
			default:
				known = false
			}
		}
		if known {
			row.OnlineClients = &count
		}
	}
}

// panelOnlineCount is deliberately panel-wide. Inbound counts cannot be added
// because one client may be attached to multiple inbounds. A result is
// available only when every online identity maps to exactly one configured
// client and all inbound client lists were decoded.
func panelOnlineCount(rows []panelInbound, online map[string]bool) *int {
	if online == nil {
		return nil
	}
	attachments := make(map[string]int)
	for _, row := range rows {
		if row.TotalClients == nil {
			return nil
		}
		for _, client := range row.clients {
			if client.Name == "" {
				return nil
			}
			attachments[strings.ToLower(client.Name)]++
		}
	}
	count := 0
	for name := range online {
		if attachments[name] != 1 {
			return nil
		}
		count++
	}
	return &count
}
