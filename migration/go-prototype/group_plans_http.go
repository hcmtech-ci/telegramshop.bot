package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var groupPlanCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

type groupPlanView struct {
	unlimitedTerms
	ID           int64  `json:"id"`
	GroupID      int64  `json:"group_id"`
	SourcePlanID *int64 `json:"source_plan_id,omitempty"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	QuotaGB      string `json:"quota_gb"`
	ValidityDays int64  `json:"validity_days"`
	PriceMMK     int64  `json:"price_mmk"`
	DeviceLimit  int64  `json:"device_limit"`
	Active       bool   `json:"active"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type groupPlanInput struct {
	unlimitedTerms
	SourcePlanID *int64
	Code         string
	Name         string
	QuotaGB      string
	ValidityDays int64
	PriceMMK     int64
	DeviceLimit  int64
	Active       bool
}

func mountGroupPlans(mux *http.ServeMux, security securityStore, shop *sql.DB, clock func() time.Time, origin string) {
	register := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			cookie, err := r.Cookie(sessionCookie)
			if err != nil || !sessionPattern.MatchString(cookie.Value) {
				http.Error(w, "authentication required", http.StatusUnauthorized)
				return
			}
			actor, err := security.session(r.Context(), cookie.Value, clock())
			if err != nil || !actor.allows("plans") {
				http.Error(w, "permission denied", http.StatusForbidden)
				return
			}
			if r.Method != http.MethodGet {
				r.Body = http.MaxBytesReader(w, r.Body, 8192)
				parseErr := r.ParseForm()
				if r.Method == http.MethodDelete {
					body, readErr := io.ReadAll(r.Body)
					if readErr != nil {
						parseErr = readErr
					} else {
						r.PostForm, parseErr = url.ParseQuery(string(body))
					}
				}
				if !validOrigin(r, origin) || parseErr != nil || !validCSRF(cookie.Value, r.PostForm.Get("csrf")) {
					http.Error(w, "invalid request", http.StatusForbidden)
					return
				}
			}
			handler(w, r)
		})
	}
	register("GET /api/groups/{group_id}/plans", groupPlansListHandler(shop))
	register("POST /api/groups/{group_id}/plans", groupPlanCreateHandler(shop, security, clock))
	register("PUT /api/groups/{group_id}/plans/{plan_id}", groupPlanUpdateHandler(shop, security, clock))
	register("DELETE /api/groups/{group_id}/plans/{plan_id}", groupPlanDeleteHandler(shop, security, clock))
}

func groupPlanID(r *http.Request, field string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(field), 10, 64)
	if err != nil || id < 1 {
		return 0, errInvalid
	}
	return id, nil
}

func scanGroupPlan(row interface{ Scan(...any) error }) (groupPlanView, error) {
	var view groupPlanView
	var source sql.NullInt64
	err := row.Scan(&view.ID, &view.GroupID, &source, &view.Code, &view.Name, &view.QuotaGB, &view.ValidityDays, &view.PriceMMK, &view.DeviceLimit, &view.Active, &view.CreatedAt, &view.UpdatedAt, &view.UnlimitedData, &view.UnlimitedValidity)
	if source.Valid {
		view.SourcePlanID = &source.Int64
	}
	return view, err
}

const groupPlanSelect = `SELECT id,group_id,source_plan_id,code,name,quota_gb,validity_days,price_mmk,device_limit,active,created_at,updated_at,unlimited_data,unlimited_validity FROM group_plans`

func groupPlansListHandler(shop *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		group, err := groupPlanID(r, "group_id")
		if err != nil {
			groupPlanResponse(w, err)
			return
		}
		var exists int
		if err := shop.QueryRowContext(r.Context(), "SELECT 1 FROM server_groups WHERE id=?", group).Scan(&exists); err != nil {
			groupPlanResponse(w, err)
			return
		}
		rows, err := shop.QueryContext(r.Context(), groupPlanSelect+" WHERE group_id=? ORDER BY code,id", group)
		if err != nil {
			groupPlanResponse(w, err)
			return
		}
		defer rows.Close()
		items := []groupPlanView{}
		for rows.Next() {
			item, err := scanGroupPlan(rows)
			if err != nil {
				groupPlanResponse(w, err)
				return
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			groupPlanResponse(w, err)
			return
		}
		customerJSON(w, items)
	}
}
func parseGroupPlanForm(r *http.Request, source *groupPlanInput) (groupPlanInput, error) {
	input := groupPlanInput{Active: true}
	if source != nil {
		input = *source
	}
	if raw := r.PostForm.Get("source_plan_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			return input, errInvalid
		}
		input.SourcePlanID = &id
	}
	if raw := r.PostForm.Get("code"); raw != "" {
		input.Code = strings.TrimSpace(raw)
	}
	if raw := r.PostForm.Get("name"); raw != "" {
		input.Name = strings.TrimSpace(raw)
	}
	if raw := r.PostForm.Get("quota_gb"); raw != "" {
		input.QuotaGB = strings.TrimSpace(raw)
	}
	for key, target := range map[string]*int64{"validity_days": &input.ValidityDays, "price_mmk": &input.PriceMMK, "device_limit": &input.DeviceLimit} {
		if raw := r.PostForm.Get(key); raw != "" {
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return input, errInvalid
			}
			*target = value
		}
	}
	if raw := r.PostForm.Get("active"); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return input, errInvalid
		}
		input.Active = value
	}
	for key, target := range map[string]*bool{"unlimited_data": &input.UnlimitedData, "unlimited_validity": &input.UnlimitedValidity} {
		if r.PostForm.Has(key) {
			v, e := strconv.ParseBool(r.PostForm.Get(key))
			if e != nil {
				return input, errInvalid
			}
			*target = v
		}
	}
	if input.UnlimitedData {
		if _, e := quotaFromGB(input.QuotaGB); e != nil {
			input.QuotaGB = "1"
		}
	}
	if input.UnlimitedData && input.QuotaGB == "" {
		input.QuotaGB = "1"
	}
	if input.UnlimitedValidity && input.ValidityDays == 0 {
		input.ValidityDays = 1
	}
	if !groupPlanCodePattern.MatchString(input.Code) || input.Name == "" || len(input.Name) > 120 || strings.ContainsAny(input.Name, "\x00\r\n") ||
		input.ValidityDays < 1 || input.ValidityDays > 3650 || input.PriceMMK < 1 || input.PriceMMK > 1000000000000 || input.DeviceLimit < 1 || input.DeviceLimit > 10000 {
		return input, errInvalid
	}
	if _, _, err := termValues(input.QuotaGB, input.ValidityDays, input.unlimitedTerms); err != nil {
		return input, errInvalid
	}
	return input, nil
}

func sourceGroupPlan(ctx context.Context, db schemaReader, group, sourceID int64) (groupPlanInput, error) {
	var input groupPlanInput
	var name, quota string
	var days, price, devices int64
	var active bool
	if err := db.QueryRowContext(ctx, `SELECT name,quota_gb,validity_days,price_mmk,device_limit,active
		FROM shop_plans WHERE id=?`, sourceID).Scan(&name, &quota, &days, &price, &devices, &active); err != nil {
		return input, err
	}
	input = groupPlanInput{SourcePlanID: &sourceID, Code: fmt.Sprintf("legacy-%d", sourceID), Name: name, QuotaGB: quota,
		ValidityDays: days, PriceMMK: price, DeviceLimit: devices, Active: active}
	var err error
	input.unlimitedTerms, err = readUnlimitedTerms(ctx, db, "shop_plans", sourceID)
	if err != nil {
		return input, err
	}
	var assigned int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM group_plans WHERE group_id=? AND source_plan_id=?", group, sourceID).Scan(&assigned); err != nil {
		return input, err
	}
	if assigned != 0 {
		return input, errConflict
	}
	return input, nil
}

func groupPlanAudit(ctx context.Context, c *sql.Conn, actor securityActor, username string, group, plan int64, action string, details any, stamp string) error {
	encoded, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, `INSERT INTO group_plan_audit(group_plan_id,group_id,actor_account_id,actor_username,actor_role,action,details,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, plan, group, actor.ID, username, actor.Role, action, string(encoded), stamp)
	return err
}

func loadPlanActor(ctx context.Context, security securityStore, token string, now time.Time) (securityActor, string, error) {
	actor, username, err := mutationActor(ctx, security, token, now)
	if err != nil || !actor.allows("plans") {
		return securityActor{}, "", errPanelAuth
	}
	return actor, username, nil
}

func groupPlanCreateHandler(shop *sql.DB, security securityStore, clock func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		group, err := groupPlanID(r, "group_id")
		if err != nil {
			groupPlanResponse(w, err)
			return
		}
		input := groupPlanInput{Active: true}
		if raw := r.PostForm.Get("source_plan_id"); raw != "" {
			source, parseErr := strconv.ParseInt(raw, 10, 64)
			if parseErr != nil || source < 1 {
				groupPlanResponse(w, errInvalid)
				return
			}
			input, err = sourceGroupPlan(r.Context(), shop, group, source)
			if err != nil {
				groupPlanResponse(w, err)
				return
			}
		}
		input, err = parseGroupPlanForm(r, &input)
		if err != nil {
			groupPlanResponse(w, err)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		now, ctx := clock(), r.Context()
		var created int64
		err = financeTransaction(ctx, shop, func(c *sql.Conn) error {
			actor, username, err := loadPlanActor(ctx, security, cookie.Value, now)
			if err != nil {
				return err
			}
			var exists int
			if err := c.QueryRowContext(ctx, "SELECT 1 FROM server_groups WHERE id=?", group).Scan(&exists); err != nil {
				return err
			}
			stamp := now.UTC().Format(time.RFC3339Nano)
			var source any
			if input.SourcePlanID != nil {
				source = *input.SourcePlanID
			}
			result, err := c.ExecContext(ctx, `INSERT INTO group_plans(group_id,source_plan_id,code,name,quota_gb,validity_days,price_mmk,device_limit,active,created_at,updated_at)
				VALUES(?,?,?,?,?,?,?,?,?,?,?)`, group, source, input.Code, input.Name, input.QuotaGB, input.ValidityDays, input.PriceMMK, input.DeviceLimit, input.Active, stamp, stamp)
			if err != nil {
				return err
			}
			created, err = result.LastInsertId()
			if err != nil {
				return err
			}
			if err := setUnlimitedTerms(ctx, c, "group_plans", created, input.unlimitedTerms); err != nil {
				return err
			}
			if err := recordGroupPlanPriceRevision(ctx, c, created, stamp); err != nil {
				return err
			}
			return groupPlanAudit(ctx, c, actor, username, group, created, "created", input, stamp)
		})
		if err != nil {
			groupPlanResponse(w, err)
			return
		}
		w.Header().Set("Location", fmt.Sprintf("/api/groups/%d/plans/%d", group, created))
		w.WriteHeader(http.StatusCreated)
	}
}

func groupPlanUpdateHandler(shop *sql.DB, security securityStore, clock func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		group, gErr := groupPlanID(r, "group_id")
		plan, pErr := groupPlanID(r, "plan_id")
		if gErr != nil || pErr != nil {
			groupPlanResponse(w, errInvalid)
			return
		}
		var existing groupPlanView
		var src sql.NullInt64
		if err := shop.QueryRowContext(r.Context(), groupPlanSelect+" WHERE group_id=? AND id=?", group, plan).Scan(&existing.ID, &existing.GroupID, &src, &existing.Code, &existing.Name, &existing.QuotaGB, &existing.ValidityDays, &existing.PriceMMK, &existing.DeviceLimit, &existing.Active, &existing.CreatedAt, &existing.UpdatedAt, &existing.UnlimitedData, &existing.UnlimitedValidity); err != nil {
			groupPlanResponse(w, err)
			return
		}
		if src.Valid {
			existing.SourcePlanID = &src.Int64
		}
		if r.PostForm.Has("source_plan_id") {
			groupPlanResponse(w, errInvalid)
			return
		}
		input, err := parseGroupPlanForm(r, &groupPlanInput{SourcePlanID: existing.SourcePlanID, Code: existing.Code, Name: existing.Name, QuotaGB: existing.QuotaGB, ValidityDays: existing.ValidityDays, PriceMMK: existing.PriceMMK, DeviceLimit: existing.DeviceLimit, Active: existing.Active, unlimitedTerms: existing.unlimitedTerms})
		if err != nil {
			groupPlanResponse(w, err)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		now, ctx := clock(), r.Context()
		err = financeTransaction(ctx, shop, func(c *sql.Conn) error {
			actor, username, err := loadPlanActor(ctx, security, cookie.Value, now)
			if err != nil {
				return err
			}
			var old groupPlanView
			if err := c.QueryRowContext(ctx, groupPlanSelect+" WHERE group_id=? AND id=?", group, plan).Scan(&old.ID, &old.GroupID, &src, &old.Code, &old.Name, &old.QuotaGB, &old.ValidityDays, &old.PriceMMK, &old.DeviceLimit, &old.Active, &old.CreatedAt, &old.UpdatedAt, &old.UnlimitedData, &old.UnlimitedValidity); err != nil {
				return err
			}
			stamp := now.UTC().Format(time.RFC3339Nano)
			if _, err := c.ExecContext(ctx, `UPDATE group_plans SET code=?,name=?,quota_gb=?,validity_days=?,price_mmk=?,device_limit=?,active=?,updated_at=? WHERE id=? AND group_id=?`,
				input.Code, input.Name, input.QuotaGB, input.ValidityDays, input.PriceMMK, input.DeviceLimit, input.Active, stamp, plan, group); err != nil {
				return err
			}
			if err := setUnlimitedTerms(ctx, c, "group_plans", plan, input.unlimitedTerms); err != nil {
				return err
			}
			if err := recordGroupPlanPriceRevision(ctx, c, plan, stamp); err != nil {
				return err
			}
			return groupPlanAudit(ctx, c, actor, username, group, plan, "updated", map[string]any{"old": old, "new": input}, stamp)
		})
		if err != nil {
			groupPlanResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func groupPlanDeleteHandler(shop *sql.DB, security securityStore, clock func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		group, gErr := groupPlanID(r, "group_id")
		plan, pErr := groupPlanID(r, "plan_id")
		if gErr != nil || pErr != nil || r.PostForm.Get("confirm") != "true" {
			groupPlanResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		now, ctx := clock(), r.Context()
		err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
			actor, username, err := loadPlanActor(ctx, security, cookie.Value, now)
			if err != nil {
				return err
			}
			var view groupPlanView
			var source sql.NullInt64
			if err := c.QueryRowContext(ctx, groupPlanSelect+" WHERE group_id=? AND id=?", group, plan).Scan(&view.ID, &view.GroupID, &source, &view.Code, &view.Name, &view.QuotaGB, &view.ValidityDays, &view.PriceMMK, &view.DeviceLimit, &view.Active, &view.CreatedAt, &view.UpdatedAt, &view.UnlimitedData, &view.UnlimitedValidity); err != nil {
				return err
			}
			var refs int
			if err := c.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM orders WHERE group_plan_id=?)+(SELECT count(*) FROM key_renewals WHERE group_plan_id=?)", plan, plan).Scan(&refs); err != nil {
				return err
			}
			if refs != 0 {
				return errConflict
			}
			if err := groupPlanAudit(ctx, c, actor, username, group, plan, "deleted", view, now.UTC().Format(time.RFC3339Nano)); err != nil {
				return err
			}
			_, err = c.ExecContext(ctx, "DELETE FROM group_plans WHERE id=? AND group_id=?", plan, group)
			return err
		})
		if err != nil {
			groupPlanResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func groupPlanResponse(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errInvalid):
		http.Error(w, "invalid group plan request", http.StatusBadRequest)
	case errors.Is(err, errPanelAuth):
		http.Error(w, "permission denied", http.StatusForbidden)
	case errors.Is(err, errConflict):
		http.Error(w, "group plan conflicts with existing records", http.StatusConflict)
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "group or group plan not found", http.StatusNotFound)
	case err != nil:
		http.Error(w, "group plan service unavailable", http.StatusServiceUnavailable)
	default:
		http.Error(w, "group plan service unavailable", http.StatusServiceUnavailable)
	}
}
