package main

import (
	"context"
	"database/sql"
	"time"
)

// A stop and release can both commit while a capacity read is in flight.
// Match the durable control revision again at dispatch, inside BEGIN IMMEDIATE.
type releaseCheck struct {
	force    bool
	revision int64
	remote   remotePanelCapacity
}

func emergencyRevision(ctx context.Context, d schemaReader, panel int64) (int64, error) {
	var version int
	if e := d.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil || version < 23 {
		return 0, e
	}
	var revision int64
	e := d.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM emergency_events WHERE scope IN (0,?)", panel).Scan(&revision)
	return revision, e
}
func (s *capacityService) afterRelease(ctx context.Context, panel int64, force ...bool) (releaseCheck, error) {
	var v releaseCheck
	v.force = len(force) > 0 && force[0]
	rev, e := emergencyRevision(ctx, s.shop, panel)
	if e != nil || (rev == 0 && !v.force) {
		return v, e
	}
	if e = emergencyGuard(ctx, s.shop, panel); e != nil {
		return v, e
	}
	v.revision = rev
	if s.read == nil && s.cache != nil {
		client, err := s.cache.get(ctx, s.panels, panel)
		if err != nil {
			return v, errCapacityUnavailable
		}
		client.readMu.Lock()
		client.readAt = time.Time{}
		client.readMu.Unlock()
	}
	started := time.Now()
	v.remote, e = s.remote(ctx, panel)
	if e != nil || v.remote.PanelID != panel || v.remote.ReadAt.Before(started) {
		return v, errCapacityUnavailable
	}
	return v, nil
}

func (v releaseCheck) verify(ctx context.Context, c *sql.Conn, op provisionOperation) error {
	rev, e := emergencyRevision(ctx, c, op.PanelID)
	if e != nil {
		return e
	}
	if rev != v.revision {
		return errConflict
	}
	if rev == 0 && !v.force {
		return nil
	}
	if e = emergencyGuard(ctx, c, op.PanelID); e != nil {
		return e
	}
	r := v.remote
	age := time.Since(r.ReadAt)
	if age < 0 || age > capacityFreshness || r.PanelID != op.PanelID || !r.ByInbound[op.InboundID].Eligible || reservationMatches(r, op.InboundID, op.ClientID, op.Email) {
		return errCapacityUnavailable
	}
	if allowed, e := acceptsNewAllocation(ctx, c, op.PanelID, op.InboundID); e != nil || !allowed {
		return errCapacityUnavailable
	}
	var valid bool
	e = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM capacity_reservations h JOIN panels p ON p.id=h.panel_id
 LEFT JOIN allocation_decisions a ON a.operation_id=h.operation_id
 LEFT JOIN panel_group_assignments g ON g.panel_id=h.panel_id
 LEFT JOIN server_groups s ON s.id=g.group_id
 WHERE p.enabled=1 AND h.operation_id=? AND h.panel_id=? AND h.inbound_id=? AND h.client_id=? AND h.state='reserved'
 AND (a.operation_id IS NULL OR (a.group_id=g.group_id AND s.status='active'))
 AND NOT EXISTS(SELECT 1 FROM users WHERE id=? AND coalesce(blocked_until,'')!='' AND coalesce(julianday(blocked_until),1e8)>julianday('now')))`, op.ID, op.PanelID, op.InboundID, op.ClientID, op.Customer).Scan(&valid)
	if e != nil || !valid {
		return errConflict
	}
	if e = validateCapacitySnapshot(ctx, c, r); e != nil {
		return e
	}
	usage, e := capacityUsageTx(ctx, c, r, false)
	if e != nil || usage.PanelReserved < 1 || usage.InboundHeld[op.InboundID] < 1 {
		return errCapacityUnavailable
	}
	// Count our own existing hold exactly once without updating or releasing it.
	usage.PanelReserved--
	usage.InboundHeld[op.InboundID]--
	return checkCapacityLimits(ctx, c, r, op.InboundID, usage)
}
