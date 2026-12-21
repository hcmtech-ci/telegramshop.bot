package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var clientLocks [64]sync.Mutex

func lockPanelClient(panelID int64, email string) func() {
	key := strconv.FormatInt(panelID, 10) + "\x00" + email
	index, _ := strconv.ParseUint(hashText(key)[:8], 16, 32)
	lock := &clientLocks[index%uint64(len(clientLocks))]
	lock.Lock()
	return lock.Unlock
}

type xuiClientSnapshot struct {
	ID, Email, SubID, Protocol string
	InboundIDs                 []int64
	Quota, Expiry, DeviceLimit int64
	Enabled                    bool
	Up, Down                   int64
	Raw                        map[string]json.RawMessage
}

func (c *xuiClient) readClient(ctx context.Context, email string) (xuiClientSnapshot, error) {
	var out xuiClientSnapshot
	if c.access.Mode != "bearer" || !validXUIEmail(email) {
		return out, errInvalid
	}
	status, envelope, err := c.call(ctx, http.MethodGet, "/panel/api/clients/get/"+email, nil)
	if err != nil {
		return out, err
	}
	if status == http.StatusNotFound {
		return out, sql.ErrNoRows
	}
	if status != http.StatusOK || !envelope.Success {
		return out, errPanelProtocol
	}
	var detail struct {
		Client   json.RawMessage `json:"client"`
		Inbounds []int64         `json:"inboundIds"`
	}
	if json.Unmarshal(envelope.Object, &detail) != nil || detail.Client == nil || len(detail.Inbounds) == 0 {
		return out, errPanelProtocol
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(detail.Client, &raw) != nil || raw == nil {
		return out, errPanelProtocol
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
	if json.Unmarshal(detail.Client, &identity) != nil || identity.UUID == "" || identity.Email != email || identity.SubID == "" || identity.Quota == nil || *identity.Quota < 0 || identity.Expiry == nil || *identity.Expiry < 0 || *identity.Expiry > maximumExpiryMS || identity.Devices == nil || *identity.Devices < 0 || identity.Enabled == nil {
		return out, errPanelProtocol
	}
	if len(detail.Inbounds) > 32 {
		return out, errPanelProtocol
	}
	seen := map[int64]bool{}
	for _, id := range detail.Inbounds {
		if id < 1 || seen[id] {
			return out, errPanelProtocol
		}
		seen[id] = true
	}
	status, traffic, err := c.call(ctx, http.MethodGet, "/panel/api/clients/traffic/"+email, nil)
	if err != nil || status != http.StatusOK || !traffic.Success {
		return out, errPanelProtocol
	}
	var stats panelStats
	if json.Unmarshal(traffic.Object, &stats) != nil || stats.Email != email || stats.Up == nil || stats.Down == nil || *stats.Up < 0 || *stats.Down < 0 || *stats.Up > int64(^uint64(0)>>1)-*stats.Down {
		return out, errPanelProtocol
	}
	for _, id := range detail.Inbounds {
		var inbound protocolPanel
		if err := c.getInbound(ctx, id, &inbound); err != nil {
			return out, err
		}
		if out.Protocol != "" && out.Protocol != inbound.Protocol {
			out.Protocol = "mixed"
			continue
		}
		if out.Protocol == "" {
			out.Protocol = inbound.Protocol
		}
	}
	ids := append([]int64(nil), detail.Inbounds...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return xuiClientSnapshot{identity.UUID, identity.Email, identity.SubID, out.Protocol, ids, *identity.Quota, *identity.Expiry, *identity.Devices, *identity.Enabled, *stats.Up, *stats.Down, raw}, nil
}

func (s xuiClientSnapshot) revision(panelID int64) string {
	ids := make([]string, len(s.InboundIDs))
	for i, id := range s.InboundIDs {
		ids[i] = strconv.FormatInt(id, 10)
	}
	data := strings.Join([]string{strconv.FormatInt(panelID, 10), s.ID, s.Email, s.SubID, s.Protocol,
		strings.Join(ids, ","), strconv.FormatInt(s.Quota, 10), strconv.FormatInt(s.Expiry, 10), strconv.FormatInt(s.DeviceLimit, 10), strconv.FormatBool(s.Enabled)}, "\x00")
	digest := sha256.Sum256([]byte(data))
	return hex.EncodeToString(digest[:])
}

func (c *xuiClient) updateClient(ctx context.Context, before xuiClientSnapshot, inboundID int64, quota, expiry, devices int64, enabled bool) error {
	if c.access.Mode != "bearer" || len(before.InboundIDs) != 1 || before.InboundIDs[0] != inboundID || (before.Protocol != "vless" && before.Protocol != "vmess") {
		return errPanelProtocol
	}
	var inbound protocolPanel
	if err := c.getInbound(ctx, inboundID, &inbound); err != nil || inbound.NodeID != nil && *inbound.NodeID != 0 {
		return errPanelProtocol
	}
	// v3.12 accepts a partial Client JSON body. ClientRecord's allowedIPs
	// is a string while Client expects an array, so never round-trip the record.
	body, err := json.Marshal(map[string]any{"email": before.Email, "totalGB": quota,
		"expiryTime": expiry, "limitIp": devices, "enable": enabled})
	if err != nil {
		return errPanelProtocol
	}
	path := "/panel/api/clients/update/" + before.Email + "?inboundIds=" + strconv.FormatInt(inboundID, 10)
	status, response, callErr := c.call(ctx, http.MethodPost, path, body)
	if callErr != nil || status >= 500 || status < 200 || status >= 300 || !response.Success {
		return c.verifyClientState(ctx, before, inboundID, quota, expiry, devices, enabled, true)
	}
	return c.verifyClientState(ctx, before, inboundID, quota, expiry, devices, enabled, false)
}

func (c *xuiClient) verifyClientState(ctx context.Context, before xuiClientSnapshot, inboundID, quota, expiry, devices int64, enabled, uncertain bool) error {
	after, err := c.readClient(ctx, before.Email)
	if err != nil {
		if uncertain {
			return errPanelUnknown
		}
		return errPanelProtocol
	}
	if after.ID != before.ID || after.Email != before.Email || after.SubID != before.SubID || after.Protocol != before.Protocol || len(after.InboundIDs) != 1 || after.InboundIDs[0] != inboundID || after.Quota != quota || after.Expiry != expiry || after.DeviceLimit != devices || after.Enabled != enabled || after.Up < before.Up || after.Down < before.Down {
		return errPanelUnknown
	}
	return nil
}

func (c *xuiClient) deleteClient(ctx context.Context, before xuiClientSnapshot, inboundID int64) error {
	if c.access.Mode != "bearer" || len(before.InboundIDs) != 1 || before.InboundIDs[0] != inboundID || (before.Protocol != "vless" && before.Protocol != "vmess") {
		return errPanelProtocol
	}
	status, response, err := c.call(ctx, http.MethodPost, "/panel/api/clients/del/"+before.Email+"?keepTraffic=1", nil)
	if err != nil || status >= 500 || status < 200 || status >= 300 || !response.Success {
		_, checkErr := c.readClient(ctx, before.Email)
		if errors.Is(checkErr, sql.ErrNoRows) {
			return nil
		}
		return errPanelUnknown
	}
	if _, err := c.readClient(ctx, before.Email); errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return errPanelUnknown
}

// Managed clients must be revoked through their owning workflow, even after
// settlement. Deleting them would break renewal and historical key references.
func managedClientDependency(ctx context.Context, db *sql.DB, client xuiClientSnapshot, panelID, inboundID int64) error {
	rows, err := db.QueryContext(ctx, `SELECT client_info FROM orders WHERE panel_id=? AND inbound_id=? AND client_info IS NOT NULL
		UNION ALL SELECT client_info FROM free_keys WHERE panel_id=? AND inbound_id=? AND client_info IS NOT NULL`, panelID, inboundID, panelID, inboundID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var encoded string
		var key issuedClient
		if err := rows.Scan(&encoded); err != nil {
			return err
		}
		if json.Unmarshal([]byte(encoded), &key) != nil {
			return errConflict
		}
		if (key.ID != "" && key.ID == client.ID) || (key.Email != "" && key.Email == client.Email) {
			return errConflict
		}
	}
	return rows.Err()
}

func clientDependency(ctx context.Context, db *sql.DB, client xuiClientSnapshot, panelID, inboundID int64) error {
	rows, err := db.QueryContext(ctx, `SELECT user_id,plan,months,devices,amount,status,created,client_info FROM orders WHERE status IN ('awaiting_admin','provisioning','reconciliation_required') AND client_info IS NOT NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var user, months, devices, amount int64
		var plan, status, created string
		var encoded sql.NullString
		if err := rows.Scan(&user, &plan, &months, &devices, &amount, &status, &created, &encoded); err != nil {
			return err
		}
		var key issuedClient
		if encoded.Valid && json.Unmarshal([]byte(encoded.String), &key) == nil && (key.ID == client.ID || key.Email == client.Email) {
			return errConflict
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var unresolved int
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM go_provisioning_operations WHERE panel_id=? AND inbound_id=? AND client_id=? AND state IN ('reserved','working','unknown'))`, panelID, inboundID, client.ID).Scan(&unresolved); err != nil {
		return err
	}
	if unresolved != 0 {
		return errConflict
	}
	_ = rows.Close()
	rows, err = db.QueryContext(ctx, `SELECT r.status,o.client_info FROM key_renewals r JOIN orders o ON r.key_kind='o' AND o.id=r.key_id UNION ALL SELECT r.status,f.client_info FROM key_renewals r JOIN free_keys f ON r.key_kind='f' AND f.id=r.key_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var encoded sql.NullString
		if err := rows.Scan(&status, &encoded); err != nil {
			return err
		}
		if status == "pending" || status == "processing" || status == "reconciliation_required" || status == "reserved" || status == "unknown" {
			var key issuedClient
			if encoded.Valid && json.Unmarshal([]byte(encoded.String), &key) == nil && (key.ID == client.ID || key.Email == client.Email) {
				return errConflict
			}
		}
	}
	return rows.Err()
}

func clientErrorStatus(err error) int {
	switch {
	case errors.Is(err, errInvalid):
		return http.StatusBadRequest
	case errors.Is(err, errConflict):
		return http.StatusConflict
	case errors.Is(err, sql.ErrNoRows):
		return http.StatusNotFound
	case errors.Is(err, errPanelUnknown):
		return http.StatusBadGateway
	case errors.Is(err, errPanelProtocol):
		return http.StatusBadGateway
	case errors.Is(err, errPanelAuth):
		return http.StatusForbidden
	default:
		return http.StatusServiceUnavailable
	}
}

func clientError(w http.ResponseWriter, err error) {
	status := clientErrorStatus(err)
	message := "panel client operation unavailable"
	if status == http.StatusConflict {
		message = "client changed concurrently or has unresolved dependencies"
	} else if status == http.StatusNotFound {
		message = "client unavailable"
	} else if status == http.StatusBadRequest {
		message = "invalid client operation"
	} else if status == http.StatusBadGateway {
		message = "remote result is uncertain; reload client state before retrying"
	}
	http.Error(w, message, status)
}

func clientRevision(value string) string {
	if len(value) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(value); err != nil {
		return ""
	}
	return value
}

func clientAudit(ctx context.Context, security securityStore, shop *sql.DB, panelID int64, cookie, email, action string, now int64) error {
	actor, err := security.session(ctx, cookie, timeFromUnix(now))
	if err != nil || !actor.allows("panels") {
		return errPanelAuth
	}
	var username string
	if err := security.db.QueryRowContext(ctx, `SELECT username FROM admin_accounts WHERE id=? AND active=1`, actor.ID).Scan(&username); err != nil {
		return errPanelAuth
	}
	if len(email) > 128 || len(action) > 64 || strings.ContainsAny(email+action, "\x00\r\n") {
		return errInvalid
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `INSERT INTO go_panel_client_audit(panel_id,actor_account_id,actor_username,actor_role,client_email,action,created_at) VALUES(?,?,?,?,?,?,?)`, panelID, actor.ID, username, actor.Role, email, action, now)
		return err
	})
}

func timeFromUnix(value int64) time.Time { return time.Unix(value, 0) }
