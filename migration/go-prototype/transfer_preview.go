package main

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

const transferExecutionCapability = false
const maxTransferRecommendationPanels = 24

type transferKeySnapshot struct {
	Key             managedCleanupKey
	CustomerName    string
	SourceGroupID   int64
	SourceGroupName string
	SourceGroupMode string
	PlanName        string
	QuotaGB         string
	ValidityDays    int64
	DeviceLimit     int64
	PriceMMK        int64
}

type transferCapacityPreview struct {
	Status     string           `json:"status"`
	Fresh      bool             `json:"fresh"`
	ObservedAt string           `json:"observed_at,omitempty"`
	MaxClients int              `json:"max_clients,omitempty"`
	Actual     int              `json:"actual_clients,omitempty"`
	Reserved   int              `json:"reserved_clients,omitempty"`
	Available  int              `json:"available_clients,omitempty"`
	Full       bool             `json:"full,omitempty"`
	Inbound    *inboundCapacity `json:"inbound,omitempty"`
}

type transferDestinationPreview struct {
	PanelID                  int64                   `json:"panel_id"`
	PanelName                string                  `json:"panel_name"`
	InboundID                int64                   `json:"inbound_id"`
	InboundName              string                  `json:"inbound_name,omitempty"`
	GroupID                  int64                   `json:"group_id"`
	GroupName                string                  `json:"group_name"`
	Protocol                 string                  `json:"protocol,omitempty"`
	Availability             string                  `json:"availability"`
	Compatibility            string                  `json:"compatibility"`
	Warnings                 []string                `json:"warnings"`
	Capacity                 transferCapacityPreview `json:"capacity"`
	ConnectionURLPreservable bool                    `json:"connection_url_preservable"`
	CustomerActionRequired   bool                    `json:"customer_action_required"`
	Recommended              bool                    `json:"recommended"`
	BlockingReasons          []string                `json:"blocking_reasons"`
}

type transferPreview struct {
	ExecutionEnabled         bool                         `json:"execution_enabled"`
	ExecutionReason          string                       `json:"execution_reason"`
	KeyKind                  string                       `json:"key_kind"`
	KeyID                    int64                        `json:"key_id"`
	CustomerID               int64                        `json:"customer_id"`
	CustomerName             string                       `json:"customer_name"`
	ClientFingerprint        string                       `json:"client_fingerprint"`
	PlanName                 string                       `json:"plan_name,omitempty"`
	PlanQuotaGB              string                       `json:"plan_quota_gb,omitempty"`
	PlanValidityDays         int64                        `json:"plan_validity_days,omitempty"`
	HistoricalPriceMMK       int64                        `json:"historical_price_mmk,omitempty"`
	SourcePanelID            int64                        `json:"source_panel_id"`
	SourcePanelName          string                       `json:"source_panel_name"`
	SourceInboundID          int64                        `json:"source_inbound_id"`
	SourceGroupID            int64                        `json:"source_group_id"`
	SourceGroupName          string                       `json:"source_group_name"`
	SourceGroupStatus        string                       `json:"source_group_status"`
	SourceProtocol           string                       `json:"source_protocol"`
	SourceObservedAt         string                       `json:"source_observed_at"`
	UploadBytes              int64                        `json:"upload_bytes"`
	DownloadBytes            int64                        `json:"download_bytes"`
	UsedBytes                int64                        `json:"used_bytes"`
	QuotaBytes               int64                        `json:"quota_bytes"`
	RemainingBytes           *int64                       `json:"remaining_bytes"`
	UnlimitedQuota           bool                         `json:"unlimited_quota"`
	ExpiryMS                 int64                        `json:"expiry_ms"`
	UnlimitedValidity        bool                         `json:"unlimited_validity"`
	DeviceLimit              int64                        `json:"device_limit"`
	SourceEnabled            bool                         `json:"source_enabled"`
	CustomerActionRequired   bool                         `json:"customer_action_required"`
	ConnectionURLPreservable bool                         `json:"connection_url_preservable"`
	PreviewRevision          string                       `json:"preview_revision"`
	BlockingReasons          []string                     `json:"blocking_reasons"`
	Destinations             []transferDestinationPreview `json:"destinations"`
}

func loadTransferKey(ctx context.Context, db schemaReader, kind string, id int64) (transferKeySnapshot, error) {
	var out transferKeySnapshot
	key, err := loadManagedCleanupKey(ctx, db, kind, id)
	if err != nil {
		return out, err
	}
	out.Key = key
	var group int64
	var groupName, groupStatus string
	if kind == "order" {
		err = db.QueryRowContext(ctx, `SELECT coalesce(u.name,''),coalesce(o.server_group_id,a.group_id,0),o.plan,
			coalesce(o.quota_gb,''),coalesce(o.validity_days,0),coalesce(o.device_limit,o.devices,0),coalesce(o.price_mmk,o.amount,0)
			FROM orders o LEFT JOIN users u ON u.id=o.user_id LEFT JOIN panel_group_assignments a ON a.panel_id=o.panel_id
			WHERE o.id=? AND o.user_id=? AND o.panel_id=? AND o.inbound_id=? AND o.status='completed' AND o.deleted_at IS NULL`, id, key.Customer, key.Panel, key.Inbound).
			Scan(&out.CustomerName, &group, &out.PlanName, &out.QuotaGB, &out.ValidityDays, &out.DeviceLimit, &out.PriceMMK)
	} else {
		err = db.QueryRowContext(ctx, `SELECT coalesce(u.name,''),coalesce(g.group_id,a.group_id,0),f.plan,'',coalesce(f.duration_days,0),coalesce(f.devices,0),0
			FROM free_keys f LEFT JOIN users u ON u.id=f.user_id LEFT JOIN free_key_allocation_groups g ON g.free_key_id=f.id
			LEFT JOIN panel_group_assignments a ON a.panel_id=f.panel_id
			WHERE f.id=? AND f.user_id=? AND f.panel_id=? AND f.inbound_id=? AND f.deleted_at IS NULL`, id, key.Customer, key.Panel, key.Inbound).
			Scan(&out.CustomerName, &group, &out.PlanName, &out.QuotaGB, &out.ValidityDays, &out.DeviceLimit, &out.PriceMMK)
	}
	if err != nil {
		return out, err
	}
	if group < 1 {
		return out, errConflict
	}
	if err := db.QueryRowContext(ctx, `SELECT display_name,status FROM server_groups WHERE id=?`, group).Scan(&groupName, &groupStatus); err != nil {
		return out, err
	}
	out.SourceGroupID, out.SourceGroupName, out.SourceGroupMode = group, groupName, groupStatus
	return out, nil
}

func transferKeyBlocked(ctx context.Context, db schemaReader, key managedCleanupKey) ([]string, error) {
	var renewal, cleanup bool
	kind := "o"
	if key.Kind == "free" {
		kind = "f"
	}
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM key_renewals WHERE key_kind=? AND key_id=?
		AND status IN ('pending','reserved','processing','recovery','reconciliation_required','unknown'))`, kind, key.KeyID).Scan(&renewal); err != nil {
		return nil, err
	}
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM key_cleanup_operations WHERE key_kind=? AND key_id=?
		AND state IN ('processing','retry_pending','uncertain','review','deleted'))`, key.Kind, key.KeyID).Scan(&cleanup); err != nil {
		return nil, err
	}
	var reasons []string
	if renewal {
		reasons = append(reasons, "renewal_in_progress")
	}
	if cleanup {
		reasons = append(reasons, "cleanup_interlock")
	}
	return reasons, nil
}

func buildTransferPreview(ctx context.Context, db *sql.DB, panels panelStore, cache *panelReadCache, capacity *capacityService, clock func() time.Time, kind string, keyID, destinationPanel, destinationInbound int64) (transferPreview, int, error) {
	var out transferPreview
	if (kind != "order" && kind != "free") || keyID < 1 || capacity == nil || cache == nil {
		return out, 400, errInvalid
	}
	key, err := loadTransferKey(ctx, db, kind, keyID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, 404, err
		}
		return out, 409, errConflict
	}
	blocked, err := transferKeyBlocked(ctx, db, key.Key)
	if err != nil {
		return out, 503, err
	}
	sourcePanel, err := cache.get(ctx, panels, key.Key.Panel)
	if err != nil {
		return out, 502, errPanelTransport
	}
	source, err := sourcePanel.readClient(ctx, key.Key.Email)
	observed := transferClock(clock)
	if err != nil {
		return out, 502, errPanelProtocol
	}
	if source.ID != key.Key.ClientID || source.Email != key.Key.Email || source.SubID != key.Key.Subscription || len(source.InboundIDs) != 1 || source.InboundIDs[0] != key.Key.Inbound {
		return out, 409, errConflict
	}
	if source.Up < 0 || source.Down < 0 || source.Up > math.MaxInt64-source.Down {
		return out, 502, errPanelProtocol
	}
	used := source.Up + source.Down
	remaining := (*int64)(nil)
	unlimitedQuota := source.Quota == 0
	if !unlimitedQuota {
		value := max(source.Quota-used, 0)
		remaining = &value
	}
	if source.Expiry < 0 || source.Expiry > maximumExpiryMS {
		return out, 502, errPanelProtocol
	}
	sourcePanelRecord, err := readPanel(ctx, panels.db, key.Key.Panel)
	if err != nil {
		return out, 503, err
	}
	fingerprint := hashText(strings.Join([]string{strconv.FormatInt(key.Key.Panel, 10), source.ID, source.Email, source.SubID}, "\x00"))
	out = transferPreview{
		ExecutionEnabled: transferExecutionCapability, ExecutionReason: "conditional_remote_mutation_unavailable",
		KeyKind: kind, KeyID: keyID, CustomerID: key.Key.Customer, CustomerName: key.CustomerName,
		ClientFingerprint: fingerprint, PlanName: key.PlanName, PlanQuotaGB: key.QuotaGB,
		PlanValidityDays: key.ValidityDays, HistoricalPriceMMK: key.PriceMMK,
		SourcePanelID: key.Key.Panel, SourcePanelName: sourcePanelRecord.Name, SourceInboundID: key.Key.Inbound,
		SourceGroupID: key.SourceGroupID, SourceGroupName: key.SourceGroupName, SourceGroupStatus: key.SourceGroupMode,
		SourceProtocol: source.Protocol, SourceObservedAt: observed.UTC().Format(time.RFC3339Nano),
		UploadBytes: source.Up, DownloadBytes: source.Down, UsedBytes: used, QuotaBytes: source.Quota, RemainingBytes: remaining,
		UnlimitedQuota: unlimitedQuota, ExpiryMS: source.Expiry, UnlimitedValidity: source.Expiry == 0,
		DeviceLimit: source.DeviceLimit, SourceEnabled: source.Enabled,
		CustomerActionRequired: true, ConnectionURLPreservable: false,
		BlockingReasons: append([]string(nil), blocked...), Destinations: []transferDestinationPreview{},
	}
	if source.Expiry == 0 {
		out.ExpiryMS = 0
	}
	if !source.Enabled {
		out.BlockingReasons = append(out.BlockingReasons, "source_key_disabled")
	}
	if source.Expiry > 0 && source.Expiry <= observed.UnixMilli() {
		out.BlockingReasons = append(out.BlockingReasons, "source_key_expired")
	}
	if key.SourceGroupMode != "active" {
		out.BlockingReasons = append(out.BlockingReasons, "source_group_not_active")
	}
	if destinationPanel > 0 && destinationInbound < 1 {
		return transferPreview{}, 400, errInvalid
	}
	if destinationInbound > 0 && destinationPanel < 1 {
		return transferPreview{}, 400, errInvalid
	}
	// Use observed values and remote snapshot generations in the revision, not
	// the wall-clock time at which this HTTP request happened. Otherwise a
	// confirmation that immediately revalidates an unchanged preview could
	// never match its revision.
	revisionParts := []string{fingerprint, source.revision(key.Key.Panel), strconv.FormatInt(source.Up, 10), strconv.FormatInt(source.Down, 10), strconv.FormatInt(source.Quota, 10), strconv.FormatInt(source.Expiry, 10), strconv.FormatInt(source.DeviceLimit, 10), strconv.FormatBool(source.Enabled), source.Protocol, strconv.FormatInt(key.SourceGroupID, 10), key.SourceGroupMode, strconv.FormatInt(key.PriceMMK, 10), key.QuotaGB, strconv.FormatInt(key.ValidityDays, 10)}
	panelsList, err := capacity.allocationPanels(ctx, key.SourceGroupID)
	if err != nil {
		return transferPreview{}, 503, err
	}
	if len(panelsList) > maxTransferRecommendationPanels {
		panelsList = panelsList[:maxTransferRecommendationPanels]
	}
	for _, panelID := range panelsList {
		if panelID == key.Key.Panel && destinationPanel == 0 {
			continue
		}
		if destinationPanel > 0 && panelID != destinationPanel {
			continue
		}
		panelRecord, panelErr := readPanel(ctx, panels.db, panelID)
		if panelErr != nil {
			continue
		}
		candidate := transferDestinationPreview{PanelID: panelID, PanelName: panelRecord.Name, GroupID: key.SourceGroupID,
			GroupName: key.SourceGroupName, Availability: "temporarily_unavailable", Compatibility: "unknown",
			Warnings: []string{"connection_transport_security_not_exposed_by_read_adapter"}, BlockingReasons: []string{}}
		if key.SourceGroupMode != "active" {
			candidate.Availability = "paused"
			candidate.BlockingReasons = append(candidate.BlockingReasons, "server_group_not_active")
			out.Destinations = append(out.Destinations, candidate)
			continue
		}
		remote, remoteErr := capacity.remote(ctx, panelID)
		if remoteErr != nil {
			candidate.BlockingReasons = append(candidate.BlockingReasons, "panel_snapshot_unavailable")
			out.Destinations = append(out.Destinations, candidate)
			continue
		}
		now := transferClock(clock)
		if remote.ReadAt.IsZero() || now.Before(remote.ReadAt) || now.Sub(remote.ReadAt) > capacityFreshness {
			candidate.BlockingReasons = append(candidate.BlockingReasons, "panel_snapshot_stale")
			out.Destinations = append(out.Destinations, candidate)
			continue
		}
		view, viewErr := capacity.capacityView(ctx, remote, false)
		if viewErr != nil || !view.Fresh {
			candidate.BlockingReasons = append(candidate.BlockingReasons, "capacity_unavailable")
			out.Destinations = append(out.Destinations, candidate)
			continue
		}
		candidate.Capacity = transferCapacityPreview{Status: "available", Fresh: true, ObservedAt: remote.ReadAt.UTC().Format(time.RFC3339Nano),
			MaxClients: view.EffectivePanelMaximum, Actual: view.ActualClients, Reserved: view.ReservedClients, Available: view.AvailableClients, Full: view.Full}
		if view.AvailableClients < 1 {
			candidate.Availability = "full"
			candidate.Capacity.Status = "full"
			candidate.BlockingReasons = append(candidate.BlockingReasons, "panel_capacity_full")
		}
		remoteClient, remoteErr := cache.get(ctx, panels, panelID)
		if remoteErr != nil {
			candidate.BlockingReasons = append(candidate.BlockingReasons, "panel_unavailable")
			out.Destinations = append(out.Destinations, candidate)
			continue
		}
		inbounds, _, inboundErr := remoteClient.inboundsSnapshot(ctx)
		if inboundErr != nil {
			candidate.BlockingReasons = append(candidate.BlockingReasons, "inbound_snapshot_unavailable")
			out.Destinations = append(out.Destinations, candidate)
			continue
		}
		eligibleInbounds, inboundErr := capacity.allocationInbounds(ctx, panelID, remote)
		if inboundErr != nil {
			candidate.BlockingReasons = append(candidate.BlockingReasons, "inbound_eligibility_unavailable")
			out.Destinations = append(out.Destinations, candidate)
			continue
		}
		matchedInbound := false
		for _, inboundID := range eligibleInbounds {
			if destinationInbound > 0 && inboundID != destinationInbound {
				continue
			}
			var inbound *panelInbound
			for i := range inbounds {
				if inbounds[i].ID == inboundID {
					inbound = &inbounds[i]
					break
				}
			}
			if inbound == nil {
				continue
			}
			matchedInbound = true
			item := candidate
			item.InboundID, item.InboundName, item.Protocol = inbound.ID, inbound.Name, inbound.Protocol
			item.Compatibility = "incompatible"
			item.BlockingReasons = append([]string(nil), candidate.BlockingReasons...)
			item.BlockingReasons = append(item.BlockingReasons, out.BlockingReasons...)
			if inbound.Protocol != source.Protocol || (inbound.Protocol != "vless" && inbound.Protocol != "vmess") {
				item.Availability = "incompatible"
				item.BlockingReasons = append(item.BlockingReasons, "protocol_mismatch")
			} else {
				item.Availability = "available"
				item.Compatibility = "protocol_compatible_transport_unverified"
				item.Warnings = append(item.Warnings, "transport_security_parameters_cannot_be_compared")
			}
			var accept bool
			if err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT accept_new FROM inbound_allocation_controls WHERE panel_id=? AND inbound_id=?),1)`, panelID, inboundID).Scan(&accept); err != nil || !accept {
				item.BlockingReasons = append(item.BlockingReasons, "inbound_not_accepting_allocations")
				if item.Availability == "available" {
					item.Availability = "temporarily_unavailable"
				}
			}
			foundInboundCapacity := false
			for _, cap := range view.Inbounds {
				if cap.InboundID == inboundID {
					foundInboundCapacity = true
					item.Capacity.Inbound = &cap
					if cap.AvailableClients < 1 {
						item.Availability = "full"
						item.Capacity.Status = "full"
						item.BlockingReasons = append(item.BlockingReasons, "inbound_capacity_full")
					}
					break
				}
			}
			if !foundInboundCapacity {
				item.BlockingReasons = append(item.BlockingReasons, "inbound_capacity_unavailable")
				if item.Availability == "available" {
					item.Availability = "temporarily_unavailable"
				}
			}
			if candidate.Availability == "full" && item.Availability == "available" {
				item.Availability = "full"
			}
			if item.Compatibility != "protocol_compatible_transport_unverified" || len(item.BlockingReasons) > 0 {
				item.Recommended = false
			} else {
				// A recommendation is informational only. Execution stays disabled,
				// and the API never suggests that URL or traffic state can be moved.
				item.Recommended = true
			}
			item.ConnectionURLPreservable = false
			item.CustomerActionRequired = true
			revisionParts = append(revisionParts, strconv.FormatInt(panelID, 10), strconv.FormatInt(inboundID, 10), remote.ReadAt.UTC().Format(time.RFC3339Nano), strconv.Itoa(item.Capacity.Available), item.Compatibility)
			out.Destinations = append(out.Destinations, item)
		}
		if !matchedInbound {
			if destinationPanel > 0 {
				return transferPreview{}, 409, errConflict
			}
			candidate.BlockingReasons = append(candidate.BlockingReasons, "eligible_inbound_not_observed")
			out.Destinations = append(out.Destinations, candidate)
		}
	}
	if destinationPanel > 0 && len(out.Destinations) != 1 {
		return transferPreview{}, 409, errConflict
	}
	out.PreviewRevision = hashText(strings.Join(revisionParts, "\x00"))
	return out, 200, nil
}

func transferClock(clock func() time.Time) time.Time {
	if clock != nil {
		return clock().UTC()
	}
	return time.Now().UTC()
}

func transferErrorCode(err error) string {
	switch {
	case errors.Is(err, errInvalid):
		return "invalid_request"
	case errors.Is(err, errConflict):
		return "state_conflict"
	case errors.Is(err, sql.ErrNoRows):
		return "not_found"
	case errors.Is(err, errPanelAuth):
		return "recent_security_verification_required"
	case errors.Is(err, errPanelProtocol):
		return "incomplete_or_unsupported_panel_response"
	default:
		return "panel_or_storage_unavailable"
	}
}
