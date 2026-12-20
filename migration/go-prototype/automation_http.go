package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

const automationConsentRevision = "e07-v1"

func configuredMiniOrigin(publicURL string) string {
	u, err := url.Parse(publicURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Opaque != "" {
		return ""
	}
	return "https://" + u.Host
}

type automationMandateInput struct {
	IdempotencyKey      string `json:"idempotency_key"`
	Kind                string `json:"kind"`
	KeyKind             string `json:"key_kind"`
	KeyID               int64  `json:"key_id"`
	GroupID             int64  `json:"group_id"`
	GroupPlanID         int64  `json:"group_plan_id"`
	TriggerKind         string `json:"trigger_kind"`
	FrequencyMinutes    int64  `json:"frequency_minutes"`
	TriggerValue        int64  `json:"trigger_value"`
	DataPolicy          string `json:"data_policy"`
	TimePolicy          string `json:"time_policy"`
	MaxPerExecutionMMK  int64  `json:"max_per_execution_mmk"`
	SpendingLimitMMK    int64  `json:"spending_limit_mmk"`
	MaxExecutions       int64  `json:"max_executions"`
	NotificationEnabled *bool  `json:"notification_enabled"`
	Consent             bool   `json:"consent"`
	ConsentRevision     string `json:"consent_revision"`
}

type automationMandateView struct {
	ID                  string `json:"id"`
	Kind                string `json:"kind"`
	KeyKind             string `json:"key_kind,omitempty"`
	KeyID               int64  `json:"key_id,omitempty"`
	GroupID             int64  `json:"group_id"`
	GroupPlanID         int64  `json:"group_plan_id"`
	ApprovedPriceMMK    int64  `json:"approved_price_mmk"`
	PlanRevision        int64  `json:"plan_revision"`
	TriggerKind         string `json:"trigger_kind"`
	TriggerValue        int64  `json:"trigger_value"`
	QuotaGB             string `json:"quota_gb"`
	ValidityDays        int64  `json:"validity_days"`
	DeviceLimit         int64  `json:"device_limit"`
	DataPolicy          string `json:"data_policy"`
	TimePolicy          string `json:"time_policy"`
	FrequencyMinutes    int64  `json:"frequency_minutes"`
	MaxPerExecutionMMK  int64  `json:"max_per_execution_mmk"`
	SpendingLimitMMK    int64  `json:"spending_limit_mmk"`
	MaxExecutions       int64  `json:"max_executions"`
	NotificationEnabled bool   `json:"notification_enabled"`
	ConsentAt           string `json:"consented_at"`
	State               string `json:"state"`
	NextEligibleAt      string `json:"next_eligible_at"`
	LastResult          string `json:"last_result"`
}

func createCustomerAutomation(ctx context.Context, shop *sql.DB, customer int64, in automationMandateInput, now time.Time) (string, string, error) {
	if customer < 1 || len(in.IdempotencyKey) < 16 || len(in.IdempotencyKey) > 128 || !in.Consent || in.ConsentRevision != automationConsentRevision ||
		in.Kind != "renewal" || in.GroupID < 1 || in.GroupPlanID < 1 ||
		in.FrequencyMinutes < 1440 || in.FrequencyMinutes > 525600 || in.TriggerValue < 0 || in.TriggerValue > 100 ||
		in.MaxPerExecutionMMK < 1 || in.SpendingLimitMMK < in.MaxPerExecutionMMK || in.MaxExecutions < 1 || in.MaxExecutions > 365 ||
		(in.TriggerKind != "schedule" && in.TriggerKind != "expiry" && in.TriggerKind != "quota" && in.TriggerKind != "expiry_or_quota") {
		return "", "", errInvalid
	}
	if (in.KeyKind != "o" && in.KeyKind != "f") || in.KeyID < 1 || in.TriggerKind == "schedule" {
		return "", "", errInvalid
	}
	if in.TimePolicy == "extend" {
		in.TimePolicy = "add"
	}
	if (in.DataPolicy != "add" && in.DataPolicy != "replace") || (in.TimePolicy != "add" && in.TimePolicy != "replace") {
		return "", "", errInvalid
	}
	if in.NotificationEnabled == nil {
		enabled := true
		in.NotificationEnabled = &enabled
	}
	id, err := operationUUID()
	if err != nil {
		return "", "", err
	}
	requestBytes, err := json.Marshal(in)
	if err != nil {
		return "", "", errInvalid
	}
	requestHash := hashText(string(requestBytes))
	stamp := automationNow(now)
	state := "active"
	err = financeTransaction(ctx, shop, func(c *sql.Conn) error {
		var existingHash string
		lookupErr := c.QueryRowContext(ctx, `SELECT id,request_hash,state FROM go_automation_mandates WHERE customer_id=? AND idempotency_key=?`, customer, in.IdempotencyKey).Scan(&id, &existingHash, &state)
		if lookupErr == nil {
			if existingHash != requestHash {
				return errConflict
			}
			return nil
		}
		if !errors.Is(lookupErr, sql.ErrNoRows) {
			return lookupErr
		}
		var minFrequency, maxFrequency, maxPerExecution, maxSpending, maxExecutions int64
		if err := c.QueryRowContext(ctx, `SELECT min_frequency_minutes,max_frequency_minutes,max_per_execution_mmk,max_spending_limit_mmk,max_execution_count FROM go_automation_policy WHERE id=1`).Scan(&minFrequency, &maxFrequency, &maxPerExecution, &maxSpending, &maxExecutions); err != nil {
			return err
		}
		if in.FrequencyMinutes < minFrequency || in.FrequencyMinutes > maxFrequency || in.MaxPerExecutionMMK > maxPerExecution || in.SpendingLimitMMK > maxSpending || in.MaxExecutions > maxExecutions {
			return errInvalid
		}
		var group, plan, days, price, devices, revision int64
		var quota, groupStatus string
		var active int
		err := c.QueryRowContext(ctx, `SELECT gp.group_id,gp.id,gp.quota_gb,gp.validity_days,gp.price_mmk,gp.device_limit,
			(SELECT max(revision) FROM group_plan_price_revisions WHERE group_plan_id=gp.id),g.status,gp.active
			FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id WHERE gp.id=?`, in.GroupPlanID).
			Scan(&group, &plan, &quota, &days, &price, &devices, &revision, &groupStatus, &active)
		if err != nil {
			return err
		}
		modes, modeErr := readUnlimitedTerms(ctx, c, "group_plans", plan)
		if modeErr != nil {
			return modeErr
		}
		if group != in.GroupID || groupStatus != "active" || active != 1 || revision < 1 || price < 1 || price != in.MaxPerExecutionMMK {
			return errConflict
		}
		if in.SpendingLimitMMK < price {
			return errInvalid
		}
		if in.Kind == "renewal" {
			var actualGroup int64
			if in.KeyKind == "o" {
				err = c.QueryRowContext(ctx, `SELECT coalesce(o.server_group_id,0) FROM orders o WHERE o.id=? AND o.user_id=? AND o.status='completed' AND o.deleted_at IS NULL`, in.KeyID, customer).Scan(&actualGroup)
			} else {
				err = c.QueryRowContext(ctx, `SELECT coalesce(g.group_id,a.group_id,0) FROM free_keys k
					LEFT JOIN free_key_allocation_groups g ON g.free_key_id=k.id LEFT JOIN panel_group_assignments a ON a.panel_id=k.panel_id
					WHERE k.id=? AND k.user_id=? AND k.deleted_at IS NULL`, in.KeyID, customer).Scan(&actualGroup)
			}
			if err != nil {
				return err
			}
			if actualGroup != in.GroupID {
				return errInvalid
			}
			var pendingRenewal int
			if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM key_renewals WHERE key_kind=? AND key_id=? AND user_id=? AND status IN ('pending','reserved','recovery'))`, in.KeyKind, in.KeyID, customer).Scan(&pendingRenewal); err != nil {
				return err
			}
			if pendingRenewal == 1 {
				return errConflict
			}
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_automation_audit(mandate_id,customer_id,actor_type,actor_id,action,details_json,created_at)
			SELECT id,customer_id,'customer',customer_id,'reauthorized_after_restore','{"consent":"fresh"}',? FROM go_automation_mandates
			WHERE customer_id=? AND kind=? AND key_kind=? AND key_id=? AND state='suspended' AND last_result='restore_revalidation_required'`, stamp, customer, in.Kind, in.KeyKind, in.KeyID); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET state='revoked',revoked_at=?,revision=revision+1,last_result='reauthorized_after_restore',updated_at=?
			WHERE customer_id=? AND kind=? AND key_kind=? AND key_id=? AND state='suspended' AND last_result='restore_revalidation_required'`, stamp, stamp, customer, in.Kind, in.KeyKind, in.KeyID); err != nil {
			return err
		}
		var uncertain int
		if err := c.QueryRowContext(ctx, `SELECT count(*) FROM go_automation_executions WHERE customer_id=? AND kind=? AND state='uncertain'`, customer, in.Kind).Scan(&uncertain); err != nil {
			return err
		}
		if uncertain > 0 {
			return errConflict
		}
		var existing int
		if err := c.QueryRowContext(ctx, `SELECT count(*) FROM go_automation_mandates WHERE customer_id=? AND kind=? AND key_kind=? AND key_id=? AND state IN ('active','suspended')`, customer, in.Kind, in.KeyKind, in.KeyID).Scan(&existing); err != nil {
			return err
		}
		if existing != 0 {
			return errConflict
		}
		if in.Kind == "renewal" {
			if err := guardKeyRenewal(ctx, c, in.KeyKind, in.KeyID, now); err != nil {
				return err
			}
		}
		next := now.Add(time.Duration(in.FrequencyMinutes) * time.Minute).UTC().Format(time.RFC3339Nano)
		consentTerms, _ := json.Marshal(map[string]any{"revision": automationConsentRevision, "kind": in.Kind, "key_kind": in.KeyKind, "key_id": in.KeyID, "group_id": group, "group_plan_id": plan, "plan_revision": revision, "price_mmk": price, "quota_gb": quota, "validity_days": days, "unlimited_data": modes.UnlimitedData, "unlimited_validity": modes.UnlimitedValidity, "device_limit": devices, "trigger_kind": in.TriggerKind, "trigger_value": in.TriggerValue, "frequency_minutes": in.FrequencyMinutes, "data_policy": in.DataPolicy, "time_policy": in.TimePolicy, "max_per_execution_mmk": in.MaxPerExecutionMMK, "spending_limit_mmk": in.SpendingLimitMMK, "max_executions": in.MaxExecutions, "notification_enabled": *in.NotificationEnabled})
		consentHash := hashText(string(consentTerms))
		_, err = c.ExecContext(ctx, `INSERT INTO go_automation_mandates
			(id,customer_id,idempotency_key,request_hash,kind,key_kind,key_id,group_id,group_plan_id,plan_revision,approved_price_mmk,quota_gb,validity_days,device_limit,
			trigger_kind,data_policy,time_policy,frequency_minutes,trigger_value,max_per_execution_mmk,spending_limit_mmk,max_executions,notification_enabled,state,revision,consent_text_hash,consented_at,next_eligible_at,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'active',1,?,?,?,?,?)`,
			id, customer, in.IdempotencyKey, requestHash, in.Kind, in.KeyKind, in.KeyID, group, plan, revision, price, quota, days, devices,
			in.TriggerKind, in.DataPolicy, in.TimePolicy, in.FrequencyMinutes, in.TriggerValue, in.MaxPerExecutionMMK,
			in.SpendingLimitMMK, in.MaxExecutions, *in.NotificationEnabled, consentHash, stamp, next, stamp, stamp)
		if err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, "UPDATE go_automation_mandates SET unlimited_data=?,unlimited_validity=? WHERE id=?", modes.UnlimitedData, modes.UnlimitedValidity, id); err != nil {
			return err
		}
		details, _ := json.Marshal(map[string]any{"kind": in.Kind, "group_id": group, "group_plan_id": plan, "price_mmk": price, "plan_revision": revision, "consent_revision": automationConsentRevision, "trigger_kind": in.TriggerKind, "frequency_minutes": in.FrequencyMinutes, "spending_limit_mmk": in.SpendingLimitMMK})
		return appendAutomationAudit(ctx, c, id, customer, "customer", customer, "consented", string(details), stamp)
	})
	return id, state, err
}

func customerAutomationList(ctx context.Context, db *sql.DB, customer int64) ([]automationMandateView, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,kind,key_kind,key_id,group_id,group_plan_id,approved_price_mmk,plan_revision,trigger_kind,trigger_value,quota_gb,validity_days,device_limit,data_policy,time_policy,frequency_minutes,max_per_execution_mmk,spending_limit_mmk,max_executions,notification_enabled,consented_at,state,next_eligible_at,last_result FROM go_automation_mandates WHERE customer_id=? AND kind='renewal' ORDER BY created_at DESC,id`, customer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []automationMandateView{}
	for rows.Next() {
		var v automationMandateView
		if err := rows.Scan(&v.ID, &v.Kind, &v.KeyKind, &v.KeyID, &v.GroupID, &v.GroupPlanID, &v.ApprovedPriceMMK, &v.PlanRevision, &v.TriggerKind, &v.TriggerValue, &v.QuotaGB, &v.ValidityDays, &v.DeviceLimit, &v.DataPolicy, &v.TimePolicy, &v.FrequencyMinutes, &v.MaxPerExecutionMMK, &v.SpendingLimitMMK, &v.MaxExecutions, &v.NotificationEnabled, &v.ConsentAt, &v.State, &v.NextEligibleAt, &v.LastResult); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func revokeCustomerAutomation(ctx context.Context, db *sql.DB, customer int64, id string, now time.Time) error {
	if customer < 1 || len(id) < 16 || len(id) > 128 {
		return errInvalid
	}
	stamp := automationNow(now)
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, `UPDATE go_automation_mandates SET state='revoked',revoked_at=?,revision=revision+1,updated_at=? WHERE id=? AND customer_id=? AND state IN ('active','suspended','disabled')`, stamp, stamp, id, customer)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return sql.ErrNoRows
		}
		return appendAutomationAudit(ctx, c, id, customer, "customer", customer, "revoked", `{"source":"customer"}`, stamp)
	})
}

type automationInitDataContextKey struct{}

func mountAutomationCustomer(mux *http.ServeMux, shop *sql.DB, botToken string, clock func() time.Time, miniOrigin string, requireSession ...bool) {
	register := func(pattern string, write bool, handler func(http.ResponseWriter, *http.Request, int64)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			headers := r.Header.Values("X-Telegram-Init-Data")
			if len(headers) != 1 {
				http.Error(w, "Telegram authorization required", http.StatusUnauthorized)
				return
			}
			if len(requireSession) > 0 && requireSession[0] && !validMiniSession(r.Context(), shop, headers[0], r.Header.Get("X-Mini-Session"), clock()) {
				http.Error(w, "Telegram session required", 401)
				return
			}
			customer, err := telegramCustomer(headers[0], botToken, clock())
			if err != nil {
				http.Error(w, "Telegram authorization required", http.StatusUnauthorized)
				return
			}
			allowed, err := customerHTTPAllowed(r.Context(), shop, customer, clock())
			if err != nil || !allowed {
				http.Error(w, "customer access unavailable", http.StatusServiceUnavailable)
				return
			}
			if miniOrigin == "" || (!validOrigin(r, miniOrigin) && !(!write && miniSameOriginRead(r, miniOrigin))) {
				http.Error(w, "invalid request origin", http.StatusForbidden)
				return
			}
			if write && !validAutomationCSRF(headers[0], botToken, r.Header.Get("X-CSRF-Token")) {
				http.Error(w, "invalid request", http.StatusForbidden)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), automationInitDataContextKey{}, headers[0]))
			handler(w, r, customer)
		})
	}
	register("GET /api/customer/automation", false, func(w http.ResponseWriter, r *http.Request, customer int64) {
		items, err := customerAutomationList(r.Context(), shop, customer)
		if err != nil {
			http.Error(w, "automation settings unavailable", http.StatusServiceUnavailable)
			return
		}
		init, _ := r.Context().Value(automationInitDataContextKey{}).(string)
		customerJSON(w, map[string]any{"csrf_token": automationCSRF(init, botToken), "consent_revision": automationConsentRevision, "mandates": items})
	})
	register("GET /api/customer/automation/executions", false, func(w http.ResponseWriter, r *http.Request, customer int64) {
		rows, err := shop.QueryContext(r.Context(), `SELECT id,mandate_id,kind,state,amount_mmk,claimed_at,completed_at,last_error_code FROM go_automation_executions WHERE customer_id=? ORDER BY claimed_at DESC,id LIMIT 100`, customer)
		if err != nil {
			http.Error(w, "automation history unavailable", 503)
			return
		}
		defer rows.Close()
		type item struct {
			ID          string         `json:"id"`
			MandateID   string         `json:"mandate_id"`
			Kind        string         `json:"kind"`
			State       string         `json:"state"`
			Amount      int64          `json:"amount_mmk"`
			ClaimedAt   string         `json:"claimed_at"`
			CompletedAt sql.NullString `json:"completed_at"`
			ErrorCode   string         `json:"error_code"`
		}
		items := []item{}
		for rows.Next() {
			var v item
			if err := rows.Scan(&v.ID, &v.MandateID, &v.Kind, &v.State, &v.Amount, &v.ClaimedAt, &v.CompletedAt, &v.ErrorCode); err != nil {
				http.Error(w, "automation history unavailable", 503)
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			http.Error(w, "automation history unavailable", 503)
			return
		}
		customerJSON(w, items)
	})
	register("POST /api/customer/automation/mandates", true, func(w http.ResponseWriter, r *http.Request, customer int64) {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var input automationMandateInput
		decoder := json.NewDecoder(r.Body)
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid automation request", http.StatusBadRequest)
			return
		}
		id, state, err := createCustomerAutomation(r.Context(), shop, customer, input, clock())
		if err != nil {
			automationResponse(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"mandate_id": id, "state": state})
	})
	register("POST /api/customer/automation/mandates/{id}/revoke", true, func(w http.ResponseWriter, r *http.Request, customer int64) {
		if err := revokeCustomerAutomation(r.Context(), shop, customer, r.PathValue("id"), clock()); err != nil {
			automationResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func automationCSRF(initData, botToken string) string {
	mac := hmac.New(sha256.New, []byte(botToken))
	_, _ = mac.Write([]byte("automation-csrf|" + initData))
	return hex.EncodeToString(mac.Sum(nil))
}

func validAutomationCSRF(initData, botToken, supplied string) bool {
	got, err := hex.DecodeString(supplied)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	want, _ := hex.DecodeString(automationCSRF(initData, botToken))
	return hmac.Equal(got, want)
}

func automationResponse(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, errInvalid):
		http.Error(w, "invalid automation request", http.StatusBadRequest)
	case errors.Is(err, errConflict):
		http.Error(w, "automation terms changed or conflict", http.StatusConflict)
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "automation mandate unavailable", http.StatusNotFound)
	default:
		http.Error(w, "automation service unavailable", http.StatusServiceUnavailable)
	}
}

// Fetch metadata permits same-origin browser GETs, which may omit Origin.
func miniSameOriginRead(r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && r.Method == "GET" && len(r.Header.Values("Origin")) == 0 && r.Header.Get("Sec-Fetch-Site") == "same-origin" && r.Host == u.Host
}
