package main

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"
)

var errAllocationExists = errors.New("operation already has a provisioning target")

// An existing hold belongs to its original workflow, which must recover or
// reconcile it before it can attempt another remote operation.
func checkNewAllocation(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, operationID string) error {
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM capacity_reservations WHERE operation_id=?)", operationID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return errAllocationExists
	}
	return nil
}

// allocateInGroup tries candidates in stable order. The caller's local checkout
// or issuance writes belong in claim, in the same transaction as the hold.
func (s *capacityService) allocateInGroup(ctx context.Context, groupID int64, operationID, clientID, email string, claim func(*sql.Conn, int64, int64) error) error {
	if groupID < 1 || operationID == "" || clientID == "" || claim == nil {
		return errInvalid
	}
	if err := checkNewAllocation(ctx, s.shop, operationID); err != nil {
		return err
	}
	panels, err := s.allocationPanels(ctx, groupID)
	if err != nil {
		return err
	}
	unavailable, full := false, false
	for _, panel := range panels {
		_, snapshot, err := s.snapshot(ctx, panel)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			unavailable = true
			continue
		}
		inbounds, err := s.allocationInbounds(ctx, panel, snapshot)
		if err != nil {
			return err
		}
		for _, inbound := range inbounds {
			var claimErr error
			err := financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
				if err := checkNewAllocation(ctx, c, operationID); err != nil {
					return err
				}
				var eligible bool
				if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM panels p
					JOIN panel_group_assignments a ON a.panel_id=p.id
					JOIN server_groups g ON g.id=a.group_id
					WHERE p.id=? AND p.enabled=1 AND g.id=? AND g.status='active')`, panel, groupID).Scan(&eligible); err != nil {
					return err
				}
				if !eligible || time.Since(snapshot.ReadAt) > capacityFreshness {
					return errCapacityUnavailable
				}
				if err := reserveCapacityTx(ctx, c, snapshot, operationID, inbound, clientID, email, time.Now()); err != nil {
					return err
				}
				if _, err := c.ExecContext(ctx, "INSERT INTO allocation_decisions VALUES(?,?,?,?,?)", operationID, groupID, panel, inbound, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
					return err
				}
				claimErr = claim(c, panel, inbound)
				return claimErr
			})
			if claimErr != nil {
				return err
			}
			switch {
			case err == nil:
				return nil
			case errors.Is(err, errCapacityFull):
				full = true
			case errors.Is(err, errCapacityUnavailable):
				unavailable = true
			default:
				return err
			}
		}
	}
	if unavailable || !full {
		return errCapacityUnavailable
	}
	return errCapacityFull
}

func (s *capacityService) allocationPanels(ctx context.Context, groupID int64) ([]int64, error) {
	rows, err := s.shop.QueryContext(ctx, `SELECT p.id FROM panels p
		JOIN panel_group_assignments a ON a.panel_id=p.id
		JOIN server_groups g ON g.id=a.group_id
		WHERE g.id=? AND g.status='active' AND p.enabled=1 ORDER BY COALESCE((SELECT priority FROM panel_allocation_priorities WHERE panel_id=p.id),1000),p.id`, groupID)
	if err != nil {
		return nil, err
	}
	var panels []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		panels = append(panels, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	eligible := panels[:0]
	for _, panel := range panels {
		allowed, err := acceptsNewAllocation(ctx, s.shop, panel, 0)
		if err != nil {
			return nil, err
		}
		if allowed {
			eligible = append(eligible, panel)
		}
	}
	return eligible, nil
}

func (s *capacityService) allocationInbounds(ctx context.Context, panel int64, snapshot remotePanelCapacity) ([]int64, error) {
	var inbounds []int64
	for id, row := range snapshot.ByInbound {
		allowed, err := acceptsNewAllocation(ctx, s.shop, panel, id)
		if err != nil {
			return nil, err
		}
		if row.Eligible && allowed {
			inbounds = append(inbounds, id)
		}
	}
	priorities := map[int64]int{}
	rows, err := s.shop.QueryContext(ctx, "SELECT inbound_id,priority FROM inbound_allocation_priorities WHERE panel_id=?", panel)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var inbound int64
		var priority int
		if err := rows.Scan(&inbound, &priority); err != nil {
			rows.Close()
			return nil, err
		}
		priorities[inbound] = priority
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	priority := func(id int64) int {
		if value, ok := priorities[id]; ok {
			return value
		}
		return 1000
	}
	sort.Slice(inbounds, func(i, j int) bool {
		a, b := inbounds[i], inbounds[j]
		if priority(a) != priority(b) {
			return priority(a) < priority(b)
		}
		return a < b
	})
	return inbounds, nil
}
