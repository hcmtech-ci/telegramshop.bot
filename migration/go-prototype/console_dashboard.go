package main

import (
	"database/sql"
	"net/http"
	"time"
)

// Read only aggregates. Each section is omitted unless the current session
// independently authorizes it. No customer identifiers or credentials are returned.
func mountDashboard(mux *http.ServeMux, security securityStore, shop *sql.DB, clock func() time.Time) {
	mux.HandleFunc("GET /api/console/dashboard", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || !sessionPattern.MatchString(cookie.Value) {
			http.Error(w, "authentication required", 401)
			return
		}
		actor, err := security.session(r.Context(), cookie.Value, clock())
		if err != nil {
			http.Error(w, "permission denied", 403)
			return
		}
		result := map[string]any{}
		if actor.allows("payments") && actor.allows("wallet") && actor.allows("keys") {
			var value, topups, entries int64
			err = shop.QueryRowContext(r.Context(), `SELECT
    (SELECT coalesce(sum(amount),0) FROM orders WHERE status='completed' AND deleted_at IS NULL),
    (SELECT count(*) FROM topups WHERE status='pending'),
    (SELECT count(*) FROM ledger)`).Scan(&value, &topups, &entries)
			if err != nil {
				http.Error(w, "dashboard unavailable", 503)
				return
			}
			result["finance"] = map[string]int64{"completed_order_value_mmk": value, "pending_topups": topups, "ledger_entries": entries}
		}
		customerJSON(w, result)
	})
}

type dashboardClientCounts struct {
	Total   int  `json:"total"`
	Active  *int `json:"active"`
	Expired *int `json:"expired"`
}

// Count unique client identities, not inbound attachments. Unknown identity or
// incomplete enumeration makes the whole summary unavailable.
func dashboardCounts(rows []panelInbound) *dashboardClientCounts {
	seen := map[string]panelClient{}
	for _, row := range rows {
		if row.TotalClients == nil || *row.TotalClients != len(row.clients) {
			return nil
		}
		for _, c := range row.clients {
			if c.ID == "" {
				return nil
			}
			if previous, ok := seen[c.ID]; ok {
				if !sameDashboardState(previous, c) {
					return nil
				}
				continue
			}
			seen[c.ID] = c
		}
	}
	total, active, expired := len(seen), 0, 0
	activeKnown, expiredKnown := true, true
	for _, c := range seen {
		if c.Expired != nil && *c.Expired {
			expired++
		} else if c.UnlimitedValidity == nil || !*c.UnlimitedValidity && c.Expired == nil {
			expiredKnown = false
		}
		if c.Enabled == nil || c.Expired == nil && (c.UnlimitedValidity == nil || !*c.UnlimitedValidity) {
			activeKnown = false
			continue
		}
		if *c.Enabled && (c.Expired == nil || !*c.Expired) {
			active++
		}
	}
	result := &dashboardClientCounts{Total: total}
	if activeKnown {
		result.Active = &active
	}
	if expiredKnown {
		result.Expired = &expired
	}
	return result
}
func sameDashboardState(a, b panelClient) bool {
	// A client attached to multiple inbounds must agree on the fields counted.
	equalBool := func(x, y *bool) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
	return equalBool(a.Enabled, b.Enabled) && equalBool(a.Expired, b.Expired) && equalBool(a.UnlimitedValidity, b.UnlimitedValidity)
}
