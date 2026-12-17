package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const capacityShopDDL = `CREATE TABLE IF NOT EXISTS capacity_defaults (
    id INTEGER PRIMARY KEY CHECK(id=1),
    max_panel_clients INTEGER NOT NULL CHECK(max_panel_clients BETWEEN 0 AND 1000000),
    max_inbound_clients INTEGER NOT NULL CHECK(max_inbound_clients BETWEEN 0 AND 1000000),
    updated_by INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS panel_capacity_limits (
    panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
    max_clients INTEGER NOT NULL CHECK(max_clients BETWEEN 0 AND 1000000),
    updated_by INTEGER NOT NULL,
    updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS inbound_capacity_limits (
    panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE CASCADE,
    inbound_id INTEGER NOT NULL CHECK(inbound_id>0),
    max_clients INTEGER NOT NULL CHECK(max_clients BETWEEN 0 AND 1000000),
    updated_by INTEGER NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY(panel_id,inbound_id));
CREATE TABLE IF NOT EXISTS capacity_reservations (
    operation_id TEXT PRIMARY KEY,
    panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE RESTRICT,
    inbound_id INTEGER NOT NULL CHECK(inbound_id>0),
    client_id TEXT NOT NULL,
    client_email TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL CHECK(state IN ('reserved','uncertain','confirmed','observed','released')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_capacity_reservations_scope ON capacity_reservations(panel_id,inbound_id,state);
CREATE TABLE IF NOT EXISTS panel_capacity_sync (
    panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
    synced_at TEXT NOT NULL,
    inbound_counts_json TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS capacity_audit (
    id INTEGER PRIMARY KEY,
    panel_id INTEGER NOT NULL,
    inbound_id INTEGER,
    actor_account_id INTEGER NOT NULL,
    actor_username TEXT NOT NULL,
    actor_role TEXT NOT NULL CHECK(actor_role IN ('owner','admin')),
    action TEXT NOT NULL,
    old_limit INTEGER,
    new_limit INTEGER,
    created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_capacity_audit_scope ON capacity_audit(panel_id,id);`

func migrateCapacity(ctx context.Context, shop *sql.DB) error {
	if err := migrateServerGroups(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version >= 12 {
			return nil
		}
		if version.version != 11 {
			return errors.New("capacity migration requires shop schema 11")
		}
		if _, err := c.ExecContext(ctx, capacityShopDDL+` PRAGMA user_version=12`); err != nil {
			return err
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `INSERT INTO capacity_defaults(id,max_panel_clients,max_inbound_clients,updated_by,updated_at)
			VALUES(1,85,8,0,?) ON CONFLICT(id) DO NOTHING`, now); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO capacity_reservations(operation_id,panel_id,inbound_id,client_id,client_email,state,created_at,updated_at)
			SELECT operation_id,panel_id,inbound_id,client_id,client_email,CASE WHEN state='working' OR state='unknown' THEN 'uncertain' ELSE 'reserved' END,updated_at,updated_at
			FROM go_provisioning_operations WHERE state IN ('reserved','working','unknown') AND panel_id IS NOT NULL AND panel_id>0 AND inbound_id>0`); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO capacity_reservations(operation_id,panel_id,inbound_id,client_id,client_email,state,created_at,updated_at)
			SELECT operation_id,panel_id,inbound_id,client_id,client_email,CASE WHEN state='working' OR state='unknown' THEN 'uncertain' ELSE 'reserved' END,updated_at,updated_at
			FROM go_free_key_operations WHERE state IN ('reserved','working','unknown') AND panel_id>0 AND inbound_id>0`); err != nil {
			return err
		}
		updated, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return fmt.Errorf("capacity migration schema verification failed: %w", err)
		}
		if updated.version != 12 {
			return errors.New("capacity migration did not advance schema")
		}
		return integrity(ctx, c, "main")
	})
}

const capacityFreshness = 15 * time.Second

type remoteInboundCapacity struct {
	Count    int
	Eligible bool
	IDs      map[string]bool
	Emails   map[string]bool
	EmailIDs map[string]string
}

type remotePanelCapacity struct {
	PanelID   int64
	ReadAt    time.Time
	ByInbound map[int64]remoteInboundCapacity
	PanelIDs  map[string]bool
}

type capacityService struct {
	shop   *sql.DB
	panels panelStore
	cache  *panelReadCache
	now    func() time.Time
	read   func(context.Context, int64) (remotePanelCapacity, error)
}

func (s *capacityService) remote(ctx context.Context, panelID int64) (remotePanelCapacity, error) {
	if panelID < 1 {
		return remotePanelCapacity{}, errInvalid
	}
	if s.read != nil {
		return s.read(ctx, panelID)
	}
	if s.cache == nil {
		return remotePanelCapacity{}, errPanelTransport
	}
	client, err := s.cache.get(ctx, s.panels, panelID)
	if err != nil {
		return remotePanelCapacity{}, errPanelTransport
	}
	rows, readAt, err := client.inboundsSnapshot(ctx)
	if err != nil {
		return remotePanelCapacity{}, err
	}

	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	if readAt.IsZero() || now.Before(readAt) || now.Sub(readAt) > capacityFreshness {
		return remotePanelCapacity{}, errPanelTransport
	}
	result := remotePanelCapacity{PanelID: panelID, ReadAt: readAt, ByInbound: make(map[int64]remoteInboundCapacity, len(rows)), PanelIDs: make(map[string]bool)}
	for _, inbound := range rows {
		if inbound.ID < 1 || inbound.TotalClients == nil || *inbound.TotalClients != len(inbound.clients) {
			return remotePanelCapacity{}, errPanelProtocol
		}
		entry := remoteInboundCapacity{Count: len(inbound.clients), IDs: map[string]bool{}, Emails: map[string]bool{}, EmailIDs: map[string]string{}}
		for _, client := range inbound.clients {
			id, email := strings.TrimSpace(client.ID), strings.ToLower(strings.TrimSpace(client.Name))
			if id == "" && email == "" {
				return remotePanelCapacity{}, errPanelProtocol
			}
			if id != "" {
				if entry.IDs[id] {
					return remotePanelCapacity{}, errPanelProtocol
				}
				entry.IDs[id] = true
				result.PanelIDs["uuid:"+id] = true
			} else {
				identity := fmt.Sprintf("inbound:%d:email:%s", inbound.ID, email)
				if result.PanelIDs[identity] {
					return remotePanelCapacity{}, errPanelProtocol
				}
				result.PanelIDs[identity] = true
			}
			if email != "" {
				if entry.Emails[email] {
					return remotePanelCapacity{}, errPanelProtocol
				}
				entry.Emails[email] = true
				entry.EmailIDs[email] = id
			}
		}
		if inbound.Enabled && (inbound.Protocol == "vless" || inbound.Protocol == "vmess") {
			var details protocolPanel
			if err := client.getInbound(ctx, inbound.ID, &details); err != nil {
				return remotePanelCapacity{}, errPanelProtocol
			}
			entry.Eligible = details.NodeID == nil || *details.NodeID == 0
		}
		result.ByInbound[inbound.ID] = entry
	}
	return result, nil
}

type capacityUsage struct {
	PanelActual   int           `json:"panel_actual_clients"`
	PanelReserved int           `json:"panel_reserved_clients"`
	InboundActual map[int64]int `json:"inbound_actual_clients"`
	InboundHeld   map[int64]int `json:"inbound_reserved_clients"`
}

func reservationMatches(remote remotePanelCapacity, inboundID int64, id, email string) bool {
	actual, ok := remote.ByInbound[inboundID]
	if !ok {
		return false
	}
	if id != "" && actual.IDs[id] {
		return true
	}
	if email == "" || !actual.Emails[strings.ToLower(email)] {
		return false
	}
	if id != "" && actual.EmailIDs[strings.ToLower(email)] != "" && actual.EmailIDs[strings.ToLower(email)] != id {
		return false
	}
	return true
}

func validateCapacitySnapshot(ctx context.Context, c *sql.Conn, remote remotePanelCapacity) error {
	var version int
	if err := c.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version >= 16 {
		var blocked bool
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM key_cleanup_operations WHERE panel_id=? AND state IN ('processing','retry_pending','uncertain','review'))`, remote.PanelID).Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return errCapacityUnavailable
		}
	}
	var stamp string
	err := c.QueryRowContext(ctx, "SELECT synced_at FROM panel_capacity_sync WHERE panel_id=?", remote.PanelID).Scan(&stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	latest, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || remote.ReadAt.Before(latest) {
		return errCapacityUnavailable
	}
	return nil
}

func capacityUsageTx(ctx context.Context, c *sql.Conn, remote remotePanelCapacity, observe ...bool) (capacityUsage, error) {
	usage := capacityUsage{PanelActual: len(remote.PanelIDs), InboundActual: map[int64]int{}, InboundHeld: map[int64]int{}}
	for inbound, actual := range remote.ByInbound {
		usage.InboundActual[inbound] = actual.Count
	}
	rows, err := c.QueryContext(ctx, `SELECT operation_id,inbound_id,client_id,client_email,state FROM capacity_reservations
		WHERE panel_id=? AND state IN ('reserved','uncertain','confirmed')`, remote.PanelID)
	if err != nil {
		return usage, err
	}
	type held struct {
		operationID, id, email, state string
		inbound                       int64
	}
	var reservations []held
	for rows.Next() {
		var item held
		if err := rows.Scan(&item.operationID, &item.inbound, &item.id, &item.email, &item.state); err != nil {
			rows.Close()
			return usage, err
		}
		reservations = append(reservations, item)
	}
	if err := rows.Close(); err != nil {
		return usage, err
	}
	for _, item := range reservations {
		if item.id == "" || item.inbound < 1 {
			return usage, errPanelProtocol
		}
		if reservationMatches(remote, item.inbound, item.id, item.email) {
			if item.state == "confirmed" && (len(observe) == 0 || observe[0]) {
				if _, err := c.ExecContext(ctx, `UPDATE capacity_reservations SET state='observed',updated_at=? WHERE operation_id=? AND state='confirmed'`, time.Now().UTC().Format(time.RFC3339Nano), item.operationID); err != nil {
					return usage, err
				}
			}
			continue
		}
		usage.PanelReserved++
		usage.InboundHeld[item.inbound]++
	}
	return usage, nil
}

type capacityView struct {
	PanelID               int64             `json:"panel_id"`
	Fresh                 bool              `json:"fresh"`
	LastSuccessfulSync    string            `json:"last_successful_sync,omitempty"`
	DataAgeSeconds        *int64            `json:"data_age_seconds,omitempty"`
	MaxPanelClients       int               `json:"max_panel_clients"`
	EffectivePanelMaximum int               `json:"effective_panel_maximum"`
	ActualClients         int               `json:"actual_clients"`
	ReservedClients       int               `json:"reserved_clients"`
	AvailableClients      int               `json:"available_clients"`
	UtilizationPercent    float64           `json:"utilization_percent"`
	Full                  bool              `json:"full"`
	OverCapacity          bool              `json:"over_capacity"`
	Inbounds              []inboundCapacity `json:"inbounds"`
	Status                string            `json:"status"`
}

type inboundCapacity struct {
	InboundID          int64   `json:"inbound_id"`
	Eligible           bool    `json:"eligible"`
	MaxClients         int     `json:"max_clients"`
	ActualClients      int     `json:"actual_clients"`
	ReservedClients    int     `json:"reserved_clients"`
	AvailableClients   int     `json:"available_clients"`
	UtilizationPercent float64 `json:"utilization_percent"`
	Full               bool    `json:"full"`
	OverCapacity       bool    `json:"over_capacity"`
}

func utilization(used, maximum int) float64 {
	if maximum <= 0 {
		if used == 0 {
			return 0
		}
		return 100
	}
	value := float64(used) * 100 / float64(maximum)
	if math.IsInf(value, 0) || math.IsNaN(value) {
		return 100
	}
	return math.Round(value*100) / 100
}

func (s *capacityService) limits(ctx context.Context, panelID, inboundID int64) (int, int, error) {
	var panelDefault, inboundDefault, panelMax int
	var inboundMax sql.NullInt64
	err := s.shop.QueryRowContext(ctx, `SELECT max_panel_clients,max_inbound_clients FROM capacity_defaults WHERE id=1`).Scan(&panelDefault, &inboundDefault)
	if err != nil {
		return 0, 0, err
	}
	if err := s.shop.QueryRowContext(ctx, `SELECT max_clients FROM panel_capacity_limits WHERE panel_id=?`, panelID).Scan(&panelMax); errors.Is(err, sql.ErrNoRows) {
		panelMax = panelDefault
	} else if err != nil {
		return 0, 0, err
	}
	if err := s.shop.QueryRowContext(ctx, `SELECT max_clients FROM inbound_capacity_limits WHERE panel_id=? AND inbound_id=?`, panelID, inboundID).Scan(&inboundMax); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, err
	}
	if inboundMax.Valid {
		inboundDefault = int(inboundMax.Int64)
	}
	return panelMax, inboundDefault, nil
}

func (s *capacityService) buildView(ctx context.Context, remote remotePanelCapacity) (capacityView, error) {
	return s.capacityView(ctx, remote, true)
}

func (s *capacityService) capacityView(ctx context.Context, remote remotePanelCapacity, record bool) (capacityView, error) {
	if remote.PanelID < 1 || remote.ReadAt.IsZero() {
		return capacityView{}, errPanelProtocol
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	if now.Before(remote.ReadAt) || now.Sub(remote.ReadAt) > capacityFreshness {
		return capacityView{}, errPanelTransport
	}
	counts := map[string]int{}
	for id, inbound := range remote.ByInbound {
		counts[fmt.Sprint(id)] = inbound.Count
	}
	encoded, err := jsonMarshal(counts)
	if err != nil {
		return capacityView{}, err
	}
	var view capacityView
	view.PanelID, view.Fresh, view.Status = remote.PanelID, true, "current"
	view.Inbounds = []inboundCapacity{}
	err = financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		if err := validateCapacitySnapshot(ctx, c, remote); err != nil {
			return err
		}
		if record {
			stamp := remote.ReadAt.UTC().Format(time.RFC3339Nano)
			if _, err := c.ExecContext(ctx, `INSERT INTO panel_capacity_sync(panel_id,synced_at,inbound_counts_json) VALUES(?,?,?)
			ON CONFLICT(panel_id) DO UPDATE SET synced_at=excluded.synced_at,inbound_counts_json=excluded.inbound_counts_json`, remote.PanelID, stamp, encoded); err != nil {
				return err
			}
		}
		usage, err := capacityUsageTx(ctx, c, remote, record)
		if err != nil {
			return err
		}
		var defaultPanel, defaultInbound int
		if err := c.QueryRowContext(ctx, `SELECT max_panel_clients,max_inbound_clients FROM capacity_defaults WHERE id=1`).Scan(&defaultPanel, &defaultInbound); err != nil {
			return err
		}
		view.MaxPanelClients = defaultPanel
		if err := c.QueryRowContext(ctx, `SELECT max_clients FROM panel_capacity_limits WHERE panel_id=?`, remote.PanelID).Scan(&view.MaxPanelClients); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		eligibleLimitSum := 0
		for id, actual := range remote.ByInbound {
			limit := defaultInbound
			if err := c.QueryRowContext(ctx, `SELECT max_clients FROM inbound_capacity_limits WHERE panel_id=? AND inbound_id=?`, remote.PanelID, id).Scan(&limit); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if actual.Eligible {
				eligibleLimitSum += limit
			}
			used := actual.Count + usage.InboundHeld[id]
			view.Inbounds = append(view.Inbounds, inboundCapacity{InboundID: id, Eligible: actual.Eligible, MaxClients: limit,
				ActualClients: actual.Count, ReservedClients: usage.InboundHeld[id], AvailableClients: max(limit-used, 0),
				UtilizationPercent: utilization(used, limit), Full: used >= limit, OverCapacity: used > limit})
		}
		view.EffectivePanelMaximum = min(view.MaxPanelClients, eligibleLimitSum)
		view.ActualClients, view.ReservedClients = usage.PanelActual, usage.PanelReserved
		used := view.ActualClients + view.ReservedClients
		view.AvailableClients = max(view.EffectivePanelMaximum-used, 0)
		view.UtilizationPercent = utilization(used, view.EffectivePanelMaximum)
		view.Full, view.OverCapacity = used >= view.EffectivePanelMaximum, used > view.EffectivePanelMaximum
		view.LastSuccessfulSync = remote.ReadAt.UTC().Format(time.RFC3339Nano)
		age := int64(now.Sub(remote.ReadAt).Seconds())
		view.DataAgeSeconds = &age
		return nil
	})
	return view, err
}

func (s *capacityService) snapshot(ctx context.Context, panelID int64) (capacityView, remotePanelCapacity, error) {
	remote, err := s.remote(ctx, panelID)
	if err != nil {
		return capacityView{PanelID: panelID, Status: "unavailable"}, remotePanelCapacity{}, err
	}
	view, err := s.buildView(ctx, remote)
	if err != nil {
		view.PanelID, view.Status, view.Fresh = panelID, "unavailable", false
		return view, remote, err
	}
	return view, remote, nil
}

func (s *capacityService) reserve(ctx context.Context, operationID string, panelID, inboundID int64, clientID, clientEmail string, now time.Time) error {
	if s == nil || operationID == "" || panelID < 1 || inboundID < 1 || clientID == "" {
		return errInvalid
	}
	remote, err := s.remote(ctx, panelID)
	if err != nil {
		return errCapacityUnavailable
	}
	if now.Before(remote.ReadAt) || now.Sub(remote.ReadAt) > capacityFreshness {
		return errCapacityUnavailable
	}
	if target, ok := remote.ByInbound[inboundID]; !ok || !target.Eligible {
		return errCapacityUnavailable
	}
	if _, err := s.buildView(ctx, remote); err != nil {
		return errCapacityUnavailable
	}
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		return reserveCapacityTx(ctx, c, remote, operationID, inboundID, clientID, clientEmail, now)
	})
}

var errCapacityUnavailable = errors.New("capacity information unavailable")

func reserveCapacityTx(ctx context.Context, c *sql.Conn, remote remotePanelCapacity, operationID string, inboundID int64, clientID, clientEmail string, now time.Time) error {
	var oldPanel, oldInbound int64
	var oldClient, oldEmail, oldState string
	err := c.QueryRowContext(ctx, `SELECT panel_id,inbound_id,client_id,client_email,state FROM capacity_reservations WHERE operation_id=?`, operationID).
		Scan(&oldPanel, &oldInbound, &oldClient, &oldEmail, &oldState)
	resumeReleased := false
	if err == nil {
		if oldPanel != remote.PanelID || oldInbound != inboundID || oldClient != clientID || oldEmail != clientEmail {
			return errConflict
		}
		if oldState != "released" {
			return nil
		}
		resumeReleased = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	allowed, err := acceptsNewAllocation(ctx, c, remote.PanelID, inboundID)
	if err != nil {
		return err
	}
	if !allowed {
		return errCapacityUnavailable
	}
	if err := validateCapacitySnapshot(ctx, c, remote); err != nil {
		return err
	}
	actual, ok := remote.ByInbound[inboundID]
	if !ok || !actual.Eligible {
		return errCapacityUnavailable
	}
	if reservationMatches(remote, inboundID, clientID, clientEmail) {
		stamp := now.UTC().Format(time.RFC3339Nano)
		if resumeReleased {
			_, err := c.ExecContext(ctx, `UPDATE capacity_reservations SET state='observed',updated_at=? WHERE operation_id=? AND state='released'`, stamp, operationID)
			return err
		}
		_, err := c.ExecContext(ctx, `INSERT INTO capacity_reservations(operation_id,panel_id,inbound_id,client_id,client_email,state,created_at,updated_at)
			VALUES(?,?,?,?,?,'observed',?,?)`, operationID, remote.PanelID, inboundID, clientID, clientEmail, stamp, stamp)
		return err
	}
	usage, err := capacityUsageTx(ctx, c, remote)
	if err != nil {
		return errCapacityUnavailable
	}
	if err = checkCapacityLimits(ctx, c, remote, inboundID, usage); err != nil {
		return err
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	if resumeReleased {
		_, err := c.ExecContext(ctx, `UPDATE capacity_reservations SET state='reserved',updated_at=? WHERE operation_id=? AND state='released'`, stamp, operationID)
		return err
	}
	_, err = c.ExecContext(ctx, `INSERT INTO capacity_reservations(operation_id,panel_id,inbound_id,client_id,client_email,state,created_at,updated_at)
		VALUES(?,?,?,?,?,'reserved',?,?)`, operationID, remote.PanelID, inboundID, clientID, clientEmail, stamp, stamp)
	return err
}

func checkCapacityLimits(ctx context.Context, c *sql.Conn, remote remotePanelCapacity, inboundID int64, usage capacityUsage) error {
	var panelDefault, inboundDefault, panelLimit int
	if err := c.QueryRowContext(ctx, `SELECT max_panel_clients,max_inbound_clients FROM capacity_defaults WHERE id=1`).Scan(&panelDefault, &inboundDefault); err != nil {
		return err
	}
	if err := c.QueryRowContext(ctx, `SELECT max_clients FROM panel_capacity_limits WHERE panel_id=?`, remote.PanelID).Scan(&panelLimit); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	} else if errors.Is(err, sql.ErrNoRows) {
		panelLimit = panelDefault
	}
	inboundLimit := inboundDefault
	if err := c.QueryRowContext(ctx, `SELECT max_clients FROM inbound_capacity_limits WHERE panel_id=? AND inbound_id=?`, remote.PanelID, inboundID).Scan(&inboundLimit); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	eligibleLimitSum := 0
	for id, row := range remote.ByInbound {
		if !row.Eligible {
			continue
		}
		limit := inboundDefault
		if err := c.QueryRowContext(ctx, `SELECT max_clients FROM inbound_capacity_limits WHERE panel_id=? AND inbound_id=?`, remote.PanelID, id).Scan(&limit); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		eligibleLimitSum += limit
	}
	effectivePanelLimit := min(panelLimit, eligibleLimitSum)
	panelUsed := usage.PanelActual + usage.PanelReserved
	inboundUsed := usage.InboundActual[inboundID] + usage.InboundHeld[inboundID]
	if panelUsed >= effectivePanelLimit || panelUsed >= panelLimit || inboundUsed >= inboundLimit {
		return errCapacityFull
	}
	return nil
}

var errCapacityFull = errors.New("configured panel or inbound capacity is full")

func setReservationState(ctx context.Context, c *sql.Conn, operationID, state string, at string) error {
	if operationID == "" || (state != "uncertain" && state != "confirmed" && state != "released") {
		return errInvalid
	}
	var exists int
	if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='capacity_reservations')`).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return nil
	}
	_, err := c.ExecContext(ctx, `UPDATE capacity_reservations SET state=?,updated_at=? WHERE operation_id=? AND state IN ('reserved','uncertain','confirmed')`, state, at, operationID)
	return err
}

func capacityReservationState(ctx context.Context, c *sql.Conn, operationID string) (panelID, inboundID int64, clientID, state string, err error) {
	err = c.QueryRowContext(ctx, `SELECT panel_id,inbound_id,client_id,state FROM capacity_reservations WHERE operation_id=?`, operationID).
		Scan(&panelID, &inboundID, &clientID, &state)
	return
}

func capacityReservationsExist(ctx context.Context, c *sql.Conn) (bool, error) {
	var exists int
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='capacity_reservations')`).Scan(&exists)
	return exists == 1, err
}

func jsonMarshal(value any) (string, error) {
	blob, err := json.Marshal(value)
	return string(blob), err
}
