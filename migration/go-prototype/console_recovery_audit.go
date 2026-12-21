package main

import (
	"net/http"
	"time"
)

// Recovery history contains request keys and internal evidence. Return only
// the same redacted fields available in the per-operation history endpoint.
func mountConsoleRecoveryAudit(mux *http.ServeMux, s financeStore, authorize func(http.ResponseWriter, *http.Request, string, bool) (string, bool), clock func() time.Time) {
	mux.HandleFunc("GET /api/recovery/audit", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		for _, p := range []string{"keys", "renewals", "customers"} {
			if _, ok := authorize(w, r, p, false); !ok {
				return
			}
		}
		before, e := optionalPositiveQuery(r, "before")
		if e != nil {
			http.Error(w, "invalid cursor", 400)
			return
		}
		actor, e := optionalPositiveQuery(r, "actor")
		if e != nil {
			http.Error(w, "invalid actor", 400)
			return
		}
		kind, q := r.URL.Query().Get("kind"), r.URL.Query().Get("q")
		if len(q) > 80 {
			http.Error(w, "invalid search", 400)
			return
		}
		switch kind {
		case "", "checkout", "manual", "free_key", "renewal":
		default:
			http.Error(w, "invalid kind", 400)
			return
		}
		rows, e := s.shop.QueryContext(r.Context(), `SELECT rowid,kind,ref,revision,actor,action,reason,after_state,native_state,at FROM recovery_history
   WHERE (?=0 OR rowid<?) AND (?=0 OR actor=?) AND (?='' OR kind=?) AND (?='' OR instr(lower(kind||' '||action||' '||reason||' '||after_state||' '||native_state),lower(?))>0)
   ORDER BY rowid DESC LIMIT 51`, before, before, actor, actor, kind, kind, q, q)
		if e != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		defer rows.Close()
		type entry struct {
			Cursor   int64              `json:"cursor"`
			Kind     string             `json:"kind"`
			Ref      int64              `json:"ref"`
			Revision int64              `json:"revision"`
			Actor    int64              `json:"actor"`
			Action   string             `json:"action"`
			Reason   string             `json:"reason"`
			State    string             `json:"state"`
			Native   string             `json:"native"`
			At       int64              `json:"at"`
			Evidence recoveryProvenance `json:"evidence"`
		}
		items := []entry{}
		for rows.Next() {
			var v entry
			if e = rows.Scan(&v.Cursor, &v.Kind, &v.Ref, &v.Revision, &v.Actor, &v.Action, &v.Reason, &v.State, &v.Native, &v.At); e != nil {
				http.Error(w, "audit unavailable", 503)
				return
			}
			v.Evidence = recoveryEvidenceProvenance(v.Kind, v.Ref, v.Actor, v.At, v.Action, clock())
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		more := len(items) > 50
		if more {
			items = items[:50]
		}
		customerJSON(w, map[string]any{"items": items, "has_more": more})
	})
}
