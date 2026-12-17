package main

import "time"

// A historical match is never reusable settlement authority. The underlying
// operation must acquire its own current evidence before any state transition.
type recoveryProvenance struct {
	Type       string `json:"type"`
	Source     string `json:"source"`
	ObservedAt int64  `json:"observed_at"`
	Freshness  string `json:"freshness"`
	Kind       string `json:"operation_kind"`
	Ref        int64  `json:"operation_ref"`
	Outcome    string `json:"outcome"`
	Actor      int64  `json:"actor_id"`
	Identity   string `json:"identity"`
}

func recoveryEvidenceProvenance(kind string, ref, actor, at int64, action string, now time.Time) recoveryProvenance {
	p := recoveryProvenance{Type: "administrative_review", Source: "authenticated_administrator", ObservedAt: at, Freshness: "not_authoritative", Kind: kind, Ref: ref, Outcome: "not_verified", Actor: actor, Identity: "administrator"}
	if actor != 0 {
		return p
	}
	p.Identity = "recovery_worker"
	p.Source = "persisted_operation"
	p.Type = "scheduling_event"
	switch action {
	case "evidence_matched", "evidence_unavailable", "evidence_obsolete":
		p.Type = "remote_target_comparison"
		p.Source = "configured_panel_adapter"
		p.Freshness = "requires_revalidation"
		p.Outcome = "inconclusive"
		if action == "evidence_matched" {
			p.Outcome = "matched_at_observation"
		}
		if action == "evidence_obsolete" {
			p.Outcome = "operation_changed"
		}
		if at <= 0 || at > now.Unix() {
			p.Freshness = "invalid_timestamp"
		} else if now.Unix()-at > 60 {
			p.Freshness = "stale"
		}
	}
	return p
}
