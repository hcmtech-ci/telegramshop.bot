package main

import (
	"context"
	"time"
)

type allocationCandidate struct {
	PanelID   int64 `json:"panel_id"`
	InboundID int64 `json:"inbound_id"`
}

type groupCapacitySummary struct {
	GroupID      int64                `json:"group_id"`
	State        string               `json:"state"`
	Fresh        bool                 `json:"fresh"`
	PanelLimit   int                  `json:"total_panel_limit"`
	InboundLimit int                  `json:"eligible_inbound_limit"`
	Effective    int                  `json:"effective_capacity"`
	Existing     int                  `json:"existing_clients"`
	Pending      int                  `json:"pending_reservations"`
	Available    int                  `json:"available_capacity"`
	Panels       []capacityView       `json:"panels"`
	Candidate    *allocationCandidate `json:"candidate,omitempty"`
}

func (s *capacityService) groupCapacity(ctx context.Context, group int64) (groupCapacitySummary, error) {
	result := groupCapacitySummary{GroupID: group, State: "temporarily_unavailable", Panels: []capacityView{}}
	var status string
	if err := s.shop.QueryRowContext(ctx, "SELECT status FROM server_groups WHERE id=?", group).Scan(&status); err != nil {
		return result, err
	}
	if status != "active" {
		result.State = "paused"
		return result, nil
	}
	panels, err := s.allocationPanels(ctx, group)
	if err != nil {
		return result, err
	}
	result.Fresh = len(panels) > 0
	eligible := false
	for _, panel := range panels {
		remote, err := s.remote(ctx, panel)
		var view capacityView
		if err == nil {
			view, err = s.capacityView(ctx, remote, false)
		}
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.Fresh = false
			view = s.unavailable(ctx, panel)
			view.MaxPanelClients, _, err = s.limits(ctx, panel, 0)
			if err != nil {
				return result, err
			}
			result.PanelLimit += view.MaxPanelClients
			result.Panels = append(result.Panels, view)
			continue
		}
		order, err := s.allocationInbounds(ctx, panel, remote)
		if err != nil {
			return result, err
		}
		byID := make(map[int64]inboundCapacity, len(view.Inbounds))
		for _, inbound := range view.Inbounds {
			byID[inbound.InboundID] = inbound
		}
		eligible = eligible || len(order) > 0
		var inboundRemaining int
		for _, id := range order {
			inbound := byID[id]
			result.InboundLimit += inbound.MaxClients
			inboundRemaining += inbound.AvailableClients
			if result.Candidate == nil && view.AvailableClients > 0 && inbound.AvailableClients > 0 {
				result.Candidate = &allocationCandidate{PanelID: panel, InboundID: id}
			}
		}
		view.AvailableClients = min(view.AvailableClients, inboundRemaining)
		result.Available += view.AvailableClients
		result.PanelLimit += view.MaxPanelClients
		result.Effective += view.EffectivePanelMaximum
		result.Existing += view.ActualClients
		result.Pending += view.ReservedClients
		result.Panels = append(result.Panels, view)
	}
	// A later panel read can take long enough to expire an earlier sample.
	for _, view := range result.Panels {
		if !view.Fresh {
			continue
		}
		stamp, err := time.Parse(time.RFC3339Nano, view.LastSuccessfulSync)
		now := time.Now()
		if s.now != nil {
			now = s.now()
		}
		if err != nil || now.Before(stamp) || now.Sub(stamp) > capacityFreshness {
			result.Fresh = false
			result.Available = 0
			result.Candidate = nil
			return result, nil
		}
	}
	if result.Candidate != nil {
		result.State = "available"
	} else if result.Fresh && eligible {
		result.State = "full"
	}
	return result, nil
}
