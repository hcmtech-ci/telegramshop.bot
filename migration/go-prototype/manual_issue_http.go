package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type manualTargetValidator interface {
	ValidateTarget(context.Context, int64, int64) error
}

func mountManualFinance(mux *http.ServeMux, store financeStore, clock func() time.Time, provision provisionRemote,
	authorize func(http.ResponseWriter, *http.Request, string, bool) (string, bool)) {
	mux.HandleFunc("POST /api/finance/manual-issues/preview", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := authorize(w, r, "keys", true)
		if !ok {
			return
		}
		quote, err := manualQuoteFromForm(r, store.shop)
		if err != nil || quote.validate() != nil {
			http.Error(w, "invalid manual issuance quote", http.StatusBadRequest)
			return
		}
		if quote.GroupID == 0 {
			validator, ok := provision.(manualTargetValidator)
			if !ok {
				http.Error(w, "validated panel provisioning is unavailable", http.StatusServiceUnavailable)
				return
			}
			if err := validator.ValidateTarget(r.Context(), quote.PanelID, quote.Inbound); err != nil {
				panelResponse(w, err)
				return
			}
		}
		if quote.Amount > 0 {
			balance, err := walletBalance(r.Context(), store.shop, quote.UserID)
			if err != nil || balance < quote.Amount {
				http.Error(w, "insufficient customer wallet balance", http.StatusConflict)
				return
			}
		}
		id, err := store.previewManualIssue(r.Context(), token, quote, clock())
		if err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, map[string]any{"issue_id": id, "quote": quote})
	})

	mux.HandleFunc("POST /api/finance/manual-issues/{id}/confirm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := authorize(w, r, "keys", true)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 || provision == nil {
			http.Error(w, "invalid manual issuance", http.StatusBadRequest)
			return
		}
		quote, order, priorState, err := store.reserveManualIssue(r.Context(), token, id, clock())
		if err != nil {
			financialResponse(w, err)
			return
		}
		if priorState != "draft" && priorState != "reserved" {
			manualIssueResponse(w, r.Context(), store, id, order)
			return
		}
		err = store.processProvision(r.Context(), token, order, quote.PanelID, quote.Inbound, false, provision, clock())
		if err == nil {
			err = store.syncManualIssue(r.Context(), order, clock())
		}
		if err != nil {
			financialResponse(w, err)
			return
		}
		manualIssueResponse(w, r.Context(), store, id, order)
	})

	mux.HandleFunc("POST /api/finance/manual-issues/{id}/reconcile", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := authorize(w, r, "keys", true)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 || provision == nil {
			http.Error(w, "invalid manual issuance", http.StatusBadRequest)
			return
		}
		order, err := store.manualOrderForActor(r.Context(), token, id, clock())
		if err != nil {
			financialResponse(w, err)
			return
		}
		err = store.processProvision(r.Context(), token, order, 0, 0, true, provision, clock())
		if err == nil {
			err = store.syncManualIssue(r.Context(), order, clock())
		}
		if err != nil {
			financialResponse(w, err)
			return
		}
		manualIssueResponse(w, r.Context(), store, id, order)
	})
}

func manualQuoteFromForm(r *http.Request, shop *sql.DB) (manualIssueQuote, error) {
	form := r.PostForm
	parse := func(key string) (int64, error) { return strconv.ParseInt(form.Get(key), 10, 64) }
	q := manualIssueQuote{Nonce: form.Get("nonce"), Name: strings.TrimSpace(form.Get("name")), Username: strings.TrimSpace(strings.TrimPrefix(form.Get("username"), "@"))}
	var err error
	if q.UserID, err = parse("user_id"); err != nil {
		return q, errInvalid
	}
	if form.Has("group_id") {
		if q.GroupID, err = parse("group_id"); err != nil || q.GroupID < 1 || form.Has("panel_id") || form.Has("inbound_id") {
			return q, errInvalid
		}
	} else {
		if q.PanelID, err = parse("panel_id"); err != nil {
			return q, errInvalid
		}
		if q.Inbound, err = parse("inbound_id"); err != nil {
			return q, errInvalid
		}
	}
	if q.PlanID, err = parse("plan_id"); err != nil {
		return q, errInvalid
	}
	if form.Has("group_plan_id") {
		if q.GroupPlanID, err = parse("group_plan_id"); err != nil || q.GroupPlanID < 1 || q.GroupID < 1 || q.PlanID != 0 {
			return q, errInvalid
		}
	}
	if q.GroupPlanID > 0 {
		if err := shop.QueryRowContext(r.Context(), `SELECT name,quota_gb,validity_days,device_limit,price_mmk FROM group_plans WHERE id=? AND group_id=? AND active=1`, q.GroupPlanID, q.GroupID).Scan(&q.Plan, &q.QuotaGB, &q.Days, &q.Devices, &q.Price); err != nil {
			return q, errInvalid
		}
		switch form.Get("charge_mode") {
		case "free":
			q.Amount = 0
		case "wallet":
			q.Amount = q.Price
		default:
			return q, errInvalid
		}
	} else if q.PlanID > 0 {
		if err := shop.QueryRowContext(r.Context(), `SELECT name,quota_gb,validity_days,device_limit,price_mmk FROM shop_plans WHERE id=? AND active=1`, q.PlanID).Scan(&q.Plan, &q.QuotaGB, &q.Days, &q.Devices, &q.Price); err != nil {
			return q, errInvalid
		}
		switch form.Get("charge_mode") {
		case "free":
			q.Amount = 0
		case "wallet":
			q.Amount = q.Price
		default:
			return q, errInvalid
		}
	} else {
		if q.Price, err = parse("price_mmk"); err != nil {
			return q, errInvalid
		}
		if form.Get("charge_mode") == "free" {
			q.Amount = 0
		} else if form.Get("charge_mode") == "wallet" {
			q.Amount = q.Price
		} else {
			return q, errInvalid
		}
		q.Plan = strings.TrimSpace(form.Get("plan_name"))
		q.QuotaGB = strings.TrimSpace(form.Get("quota_gb"))
		if q.Days, err = parse("validity_days"); err != nil {
			return q, errInvalid
		}
		if q.Devices, err = parse("device_limit"); err != nil {
			return q, errInvalid
		}
	}
	if q.GroupPlanID > 0 || q.PlanID > 0 {
		table, id := "shop_plans", q.PlanID
		if q.GroupPlanID > 0 {
			table, id = "group_plans", q.GroupPlanID
		}
		q.unlimitedTerms, err = readUnlimitedTerms(r.Context(), shop, table, id)
		if err != nil {
			return q, errInvalid
		}
	} else {
		for key, target := range map[string]*bool{"unlimited_data": &q.UnlimitedData, "unlimited_validity": &q.UnlimitedValidity} {
			if form.Has(key) {
				v, e := strconv.ParseBool(form.Get(key))
				if e != nil {
					return q, errInvalid
				}
				*target = v
			}
		}
	}
	var savedName, savedUser string
	err = shop.QueryRowContext(r.Context(), `SELECT name,coalesce(username,'') FROM users WHERE id=?`, q.UserID).Scan(&savedName, &savedUser)
	if err == nil {
		q.Name, q.Username = savedName, savedUser
	} else if !errors.Is(err, sql.ErrNoRows) {
		return q, err
	}
	if err := q.validate(); err != nil {
		return q, err
	}
	return q, nil
}

func (s financeStore) manualOrderForActor(ctx context.Context, token string, issueID int64, now time.Time) (int64, error) {
	var order int64
	actor, _, err := s.financialActor(ctx, token, "keys", now)
	if err != nil {
		return 0, errInvalid
	}
	err = s.shop.QueryRowContext(ctx, `SELECT coalesce(order_id,0) FROM manual_key_issues WHERE id=? AND actor_id=?`, issueID, actor).Scan(&order)
	if err != nil || order < 1 {
		return 0, sql.ErrNoRows
	}
	return order, nil
}

func manualIssueResponse(w http.ResponseWriter, ctx context.Context, store financeStore, issueID, orderID int64) {
	var status, operationID string
	if err := store.shop.QueryRowContext(ctx, `SELECT state,operation_id FROM go_provisioning_operations WHERE order_id=?`, orderID).Scan(&status, &operationID); err != nil {
		financialResponse(w, err)
		return
	}
	delivery := "unavailable"
	if status == "completed" {
		var sent sql.NullString
		err := store.shop.QueryRowContext(ctx, `SELECT delivered_at FROM go_financial_notifications WHERE action_id=?`, "finish:"+operationID).Scan(&sent)
		if err == nil {
			delivery = "pending"
			if sent.Valid {
				delivery = "sent"
			}
		}
	}
	code := http.StatusOK
	if status == "unknown" || status == "working" || status == "reserved" {
		code = http.StatusAccepted
	}
	result := map[string]any{"issue_id": issueID, "order_id": orderID, "status": status, "customer_delivery": delivery}
	if status == "completed" {
		var panel, inbound int64
		if store.shop.QueryRowContext(ctx, "SELECT panel_id,inbound_id FROM go_provisioning_operations WHERE order_id=? AND state='completed'", orderID).Scan(&panel, &inbound) == nil && panel > 0 && inbound > 0 {
			result["panel_id"] = panel
			result["inbound_id"] = inbound
		}
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(result)
}
