package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

func mountFinance(mux *http.ServeMux, store financeStore, origin string, clock func() time.Time, provision provisionRemote, renewal renewalRemote) {
	authorize := func(w http.ResponseWriter, r *http.Request, permission string, write bool) (string, bool) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || !sessionPattern.MatchString(cookie.Value) {
			http.Error(w, "authentication required", 401)
			return "", false
		}
		if _, _, err := store.financialActor(r.Context(), cookie.Value, permission, clock()); err != nil {
			http.Error(w, "permission denied", 403)
			return "", false
		}
		if !write {
			return cookie.Value, true
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if !validOrigin(r, origin) || r.ParseForm() != nil || !validCSRF(cookie.Value, r.PostForm.Get("csrf")) {
			http.Error(w, "invalid request", 403)
			return "", false
		}
		now := clock().Unix()
		var reauthenticated int
		err = store.security.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM admin_security_events WHERE created_at>? AND created_at<=? AND action=?)`, now-300, now, financeReauthEvent(cookie.Value)).Scan(&reauthenticated)
		if err != nil || reauthenticated != 1 {
			http.Error(w, "recent password verification required", 403)
			return "", false
		}
		return cookie.Value, true
	}
	wallet := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		write := r.Method == http.MethodPost
		token, ok := authorize(w, r, "wallet", write)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("customer"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid customer", 400)
			return
		}
		if write {
			delta, err := strconv.ParseInt(r.PostForm.Get("delta_mmk"), 10, 64)
			if err != nil {
				http.Error(w, "invalid amount", 400)
				return
			}
			financialResponse(w, store.adjustWallet(r.Context(), token, r.PostForm.Get("idempotency_key"), id, delta, r.PostForm.Get("reason"), clock()))
			return
		}
		balance, err := walletBalance(r.Context(), store.shop, id)
		if err != nil {
			financialResponse(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"balance_mmk": strconv.FormatInt(balance, 10)})
	}
	mux.HandleFunc("GET /api/finance/wallet/{customer}", wallet)
	mux.HandleFunc("POST /api/finance/wallet/{customer}", wallet)
	mux.HandleFunc("POST /api/finance/topups/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := authorize(w, r, "payments", true)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		decision := r.PostForm.Get("decision")
		if err != nil || id <= 0 || (decision != "approve" && decision != "reject") {
			http.Error(w, "invalid top-up decision", 400)
			return
		}
		financialResponse(w, store.decideTopup(r.Context(), token, id, decision == "approve", clock(), r.PostForm.Get("reason")))
	})
	manage := func(resource, permission string, action func(http.ResponseWriter, *http.Request, string, int64)) {
		mux.HandleFunc("POST /api/finance/"+resource+"/{id}", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			token, ok := authorize(w, r, permission, true)
			if !ok {
				return
			}
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				financialResponse(w, errInvalid)
				return
			}
			action(w, r, token, id)
		})
	}
	mountRecoveryReads(mux, store, authorize)
	mountConsoleRecoveryAudit(mux, store, authorize, clock)
	mountConsoleHistory(mux, store, authorize, origin, clock)
	mountRecoveryReview(mux, store, authorize, clock)
	mountRecoveryRetry(mux, store, authorize, clock, provision)
	mountManualFinance(mux, store, clock, provision, authorize)
	mountManualCredential(mux, store, clock, authorize, provision)
	mountConsoleRedeem(mux, store, clock, origin)
	mountConsoleRenewal(mux, store, clock, origin, renewal)
	mountFreeRenewal(mux, store, clock, origin, renewal)
	manage("orders", "keys", func(w http.ResponseWriter, r *http.Request, token string, id int64) {
		switch r.PostForm.Get("decision") {
		case "cancel":
			financialResponse(w, store.cancelReservedOrder(r.Context(), token, id, clock()))
		case "provision", "reconcile":
			if provision == nil {
				http.Error(w, "provisioning provider unavailable", 503)
				return
			}
			panel, _ := strconv.ParseInt(r.PostForm.Get("panel_id"), 10, 64)
			inbound, _ := strconv.ParseInt(r.PostForm.Get("inbound_id"), 10, 64)
			err := store.processProvision(r.Context(), token, id, panel, inbound, r.PostForm.Get("decision") == "reconcile", provision, clock())
			if err == nil {
				err = store.syncManualIssue(r.Context(), id, clock())
			}
			financialResponse(w, err)
		default:
			financialResponse(w, errInvalid)
		}
	})
	manage("renewals", "renewals", func(w http.ResponseWriter, r *http.Request, token string, id int64) {
		decision := r.PostForm.Get("decision")
		if decision != "approve" && decision != "reconcile" {
			financialResponse(w, errInvalid)
			return
		}
		if renewal == nil {
			http.Error(w, "renewal provider unavailable", 503)
			return
		}
		financialResponse(w, store.processRenewal(r.Context(), token, id, r.PostForm.Get("data_policy"), r.PostForm.Get("time_policy"), decision == "reconcile", renewal, clock()))
	})
}

func financeReauthEvent(token string) string {
	return "finance_reauthenticated:" + hashText("finance-step-up:"+token)
}

func financialResponse(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, errConflict), errors.Is(err, errFunds), errors.Is(err, errCapacityFull):
		http.Error(w, "financial operation conflicts with current state", 409)
	case errors.Is(err, errStopped):
		http.Error(w, "temporarily unavailable: emergency stop", 503)
	case errors.Is(err, errCapacityUnavailable):
		http.Error(w, "capacity data unavailable", 503)
	case errors.Is(err, errInvalid):
		http.Error(w, "invalid financial operation", 400)
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "record unavailable", 404)
	default:
		http.Error(w, "financial operation unavailable", 503)
	}
}
