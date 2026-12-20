package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type panelSyncService struct {
	shop     *sql.DB
	panels   panelStore
	cache    *panelReadCache
	capacity *capacityService
	now      func() time.Time
	locks    [64]sync.Mutex
}

type panelSyncConfig struct {
	PanelID              int64  `json:"panel_id"`
	AutomaticEnabled     bool   `json:"automatic_enabled"`
	IntervalSeconds      int    `json:"interval_seconds"`
	TimeoutSeconds       int    `json:"timeout_seconds"`
	RetryLimit           int    `json:"retry_limit"`
	RetryCooldownSeconds int    `json:"retry_cooldown_seconds"`
	FailureCount         int    `json:"failure_count,omitempty"`
	NextSyncAt           string `json:"next_sync_at,omitempty"`
	LastAttemptAt        string `json:"last_attempt_at,omitempty"`
	LastSuccessAt        string `json:"last_success_at,omitempty"`
	Status               string `json:"status"`
	LastErrorCode        string `json:"last_error_code"`
	EvidenceFreshUntil   string `json:"evidence_fresh_until,omitempty"`
	Revision             int64  `json:"revision"`
}

type globalSyncSettings struct {
	AutomaticEnabled     bool `json:"automatic_enabled"`
	IntervalSeconds      int  `json:"interval_seconds"`
	TimeoutSeconds       int  `json:"timeout_seconds"`
	RetryLimit           int  `json:"retry_limit"`
	RetryCooldownSeconds int  `json:"retry_cooldown_seconds"`
	MaxConcurrency       int  `json:"max_concurrency"`
}

type syncClientObservation struct {
	UUID           string `json:"uuid"`
	InboundID      int64  `json:"inbound_id"`
	Email          string `json:"email,omitempty"`
	SubscriptionID string `json:"subscription_id,omitempty"`
	UploadBytes    *int64 `json:"upload_bytes"`
	DownloadBytes  *int64 `json:"download_bytes"`
	TotalUsedBytes *int64 `json:"total_used_bytes"`
	QuotaBytes     *int64 `json:"quota_bytes"`
	ExpiryMS       *int64 `json:"expiry_ms"`
	Enabled        *bool  `json:"enabled"`
	Online         string `json:"online"`
	Fingerprint    string `json:"-"`
}

type syncInboundObservation struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Port        int    `json:"port"`
	Enabled     bool   `json:"enabled"`
	Allocatable bool   `json:"allocatable"`
	ClientCount int    `json:"client_count"`
	OnlineCount *int   `json:"online_count"`
}

type syncManagedClient struct {
	Client           issuedClient
	InboundID        int64
	Enabled          bool
	PendingOperation bool
}

type panelSyncResult struct {
	PanelID            int64         `json:"panel_id"`
	Status             string        `json:"status"`
	ObservedAt         string        `json:"observed_at,omitempty"`
	InboundCount       int           `json:"inbound_count"`
	ClientCount        int           `json:"client_count"`
	ConflictCount      int           `json:"conflict_count"`
	ErrorCode          string        `json:"error_code,omitempty"`
	EvidenceFreshUntil string        `json:"evidence_fresh_until,omitempty"`
	Capacity           *capacityView `json:"capacity,omitempty"`
}

func (s *panelSyncService) clock() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func (s *panelSyncService) config(ctx context.Context, panel int64) (panelSyncConfig, error) {
	var cfg panelSyncConfig
	var enabled int
	err := s.shop.QueryRowContext(ctx, `SELECT panel_id,automatic_enabled,interval_seconds,timeout_seconds,retry_limit,retry_cooldown_seconds,failure_count,
	coalesce(next_sync_at,''),coalesce(last_attempt_at,''),coalesce(last_success_at,''),status,last_error_code,coalesce(evidence_fresh_until,''),revision
	FROM go_panel_sync_settings WHERE panel_id=?`, panel).Scan(&cfg.PanelID, &enabled, &cfg.IntervalSeconds, &cfg.TimeoutSeconds, &cfg.RetryLimit, &cfg.RetryCooldownSeconds, &cfg.FailureCount,
		&cfg.NextSyncAt, &cfg.LastAttemptAt, &cfg.LastSuccessAt, &cfg.Status, &cfg.LastErrorCode, &cfg.EvidenceFreshUntil, &cfg.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if e := s.shop.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM panels WHERE id=?)`, panel).Scan(&exists); e != nil {
			return cfg, e
		}
		if exists != 1 {
			return cfg, sql.ErrNoRows
		}
		global, e := readGlobalSyncSettings(ctx, s.shop)
		if e != nil {
			return cfg, e
		}
		return panelSyncConfig{PanelID: panel, IntervalSeconds: global.IntervalSeconds, TimeoutSeconds: global.TimeoutSeconds,
			RetryLimit: global.RetryLimit, RetryCooldownSeconds: global.RetryCooldownSeconds, Status: "disabled", Revision: 1}, nil
	}
	cfg.AutomaticEnabled = enabled == 1
	return cfg, err
}

func (s *panelSyncService) ensurePanelConfig(ctx context.Context, panel int64) error {
	if _, err := s.shop.ExecContext(ctx, `INSERT OR IGNORE INTO go_panel_sync_settings(panel_id,interval_seconds,timeout_seconds,retry_limit,retry_cooldown_seconds,updated_at)
		SELECT p.id,g.interval_seconds,g.timeout_seconds,g.retry_limit,g.retry_cooldown_seconds,'' FROM panels p CROSS JOIN go_sync_global_settings g WHERE p.id=? AND g.id=1`, panel); err != nil {
		return err
	}
	var exists int
	if err := s.shop.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM go_panel_sync_settings WHERE panel_id=?)`, panel).Scan(&exists); err != nil {
		return err
	}
	if exists != 1 {
		return sql.ErrNoRows
	}
	return nil
}

func readGlobalSyncSettings(ctx context.Context, db *sql.DB) (globalSyncSettings, error) {
	var out globalSyncSettings
	var enabled int
	err := db.QueryRowContext(ctx, `SELECT automatic_enabled,interval_seconds,timeout_seconds,retry_limit,retry_cooldown_seconds,max_concurrency
	FROM go_sync_global_settings WHERE id=1`).Scan(&enabled, &out.IntervalSeconds, &out.TimeoutSeconds, &out.RetryLimit, &out.RetryCooldownSeconds, &out.MaxConcurrency)
	out.AutomaticEnabled = enabled == 1
	return out, err
}

func syncErrorCode(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, errPanelRateLimited):
		return "rate_limited"
	case errors.Is(err, errPanelAuth):
		return "authentication_failed"
	case errors.Is(err, errPanelTransport):
		return "panel_unavailable"
	case errors.Is(err, errPanelProtocol):
		return "incomplete_response"
	default:
		return "storage_error"
	}
}

func (s *panelSyncService) syncPanel(ctx context.Context, panel int64, trigger string) (panelSyncResult, error) {
	result := panelSyncResult{PanelID: panel, Status: "failed"}
	if panel < 1 || (trigger != "manual" && trigger != "scheduled") {
		return result, errInvalid
	}
	lock := &s.locks[uint64(panel)%uint64(len(s.locks))]
	if !lock.TryLock() {
		return result, errConflict
	}
	defer lock.Unlock()
	now := s.clock()
	if err := s.ensurePanelConfig(ctx, panel); err != nil {
		return result, err
	}
	cfg, err := s.config(ctx, panel)
	if err != nil {
		return result, err
	}
	global, err := readGlobalSyncSettings(ctx, s.shop)
	if err != nil {
		return result, err
	}
	if trigger == "scheduled" && (!global.AutomaticEnabled || !cfg.AutomaticEnabled) {
		result.Status = "disabled"
		return result, nil
	}
	if _, err := readPanel(ctx, s.shop, panel); err != nil {
		return result, err
	}
	started := now.Format(time.RFC3339Nano)
	var historyID int64
	err = financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		row, e := c.ExecContext(ctx, `INSERT INTO go_sync_history(panel_id,trigger,status,started_at) VALUES(?,?,'running',?)`, panel, trigger, started)
		if e != nil {
			return e
		}
		historyID, e = row.LastInsertId()
		if e != nil {
			return e
		}
		_, e = c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET status='running',last_attempt_at=?,last_error_code='',updated_at=? WHERE panel_id=?`, started, started, panel)
		return e
	})
	if err != nil {
		return result, err
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout < 2*time.Second {
		timeout = 8 * time.Second
	}
	readCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := s.cache.get(readCtx, s.panels, panel)
	if err == nil {
		// Manual/scheduled sync starts from a fresh read, never from a stale cache.
		client.readMu.Lock()
		client.readAt = time.Time{}
		client.readRows = nil
		client.readOnline = nil
		client.readMu.Unlock()
	}
	var rows []panelInbound
	var observedAt time.Time
	if err == nil {
		rows, observedAt, err = client.inboundsSnapshot(readCtx)
	}
	if err == nil && (observedAt.IsZero() || observedAt.After(s.clock()) || s.clock().Sub(observedAt) > capacityFreshness) {
		err = errPanelTransport
	}
	complete := err == nil && len(rows) > 0
	clients := make([]syncClientObservation, 0)
	inbounds := make([]syncInboundObservation, 0, len(rows))
	seenInbound := map[int64]bool{}
	for _, row := range rows {
		if row.ID < 1 || seenInbound[row.ID] || row.TotalClients == nil || *row.TotalClients != len(row.clients) {
			complete = false
		}
		seenInbound[row.ID] = true
		count := 0
		if row.TotalClients != nil {
			count = *row.TotalClients
		}
		inbounds = append(inbounds, syncInboundObservation{ID: row.ID, Name: row.Name, Protocol: row.Protocol, Port: row.Port, Enabled: row.Enabled, ClientCount: count, OnlineCount: row.OnlineClients})
		for _, remote := range row.clients {
			if remote.ID == "" || remote.InboundID != row.ID {
				complete = false
			}
			fingerprint := hashText(fmt.Sprintf("%d\x00%s\x00%d", panel, remote.ID, row.ID))
			clients = append(clients, syncClientObservation{UUID: remote.ID, InboundID: row.ID, Email: remote.Name, SubscriptionID: remote.SubscriptionID,
				UploadBytes: remote.UploadBytes, DownloadBytes: remote.DownloadBytes, TotalUsedBytes: remote.UsedBytes, QuotaBytes: remote.QuotaBytes, ExpiryMS: remote.ExpiryMS,
				Enabled: remote.Enabled, Online: remote.Online, Fingerprint: fingerprint})
		}
	}
	if err == nil && !complete {
		err = errPanelProtocol
	}
	if err == nil {
		var onlineSupported bool
		client.readMu.Lock()
		onlineSupported = client.readOnline != nil
		client.readMu.Unlock()
		var capacitySummary *capacityView
		if s.capacity != nil {
			remote, readErr := s.capacity.remote(readCtx, panel)
			if readErr != nil {
				err = readErr
			} else {
				view, viewErr := s.capacity.capacityView(readCtx, remote, false)
				if viewErr != nil {
					err = viewErr
				} else {
					capacitySummary = &view
					for i := range inbounds {
						inbounds[i].Allocatable = remote.ByInbound[inbounds[i].ID].Eligible
					}
				}
			}
		}
		if err == nil {
			capabilities, _ := json.Marshal(map[string]any{"inbound_list": true, "client_identity": true, "client_traffic": len(clients) > 0 && allClientTraffic(clients), "online_identity": onlineSupported, "api_version": "unavailable"})
			inboundJSON, _ := json.Marshal(inbounds)
			conflicts, storeErr := s.storeCompleteSnapshot(readCtx, panel, observedAt, capabilities, inboundJSON, clients, len(inbounds))
			if storeErr != nil {
				err = storeErr
			} else {
				result = panelSyncResult{PanelID: panel, Status: "succeeded", ObservedAt: observedAt.UTC().Format(time.RFC3339Nano), InboundCount: len(inbounds), ClientCount: len(clients), ConflictCount: conflicts, EvidenceFreshUntil: observedAt.Add(capacityFreshness).UTC().Format(time.RFC3339Nano), Capacity: capacitySummary}
			}
		}
	}
	completed := s.clock().Format(time.RFC3339Nano)
	if err != nil {
		status := "failed"
		if errors.Is(err, errPanelProtocol) {
			status = "partial"
			_ = s.recordIncompleteConflict(ctx, panel, s.clock())
		}
		result = panelSyncResult{PanelID: panel, Status: status, ErrorCode: syncErrorCode(err)}
	}
	if finishErr := s.finishSync(ctx, historyID, result, completed, cfg, trigger, global); finishErr != nil {
		return result, finishErr
	}
	if err != nil {
		return result, err
	}
	return result, nil
}

func allClientTraffic(rows []syncClientObservation) bool {
	for _, r := range rows {
		if r.UploadBytes == nil || r.DownloadBytes == nil || r.TotalUsedBytes == nil {
			return false
		}
	}
	return true
}

func (s *panelSyncService) storedCapacityView(ctx context.Context, panel int64, now time.Time) (capacityView, error) {
	if s.capacity == nil {
		return capacityView{}, errPanelTransport
	}
	var stamp, raw, freshness string
	var complete int
	err := s.shop.QueryRowContext(ctx, `SELECT o.observed_at,o.complete,o.inbounds_json,coalesce(x.evidence_fresh_until,'')
		FROM go_panel_sync_observations o JOIN go_panel_sync_settings x ON x.panel_id=o.panel_id WHERE o.panel_id=?`, panel).
		Scan(&stamp, &complete, &raw, &freshness)
	if err != nil {
		return capacityView{}, err
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || complete != 1 || at.After(now) || now.Sub(at) > capacityFreshness {
		return capacityView{}, errPanelTransport
	}
	until, err := time.Parse(time.RFC3339Nano, freshness)
	if err != nil || !now.Before(until) {
		return capacityView{}, errPanelTransport
	}
	var inbounds []syncInboundObservation
	if err := json.Unmarshal([]byte(raw), &inbounds); err != nil || len(inbounds) == 0 {
		return capacityView{}, errPanelProtocol
	}
	remote := remotePanelCapacity{PanelID: panel, ReadAt: at, ByInbound: map[int64]remoteInboundCapacity{}, PanelIDs: map[string]bool{}}
	for _, inbound := range inbounds {
		if inbound.ID < 1 || inbound.ClientCount < 0 {
			return capacityView{}, errPanelProtocol
		}
		remote.ByInbound[inbound.ID] = remoteInboundCapacity{Count: inbound.ClientCount, Eligible: inbound.Allocatable,
			IDs: map[string]bool{}, Emails: map[string]bool{}, EmailIDs: map[string]string{}}
	}
	rows, err := s.shop.QueryContext(ctx, `SELECT client_uuid,inbound_id,email FROM go_panel_client_observations WHERE panel_id=?`, panel)
	if err != nil {
		return capacityView{}, err
	}
	for rows.Next() {
		var id, email string
		var inbound int64
		if err := rows.Scan(&id, &inbound, &email); err != nil {
			rows.Close()
			return capacityView{}, err
		}
		entry, ok := remote.ByInbound[inbound]
		if !ok || id == "" || entry.IDs[id] {
			rows.Close()
			return capacityView{}, errPanelProtocol
		}
		entry.IDs[id] = true
		remote.PanelIDs["uuid:"+id] = true
		if email != "" {
			name := strings.ToLower(strings.TrimSpace(email))
			if entry.Emails[name] {
				rows.Close()
				return capacityView{}, errPanelProtocol
			}
			entry.Emails[name] = true
			entry.EmailIDs[name] = id
		}
		remote.ByInbound[inbound] = entry
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return capacityView{}, err
	}
	if err := rows.Close(); err != nil {
		return capacityView{}, err
	}
	for _, inbound := range inbounds {
		if len(remote.ByInbound[inbound.ID].IDs) != inbound.ClientCount {
			return capacityView{}, errPanelProtocol
		}
	}
	return s.capacity.capacityView(ctx, remote, false)
}

func (s *panelSyncService) finishSync(ctx context.Context, history int64, result panelSyncResult, completed string, cfg panelSyncConfig, trigger string, global globalSyncSettings) error {
	now := s.clock()
	status := result.Status
	if status == "" {
		status = "failed"
	}
	interval := cfg.IntervalSeconds
	if interval < 60 {
		interval = global.IntervalSeconds
	}
	if interval < 60 {
		interval = 900
	}
	delay := time.Duration(interval) * time.Second
	failureCount := 0
	if status == "failed" || status == "partial" {
		failureCount = cfg.FailureCount + 1
		if failureCount <= cfg.RetryLimit {
			backoff := time.Duration(cfg.RetryCooldownSeconds) * time.Second * time.Duration(1<<min(failureCount-1, 8))
			maxBackoff := 24 * time.Hour
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			delay = backoff
		} else {
			delay = time.Duration(max(interval, cfg.RetryCooldownSeconds)) * time.Second
		}
		delay = jitterPanelSyncDelay(delay, time.Duration(cfg.RetryCooldownSeconds)*time.Second)
	}
	next := now.Add(delay).UTC().Format(time.RFC3339Nano)
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, `UPDATE go_sync_history SET status=?,completed_at=?,inbound_count=?,client_count=?,conflict_count=?,error_code=? WHERE id=? AND status='running'`, status, completed, result.InboundCount, result.ClientCount, result.ConflictCount, result.ErrorCode, history); err != nil {
			return err
		}
		var enabled int
		if err := c.QueryRowContext(ctx, `SELECT g.automatic_enabled*x.automatic_enabled FROM go_sync_global_settings g JOIN go_panel_sync_settings x ON x.panel_id=? WHERE g.id=1`, result.PanelID).Scan(&enabled); err != nil {
			return err
		}
		if enabled != 1 {
			lastSuccess := any(nil)
			freshness := any(nil)
			failure := failureCount
			lastError := result.ErrorCode
			if status == "succeeded" {
				lastSuccess = completed
				freshness = result.EvidenceFreshUntil
				failure = 0
				lastError = ""
			}
			if _, err := c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET status='disabled',last_success_at=coalesce(?,last_success_at),next_sync_at=NULL,failure_count=?,last_error_code=?,evidence_fresh_until=coalesce(?,CASE WHEN ?='succeeded' THEN evidence_fresh_until ELSE NULL END),updated_at=? WHERE panel_id=?`, lastSuccess, failure, lastError, freshness, status, completed, result.PanelID); err != nil {
				return err
			}
		} else if status == "succeeded" {
			if _, err := c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET status='succeeded',last_success_at=?,next_sync_at=?,failure_count=0,last_error_code='',evidence_fresh_until=?,updated_at=? WHERE panel_id=?`, completed, next, result.EvidenceFreshUntil, completed, result.PanelID); err != nil {
				return err
			}
		} else if _, err := c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET status=?,next_sync_at=?,failure_count=?,last_error_code=?,evidence_fresh_until=NULL,updated_at=? WHERE panel_id=?`, status, next, failureCount, result.ErrorCode, completed, result.PanelID); err != nil {
			return err
		}
		// Keep operational history bounded while retaining any in-flight records.
		_, err := c.ExecContext(ctx, `DELETE FROM go_sync_history WHERE panel_id=? AND status!='running' AND id NOT IN (SELECT id FROM go_sync_history WHERE panel_id=? ORDER BY id DESC LIMIT 1000)`, result.PanelID, result.PanelID)
		return err
	})
}

func jitterPanelSyncDelay(base, minimum time.Duration) time.Duration {
	if base < 0 {
		base = 0
	}
	if minimum < 0 {
		minimum = 0
	}
	// Keep retries spread across panels/processes while retaining a hard 24h cap.
	percent := 80 + rand.Intn(41)
	delay := base * time.Duration(percent) / 100
	if delay < minimum {
		delay = minimum
	}
	if delay > 24*time.Hour {
		delay = 24 * time.Hour
	}
	return delay
}

func (s *panelSyncService) storeCompleteSnapshot(ctx context.Context, panel int64, at time.Time, capabilities, inboundJSON []byte, clients []syncClientObservation, inbounds int) (int, error) {
	stamp := at.UTC().Format(time.RFC3339Nano)
	managed, expected, err := s.managedClients(ctx, panel, at)
	if err != nil {
		return 0, err
	}
	previous := map[string]syncClientObservation{}
	previousInbounds := map[int64]syncInboundObservation{}
	rows, err := s.shop.QueryContext(ctx, `SELECT client_uuid,inbound_id,email,subscription_id,upload_bytes,download_bytes,total_used_bytes,quota_bytes,expiry_ms,enabled,online_state,identity_fingerprint FROM go_panel_client_observations WHERE panel_id=?`, panel)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var x syncClientObservation
		var up, down, used, quota, expiry sql.NullInt64
		var enabled sql.NullInt64
		if err := rows.Scan(&x.UUID, &x.InboundID, &x.Email, &x.SubscriptionID, &up, &down, &used, &quota, &expiry, &enabled, &x.Online, &x.Fingerprint); err != nil {
			rows.Close()
			return 0, err
		}
		if up.Valid {
			x.UploadBytes = &up.Int64
		}
		if down.Valid {
			x.DownloadBytes = &down.Int64
		}
		if used.Valid {
			x.TotalUsedBytes = &used.Int64
		}
		if quota.Valid {
			x.QuotaBytes = &quota.Int64
		}
		if expiry.Valid {
			x.ExpiryMS = &expiry.Int64
		}
		if enabled.Valid {
			v := enabled.Int64 == 1
			x.Enabled = &v
		}
		previous[x.UUID+"\x00"+strconv.FormatInt(x.InboundID, 10)] = x
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	var previousJSON string
	if err := s.shop.QueryRowContext(ctx, `SELECT inbounds_json FROM go_panel_sync_observations WHERE panel_id=? AND complete=1`, panel).Scan(&previousJSON); err == nil {
		var old []syncInboundObservation
		if json.Unmarshal([]byte(previousJSON), &old) == nil {
			for _, item := range old {
				previousInbounds[item.ID] = item
			}
		}
	}
	current := map[string]bool{}
	conflicts := []syncConflictInput{}
	unmanagedByInbound := map[int64]int{}
	currentInbounds := map[int64]bool{}
	var currentJSON []syncInboundObservation
	if err := json.Unmarshal(inboundJSON, &currentJSON); err != nil {
		return 0, errPanelProtocol
	}
	for _, inbound := range currentJSON {
		currentInbounds[inbound.ID] = true
		if old, ok := previousInbounds[inbound.ID]; ok && old.ClientCount != inbound.ClientCount {
			conflicts = append(conflicts, syncConflictInput{hashText(fmt.Sprintf("%d\x00inbound\x00%d", panel, inbound.ID)), inbound.ID, "capacity_changed", "warning", `{"field":"observed_client_count_changed"}`})
		}
	}
	for id := range previousInbounds {
		if !currentInbounds[id] {
			conflicts = append(conflicts, syncConflictInput{hashText(fmt.Sprintf("%d\x00inbound\x00%d", panel, id)), id, "inbound_missing", "critical", `{"evidence":"missing_from_complete_snapshot"}`})
		}
	}
	for _, x := range clients {
		key := x.UUID + "\x00" + strconv.FormatInt(x.InboundID, 10)
		current[key] = true
		want, managedID := expected[x.UUID]
		if !managedID {
			if managed[x.Email] {
				conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "identity_changed", "critical", `{"field":"email_reused_by_different_uuid"}`})
			} else {
				unmanagedByInbound[x.InboundID]++
			}
		}
		if old, ok := previous[key]; ok {
			if old.TotalUsedBytes != nil && x.TotalUsedBytes != nil && *x.TotalUsedBytes < *old.TotalUsedBytes {
				conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "traffic_reset", "warning", `{"field":"traffic_counter_decreased"}`})
			}
		} else if managedID {
			conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "identity_changed", "critical", `{"evidence":"managed_uuid_on_new_inbound"}`})
		}
		if managedID {
			if want.Client.Email != x.Email || want.Client.SubID != "" && want.Client.SubID != x.SubscriptionID {
				conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "identity_changed", "critical", `{"field":"managed_identity_mismatch"}`})
			}
			if want.InboundID > 0 && want.InboundID != x.InboundID {
				conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "identity_changed", "critical", `{"field":"managed_inbound_mismatch"}`})
			}
			if !want.PendingOperation {
				if want.Client.ExpiryMS > 0 && x.ExpiryMS != nil && *x.ExpiryMS != want.Client.ExpiryMS {
					conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "expiry_changed", "warning", `{"field":"expiry_mismatch"}`})
				}
				if x.QuotaBytes != nil && *x.QuotaBytes != want.Client.QuotaBytes {
					conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "quota_changed", "warning", `{"field":"quota_mismatch"}`})
				}
				if x.Enabled != nil && *x.Enabled != want.Enabled {
					conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "enabled_changed", "warning", `{"field":"enabled_mismatch"}`})
				}
			}
		}
		if x.UploadBytes != nil && x.DownloadBytes != nil && x.TotalUsedBytes == nil {
			conflicts = append(conflicts, syncConflictInput{x.Fingerprint, x.InboundID, "traffic_anomaly", "warning", `{"field":"invalid_or_overflowing_traffic_counter"}`})
		}
	}
	for inbound, count := range unmanagedByInbound {
		details, _ := json.Marshal(map[string]any{"evidence": "complete_remote_observation", "count": count})
		conflicts = append(conflicts, syncConflictInput{hashText(fmt.Sprintf("%d\x00unmanaged\x00%d", panel, inbound)), inbound, "unmanaged_client", "info", string(details)})
	}
	for _, want := range expected {
		if want.PendingOperation {
			continue
		}
		found := false
		for _, x := range clients {
			if x.UUID == want.Client.ID {
				found = true
				break
			}
		}
		if !found {
			inbound := int64(0)
			for _, old := range previous {
				if old.UUID == want.Client.ID {
					inbound = old.InboundID
					break
				}
			}
			fingerprint := hashText(fmt.Sprintf("%d\x00%s\x00%d", panel, want.Client.ID, inbound))
			conflicts = append(conflicts, syncConflictInput{fingerprint, inbound, "managed_client_missing", "critical", `{"evidence":"missing_from_complete_snapshot"}`})
		}
	}
	_ = current
	// A complete response is required before replacing observations or recording
	// absent clients. This transaction never changes financial/key records.
	err = financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		// The observation timestamp is assigned when the remote snapshot is read.
		// Never let a delayed or clock-regressed snapshot replace newer evidence
		// or resolve conflicts that were only absent from the older observation.
		var priorStamp string
		if e := c.QueryRowContext(ctx, `SELECT observed_at FROM go_panel_sync_observations WHERE panel_id=?`, panel).Scan(&priorStamp); e == nil {
			prior, parseErr := time.Parse(time.RFC3339Nano, priorStamp)
			if parseErr != nil || !at.UTC().After(prior) {
				return errConflict
			}
		} else if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if _, e := c.ExecContext(ctx, `DELETE FROM go_panel_client_observations WHERE panel_id=?`, panel); e != nil {
			return e
		}
		for _, x := range clients {
			var up, down, used, quota, expiry, enabled any
			if x.UploadBytes != nil {
				up = *x.UploadBytes
			}
			if x.DownloadBytes != nil {
				down = *x.DownloadBytes
			}
			if x.TotalUsedBytes != nil {
				used = *x.TotalUsedBytes
			}
			if x.QuotaBytes != nil {
				quota = *x.QuotaBytes
			}
			if x.ExpiryMS != nil {
				expiry = *x.ExpiryMS
			}
			if x.Enabled != nil {
				if *x.Enabled {
					enabled = 1
				} else {
					enabled = 0
				}
			}
			if _, e := c.ExecContext(ctx, `INSERT INTO go_panel_client_observations(panel_id,client_uuid,inbound_id,email,subscription_id,upload_bytes,download_bytes,total_used_bytes,quota_bytes,expiry_ms,enabled,online_state,identity_fingerprint,observed_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, panel, x.UUID, x.InboundID, x.Email, x.SubscriptionID, up, down, used, quota, expiry, enabled, x.Online, x.Fingerprint, stamp); e != nil {
				return e
			}
		}
		if _, e := c.ExecContext(ctx, `INSERT INTO go_panel_sync_observations(panel_id,observed_at,complete,api_version,capabilities_json,inbounds_json,client_count,managed_client_count) VALUES(?,?,1,'',?,?,?,?) ON CONFLICT(panel_id) DO UPDATE SET observed_at=excluded.observed_at,complete=1,api_version='',capabilities_json=excluded.capabilities_json,inbounds_json=excluded.inbounds_json,client_count=excluded.client_count,managed_client_count=excluded.managed_client_count`, panel, stamp, string(capabilities), string(inboundJSON), len(clients), countManagedClients(clients, expected, managed)); e != nil {
			return e
		}
		for _, conflict := range conflicts {
			if e := upsertSyncConflict(ctx, c, panel, conflict, stamp); e != nil {
				return e
			}
		}
		_, e := c.ExecContext(ctx, `UPDATE go_sync_conflicts SET state='resolved',resolved_at=? WHERE panel_id=? AND state='open' AND last_seen<?`, stamp, panel, stamp)
		if e == nil {
			_, e = c.ExecContext(ctx, `DELETE FROM go_sync_conflicts WHERE panel_id=? AND state='resolved' AND id NOT IN (SELECT id FROM go_sync_conflicts WHERE panel_id=? AND state='resolved' ORDER BY id DESC LIMIT 5000)`, panel, panel)
		}
		return e
	})
	if err != nil {
		return 0, err
	}
	_ = inbounds
	return len(conflicts), nil
}

func (s *panelSyncService) recordIncompleteConflict(ctx context.Context, panel int64, now time.Time) error {
	stamp := now.UTC().Format(time.RFC3339Nano)
	x := syncConflictInput{hashText(fmt.Sprintf("%d\x00incomplete", panel)), 0, "incomplete_observation", "warning", `{"evidence":"response_incomplete_or_unreliable"}`}
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error { return upsertSyncConflict(ctx, c, panel, x, stamp) })
}

type syncConflictInput struct {
	fingerprint             string
	inbound                 int64
	kind, severity, details string
}

func upsertSyncConflict(ctx context.Context, c *sql.Conn, panel int64, x syncConflictInput, stamp string) error {
	_, err := c.ExecContext(ctx, `INSERT INTO go_sync_conflicts(panel_id,identity_fingerprint,inbound_id,kind,severity,state,details_json,first_seen,last_seen,occurrences)
	VALUES(?,?,?,?,?,'open',?,?,?,1) ON CONFLICT(panel_id,identity_fingerprint,inbound_id,kind,state) DO UPDATE SET severity=excluded.severity,details_json=excluded.details_json,last_seen=excluded.last_seen,occurrences=go_sync_conflicts.occurrences+1,resolved_at=NULL`, panel, x.fingerprint, x.inbound, x.kind, x.severity, x.details, stamp, stamp)
	return err
}

func (s *panelSyncService) managedClients(ctx context.Context, panel int64, observedAt time.Time) (map[string]bool, map[string]syncManagedClient, error) {
	ids := map[string]bool{}
	expected := map[string]syncManagedClient{}
	stamp := observedAt.UTC().Format(time.RFC3339Nano)
	queries := []string{`SELECT o.client_info,o.key_enabled,EXISTS(SELECT 1 FROM key_renewals r WHERE r.key_kind='o' AND r.key_id=o.id AND (r.status IN ('pending','reserved','processing','recovery','reconciliation_required') OR r.resolved_at>?)),o.inbound_id FROM orders o WHERE o.panel_id=? AND o.status='completed' AND o.deleted_at IS NULL AND o.client_info IS NOT NULL AND NOT EXISTS(SELECT 1 FROM go_provisioning_operations p WHERE p.order_id=o.id AND p.updated_at>?)`, `SELECT f.client_info,f.key_enabled,EXISTS(SELECT 1 FROM key_renewals r WHERE r.key_kind='f' AND r.key_id=f.id AND (r.status IN ('pending','reserved','processing','recovery','reconciliation_required') OR r.resolved_at>?)),f.inbound_id FROM free_keys f WHERE f.panel_id=? AND f.deleted_at IS NULL AND f.client_info IS NOT NULL AND NOT EXISTS(SELECT 1 FROM go_free_key_operations p WHERE p.free_key_id=f.id AND p.updated_at>?)`}
	for _, q := range queries {
		rows, err := s.shop.QueryContext(ctx, q, stamp, panel, stamp)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var raw string
			var enabled, pending int
			var inbound int64
			var saved issuedClient
			if err := rows.Scan(&raw, &enabled, &pending, &inbound); err != nil {
				rows.Close()
				return nil, nil, err
			}
			if json.Unmarshal([]byte(raw), &saved) != nil || saved.ID == "" {
				continue
			}
			ids[saved.Email] = true
			expected[saved.ID] = syncManagedClient{Client: saved, InboundID: inbound, Enabled: enabled == 1, PendingOperation: pending == 1}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, nil, err
		}
		rows.Close()
	}
	for _, q := range []string{`SELECT client_id,client_email,subscription_id,target_expiry_ms,inbound_id FROM go_provisioning_operations WHERE panel_id=? AND (state IN ('reserved','working','unknown') OR (state='completed' AND updated_at>?))`, `SELECT client_id,client_email,subscription_id,expiry_ms,inbound_id FROM go_free_key_operations WHERE panel_id=? AND (state IN ('reserved','working','unknown') OR (state='completed' AND updated_at>?))`} {
		rows, err := s.shop.QueryContext(ctx, q, panel, stamp)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var id, email, sub string
			var expiry, inbound int64
			if err := rows.Scan(&id, &email, &sub, &expiry, &inbound); err != nil {
				rows.Close()
				return nil, nil, err
			}
			if id != "" {
				ids[email] = true
				expected[id] = syncManagedClient{Client: issuedClient{ID: id, Email: email, SubID: sub, ExpiryMS: expiry}, InboundID: inbound, PendingOperation: true}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, nil, err
		}
		rows.Close()
	}
	return ids, expected, nil
}
func countManagedClients(clients []syncClientObservation, expected map[string]syncManagedClient, emails map[string]bool) int {
	n := 0
	for _, x := range clients {
		if _, ok := expected[x.UUID]; ok || emails[x.Email] {
			n++
		}
	}
	return n
}

func (s *panelSyncService) run(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	var wg sync.WaitGroup
	sem := make(chan struct{}, 2)
	inflight := map[int64]bool{}
	var mu sync.Mutex
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-ticker.C:
			global, err := readGlobalSyncSettings(ctx, s.shop)
			if err != nil || !global.AutomaticEnabled {
				continue
			}
			rows, err := s.shop.QueryContext(ctx, `SELECT p.id,coalesce(x.next_sync_at,'') FROM panels p JOIN go_panel_sync_settings x ON x.panel_id=p.id WHERE p.enabled=1 AND x.automatic_enabled=1 ORDER BY p.id`)
			if err != nil {
				continue
			}
			type duePanel struct {
				id   int64
				next string
			}
			due := []duePanel{}
			now := s.clock()
			for rows.Next() {
				var p duePanel
				if rows.Scan(&p.id, &p.next) == nil {
					scheduled := true
					if p.next != "" {
						at, e := time.Parse(time.RFC3339Nano, p.next)
						scheduled = e == nil && !now.Before(at)
					}
					if scheduled {
						due = append(due, p)
					}
				}
			}
			rows.Close()
			for _, p := range due {
				mu.Lock()
				if inflight[p.id] || len(sem) >= global.MaxConcurrency {
					mu.Unlock()
					continue
				}
				inflight[p.id] = true
				mu.Unlock()
				select {
				case sem <- struct{}{}:
					wg.Add(1)
					go func(id int64) {
						defer wg.Done()
						defer func() { <-sem; mu.Lock(); delete(inflight, id); mu.Unlock() }()
						_, _ = s.syncPanel(ctx, id, "scheduled")
					}(p.id)
				default:
					mu.Lock()
					delete(inflight, p.id)
					mu.Unlock()
				}
			}
		}
	}
}

func parseSyncBool(raw string) (bool, bool) {
	v, err := strconv.Atoi(raw)
	return v == 1, err == nil && (v == 0 || v == 1)
}
func syncStatusCode(err error) int {
	switch {
	case errors.Is(err, errInvalid):
		return http.StatusBadRequest
	case errors.Is(err, errConflict):
		return http.StatusConflict
	case errors.Is(err, sql.ErrNoRows):
		return http.StatusNotFound
	case errors.Is(err, errPanelRateLimited):
		return http.StatusTooManyRequests
	case errors.Is(err, errPanelAuth), errors.Is(err, errPanelTransport), errors.Is(err, errPanelProtocol):
		return http.StatusBadGateway
	default:
		return http.StatusServiceUnavailable
	}
}
func syncError(w http.ResponseWriter, err error) {
	status := syncStatusCode(err)
	message := "panel synchronization unavailable"
	if status == http.StatusConflict {
		message = "synchronization already running or recently requested"
	} else if status == http.StatusBadRequest {
		message = "invalid synchronization request"
	} else if status == http.StatusNotFound {
		message = "panel unavailable"
	}
	http.Error(w, message, status)
}
func syncAudit(ctx context.Context, c *sql.Conn, security securityStore, token string, panel int64, action string, now time.Time) error {
	actor, username, err := mutationActor(ctx, security, token, now)
	if err != nil {
		return errPanelAuth
	}
	_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,created_at) VALUES(?,NULL,?,?,?, ?,?)`, panel, actor.ID, username, actor.Role, "panel_sync:"+action, now.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *panelSyncService) updateSettings(ctx context.Context, security securityStore, token string, panel int64, global *globalSyncSettings, local *panelSyncConfig, now time.Time) error {
	if global != nil && (global.IntervalSeconds < 60 || global.IntervalSeconds > 86400 || global.TimeoutSeconds < 2 || global.TimeoutSeconds > 30 || global.RetryLimit < 0 || global.RetryLimit > 8 || global.RetryCooldownSeconds < 15 || global.RetryCooldownSeconds > 3600 || global.MaxConcurrency < 1 || global.MaxConcurrency > 2) {
		return errInvalid
	}
	if local != nil && (local.IntervalSeconds < 60 || local.IntervalSeconds > 86400 || local.TimeoutSeconds < 2 || local.TimeoutSeconds > 30 || local.RetryLimit < 0 || local.RetryLimit > 8 || local.RetryCooldownSeconds < 15 || local.RetryCooldownSeconds > 3600) {
		return errInvalid
	}
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		if global != nil {
			stamp := now.UTC().Format(time.RFC3339Nano)
			if _, err := c.ExecContext(ctx, `UPDATE go_sync_global_settings SET automatic_enabled=?,interval_seconds=?,timeout_seconds=?,retry_limit=?,retry_cooldown_seconds=?,max_concurrency=?,updated_at=? WHERE id=1`, boolInt(global.AutomaticEnabled), global.IntervalSeconds, global.TimeoutSeconds, global.RetryLimit, global.RetryCooldownSeconds, global.MaxConcurrency, stamp); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET interval_seconds=?,timeout_seconds=?,retry_limit=?,retry_cooldown_seconds=? WHERE updated_at=''`, global.IntervalSeconds, global.TimeoutSeconds, global.RetryLimit, global.RetryCooldownSeconds); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET status=CASE WHEN status='running' THEN 'running' WHEN ?=0 OR automatic_enabled=0 THEN 'disabled' WHEN status='disabled' THEN 'idle' ELSE status END,
				next_sync_at=CASE WHEN ?=0 OR automatic_enabled=0 THEN NULL WHEN next_sync_at IS NULL OR status='disabled' THEN ? ELSE next_sync_at END WHERE 1=1`, boolInt(global.AutomaticEnabled), boolInt(global.AutomaticEnabled), stamp); err != nil {
				return err
			}
			return syncAudit(ctx, c, security, token, 0, "global_settings_changed", now)
		}
		if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_panel_sync_settings(panel_id,interval_seconds,timeout_seconds,retry_limit,retry_cooldown_seconds,updated_at)
			SELECT p.id,g.interval_seconds,g.timeout_seconds,g.retry_limit,g.retry_cooldown_seconds,'' FROM panels p CROSS JOIN go_sync_global_settings g WHERE p.id=? AND g.id=1`, panel); err != nil {
			return err
		}
		var exists int
		if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM panels WHERE id=?)", panel).Scan(&exists); err != nil || exists != 1 {
			if err != nil {
				return err
			}
			return sql.ErrNoRows
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		_, err := c.ExecContext(ctx, `UPDATE go_panel_sync_settings SET automatic_enabled=?,interval_seconds=?,timeout_seconds=?,retry_limit=?,retry_cooldown_seconds=?,revision=revision+1,
			status=CASE WHEN status='running' THEN 'running' WHEN ?=0 OR (SELECT automatic_enabled FROM go_sync_global_settings WHERE id=1)=0 THEN 'disabled' WHEN status='disabled' THEN 'idle' ELSE status END,
			next_sync_at=CASE WHEN ?=0 OR (SELECT automatic_enabled FROM go_sync_global_settings WHERE id=1)=0 THEN NULL WHEN next_sync_at IS NULL OR status='disabled' THEN ? ELSE next_sync_at END,
			updated_at=? WHERE panel_id=?`, boolInt(local.AutomaticEnabled), local.IntervalSeconds, local.TimeoutSeconds, local.RetryLimit, local.RetryCooldownSeconds, boolInt(local.AutomaticEnabled), boolInt(local.AutomaticEnabled), stamp, stamp, panel)
		if err != nil {
			return err
		}
		return syncAudit(ctx, c, security, token, panel, "panel_settings_changed", now)
	})
}

func (s *panelSyncService) manualRateLimit(ctx context.Context, panel int64, security securityStore, token string, now time.Time) error {
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		if _, _, err := mutationActor(ctx, security, token, now); err != nil {
			return errPanelAuth
		}
		var last sql.NullString
		if err := c.QueryRowContext(ctx, `SELECT max(started_at) FROM go_sync_history WHERE panel_id=? AND trigger='manual'`, panel).Scan(&last); err != nil {
			return err
		}
		if last.Valid {
			at, err := time.Parse(time.RFC3339Nano, last.String)
			if err == nil && now.Sub(at) < 30*time.Second {
				return errConflict
			}
		}
		return syncAudit(ctx, c, security, token, panel, "manual_requested", now)
	})
}

func syncPanelID(raw string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id < 1 {
		return 0, errInvalid
	}
	return id, nil
}
