package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type freeRenewalReview struct {
	unlimitedTerms
	Nonce                                   string
	Actor, Customer, KeyID, Bytes, Days, At int64
	Kind, Reason                            string
	Review                                  consoleRenewalReview
}

func freeReviewMAC(token string, data []byte) []byte {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("console-free-renewal-v1:"))
	mac.Write(data)
	return mac.Sum(nil)
}
func signFreeReview(token string, v freeRenewalReview) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(freeReviewMAC(token, b))
}
func parseFreeReview(token, raw string, now time.Time) (freeRenewalReview, error) {
	var v freeRenewalReview
	parts := strings.Split(raw, ".")
	if len(raw) > 4096 || len(parts) != 2 {
		return v, errInvalid
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		return v, errInvalid
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil || !hmac.Equal(sig, freeReviewMAC(token, b)) || json.Unmarshal(b, &v) != nil {
		return v, errInvalid
	}
	if v.At > now.UnixMilli() || now.UnixMilli()-v.At > 60000 || v.Nonce == "" {
		return v, errInvalid
	}
	return v, nil
}

func freeRenewalKey(ctx context.Context, db schemaReader, kind string, id int64) (renewalOperation, error) {
	var op renewalOperation
	if id < 1 || (kind != "o" && kind != "f") {
		return op, errInvalid
	}
	op.KeyKind, op.KeyID = kind, id
	query := "SELECT user_id,panel_id,inbound_id,client_info FROM orders WHERE id=? AND status='completed' AND deleted_at IS NULL"
	if kind == "f" {
		query = "SELECT user_id,panel_id,inbound_id,client_info FROM free_keys WHERE id=? AND deleted_at IS NULL"
	}
	var raw string
	if e := db.QueryRowContext(ctx, query, id).Scan(&op.Customer, &op.Panel, &op.Inbound, &raw); e != nil {
		return op, e
	}
	var client issuedClient
	if json.Unmarshal([]byte(raw), &client) != nil || client.ID == "" || !validXUIEmail(client.Email) || op.Panel < 1 || op.Inbound < 1 {
		return op, errInvalid
	}
	op.Email = client.Email
	return op, nil
}

// The authorization is durable and unique per signed review. It records the
// administrator and reason without creating a wallet ledger entry.
func createFreeRenewal(ctx context.Context, s financeStore, token string, v freeRenewalReview, now time.Time) (int64, bool, error) {
	actor, _, err := s.financialActor(ctx, token, "renewals", now)
	if err != nil || actor != v.Actor {
		return 0, false, errInvalid
	}
	a, e := s.security.session(ctx, token, now)
	if e != nil || !a.allows("keys") {
		return 0, false, errInvalid
	}
	if ok, e := s.security.recentVerification(ctx, token, now); e != nil || !ok {
		return 0, false, errInvalid
	}
	var id int64
	created := false
	err = financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		action := "free-renewal-authorization:" + v.Nonce
		var priorActor int64
		e := c.QueryRowContext(ctx, "SELECT target_id,admin_id FROM go_financial_actions WHERE id=? AND kind='free-renewal-authorization'", action).Scan(&id, &priorActor)
		if e == nil {
			if priorActor != actor {
				return errConflict
			}
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		op, e := freeRenewalKey(ctx, c, v.Kind, v.KeyID)
		if e != nil || op.Customer != v.Customer {
			return errConflict
		}
		if e = emergencyGuard(ctx, c, op.Panel); e != nil {
			return e
		}
		if e = guardKeyRenewal(ctx, c, v.Kind, v.KeyID, now); e != nil {
			return e
		}
		var group any
		g, e := customerKeyGroupID(ctx, c, op.Customer, map[string]string{"o": "order", "f": "free"}[v.Kind], v.KeyID)
		if e == nil {
			group = g
		} else if !errors.Is(e, errConflict) {
			return e
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		res, e := c.ExecContext(ctx, `INSERT INTO key_renewals(key_kind,key_id,user_id,panel_id,inbound_id,client_email,plan_id,plan_name,purchased_bytes,duration_days,price_mmk,status,created_at,server_group_id)
  VALUES(?,?,?,?,?,?,NULL,'Administrator free renewal',?,?,0,'pending',?,?)`, v.Kind, v.KeyID, op.Customer, op.Panel, op.Inbound, op.Email, max(v.Bytes, 1), max(v.Days, 1), stamp, group)
		if e != nil {
			return e
		}
		id, e = res.LastInsertId()
		if e != nil {
			return e
		}
		if e = setUnlimitedTerms(ctx, c, "key_renewals", id, v.unlimitedTerms); e != nil {
			return e
		}
		if _, e = c.ExecContext(ctx, "INSERT INTO go_financial_actions(id,kind,target_id,admin_id,amount_mmk,reason,created_at) VALUES(?,'free-renewal-authorization',?,?,0,?,?)", action, id, actor, v.Reason, stamp); e != nil {
			return e
		}
		if _, e = c.ExecContext(ctx, "INSERT INTO key_renewal_events(renewal_id,action,actor_account_id,detail,created_at) VALUES(?,'free-authorized',?,?,?)", id, actor, v.Reason, stamp); e != nil {
			return e
		}
		created = true
		return nil
	})
	return id, created, err
}

func mountFreeRenewal(mux *http.ServeMux, s financeStore, clock func() time.Time, origin string, remote renewalRemote) {
	mux.HandleFunc("POST /api/console/free-renewals/preview", func(w http.ResponseWriter, r *http.Request) {
		actor, token, ok := consoleF05Actor(w, r, s.security, clock, origin, "renewals", true)
		if !ok {
			return
		}
		if !actor.allows("keys") {
			http.Error(w, "permission denied", 403)
			return
		}
		if remote == nil {
			http.Error(w, "unavailable", 503)
			return
		}
		kind := r.PostForm.Get("kind")
		key, _ := strconv.ParseInt(r.PostForm.Get("key_id"), 10, 64)
		reason := strings.TrimSpace(r.PostForm.Get("reason"))
		if len(reason) < 3 || len(reason) > 240 || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
			http.Error(w, "reason required", 400)
			return
		}
		modes := unlimitedTerms{UnlimitedData: r.PostForm.Get("unlimited_data") == "true", UnlimitedValidity: r.PostForm.Get("unlimited_validity") == "true"}
		days, err := strconv.ParseInt(r.PostForm.Get("days"), 10, 64)
		bytes, days, e := termValues(r.PostForm.Get("quota_gb"), days, modes)
		if e != nil || err != nil || days > 3650 {
			http.Error(w, "invalid terms", 400)
			return
		}
		op, e := freeRenewalKey(r.Context(), s.shop, kind, key)
		if e != nil {
			financialResponse(w, e)
			return
		}
		before, e := remote.Read(r.Context(), op)
		if e != nil || before.Identity == "" {
			http.Error(w, "remote evidence unavailable", 503)
			return
		}
		now := clock()
		data, tm := r.PostForm.Get("data_policy"), r.PostForm.Get("time_policy")
		if data == "keep" && tm == "keep" {
			http.Error(w, "no changes", 400)
			return
		}
		target, e := calculateRenewalTerms(before.Snapshot, bytes, days, now.UnixMilli(), data, tm, modes)
		if e != nil {
			financialResponse(w, e)
			return
		}
		nonce, e := randomToken(16)
		if e != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		v := freeRenewalReview{unlimitedTerms: modes, Nonce: nonce, Actor: actor.ID, Customer: op.Customer, KeyID: key, Bytes: bytes, Days: days, At: now.UnixMilli(), Kind: kind, Reason: reason,
			Review: consoleRenewalReview{Price: 0, Bytes: bytes, Days: days, At: now.UnixMilli(), DataPolicy: data, TimePolicy: tm, Before: before.Snapshot, IdentityHash: hashText(before.Identity), Target: target}}
		customerJSON(w, map[string]any{"price_mmk": "0", "new_quota_bytes": strconv.FormatInt(target.Quota, 10), "new_expiry_ms": target.Expiry, "review_token": signFreeReview(token, v)})
	})
	mux.HandleFunc("POST /api/console/free-renewals/confirm", func(w http.ResponseWriter, r *http.Request) {
		actor, token, ok := consoleF05Actor(w, r, s.security, clock, origin, "renewals", true)
		if !ok {
			return
		}
		if !actor.allows("keys") {
			http.Error(w, "permission denied", 403)
			return
		}
		v, e := parseFreeReview(token, r.PostForm.Get("review_token"), clock())
		if e != nil || actor.ID != v.Actor || remote == nil {
			financialResponse(w, errInvalid)
			return
		}
		id, created, e := createFreeRenewal(r.Context(), s, token, v, clock())
		if e != nil {
			financialResponse(w, e)
			return
		}
		if created {
			v.Review.ID = id
			e = s.processRenewalInternal(r.Context(), token, id, v.Review.DataPolicy, v.Review.TimePolicy, false, remote, clock(), nil, v.Review)
			if e != nil {
				customerJSON(w, map[string]any{"id": id, "state": "check-operation"})
				return
			}
		}
		var state string
		if e = s.shop.QueryRowContext(r.Context(), "SELECT status FROM key_renewals WHERE id=?", id).Scan(&state); e != nil {
			http.Error(w, "status unavailable", 503)
			return
		}
		customerJSON(w, map[string]any{"id": id, "state": state})
	})
}
