package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

func keyRetentionSettingsHandler(shop *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var enabled, notify bool
		var days int
		var expiry, cleanup string
		if err := shop.QueryRowContext(r.Context(), `SELECT cleanup_enabled,retention_days,expiry_lead_days,cleanup_lead_days,notify_deleted
			FROM key_retention_policy WHERE id=1`).Scan(&enabled, &days, &expiry, &cleanup, &notify); err != nil {
			capacityResponse(w, err)
			return
		}
		count, revision, err := retentionImpact(r.Context(), shop)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		customerJSON(w, map[string]any{"cleanup_enabled": enabled, "retention_days": days, "expiry_lead_days": json.RawMessage(expiry), "cleanup_lead_days": json.RawMessage(cleanup), "notify_deleted": notify, "automatic_deletion_available": false, "potentially_affected_keys": count, "revision": revision})
	}
}

func keyRetentionWriteHandler(shop *sql.DB, security securityStore, clock func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, _ := r.Cookie(sessionCookie)
		now := clock()
		ctx := r.Context()
		actor, username, err := mutationActor(ctx, security, cookie.Value, now)
		verified, verifyErr := security.recentVerification(ctx, cookie.Value, now)
		if err != nil || actor.Role != "owner" || verifyErr != nil || !verified {
			capacityResponse(w, errPanelAuth)
			return
		}
		days, err := strconv.Atoi(r.PostForm.Get("retention_days"))
		enabled, enableErr := strconv.ParseBool(r.PostForm.Get("cleanup_enabled"))
		notify, notifyErr := strconv.ParseBool(r.PostForm.Get("notify_deleted"))
		var expiry, cleanup []int
		if err != nil || enableErr != nil || notifyErr != nil || json.Unmarshal([]byte(r.PostForm.Get("expiry_lead_days")), &expiry) != nil ||
			json.Unmarshal([]byte(r.PostForm.Get("cleanup_lead_days")), &cleanup) != nil || expiry == nil || cleanup == nil || len(expiry) > 16 || len(cleanup) > 16 {
			capacityResponse(w, errInvalid)
			return
		}
		if _, err := retentionReminderSchedule(1, days, expiry, cleanup); err != nil {
			capacityResponse(w, errInvalid)
			return
		}
		expiryJSON, _ := json.Marshal(expiry)
		cleanupJSON, _ := json.Marshal(cleanup)
		conflict := false
		err = financeTransaction(ctx, shop, func(c *sql.Conn) error {
			var oldDays int
			var oldEnabled bool
			var oldExpiry string
			if err := c.QueryRowContext(ctx, "SELECT retention_days,cleanup_enabled,expiry_lead_days FROM key_retention_policy WHERE id=1").Scan(&oldDays, &oldEnabled, &oldExpiry); err != nil {
				return err
			}
			if days < oldDays || enabled && !oldEnabled {
				count, revision, err := retentionImpact(ctx, c)
				if err != nil {
					return err
				}
				expectedCount, cErr := strconv.Atoi(r.PostForm.Get("expected_affected_keys"))
				expectedRevision, rErr := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
				if r.PostForm.Get("confirm") != "true" || cErr != nil || rErr != nil || count != expectedCount || revision != expectedRevision {
					conflict = true
					return errConflict
				}
			}
			if _, err := c.ExecContext(ctx, "UPDATE key_retention_policy SET cleanup_enabled=?,retention_days=?,expiry_lead_days=?,cleanup_lead_days=?,notify_deleted=? WHERE id=1", enabled, days, string(expiryJSON), string(cleanupJSON), notify); err != nil {
				return err
			}
			stamp := now.UTC().Format(time.RFC3339Nano)
			if oldExpiry != string(expiryJSON) {
				if _, err := c.ExecContext(ctx, "UPDATE go_notification_outbox SET delivered_at=? WHERE delivered_at IS NULL AND id LIKE 'tg-retention:%'", stamp); err != nil {
					return err
				}
			}
			_, err := c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,actor_account_id,actor_username,actor_role,action,old_limit,new_limit,created_at)
				VALUES(0,?,?,?,?,?,?,?)`, actor.ID, username, actor.Role, fmt.Sprintf("key_retention_policy:enabled=%t", enabled), oldDays, days, stamp)
			return err
		})
		if conflict {
			http.Error(w, "reviewed cleanup policy confirmation required", http.StatusConflict)
			return
		}
		if err != nil {
			capacityResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func keyCleanupHistoryHandler(shop *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		offset := 0
		if value := r.URL.Query().Get("offset"); value != "" {
			var err error
			offset, err = strconv.Atoi(value)
			if err != nil || offset < 0 || offset > 1000000 {
				capacityResponse(w, errInvalid)
				return
			}
		}
		rows, err := shop.QueryContext(r.Context(), `SELECT operation_id,key_kind,key_id,panel_id,inbound_id,expiry_ms,due_ms,state,attempt_count,updated_at
			FROM key_cleanup_operations ORDER BY updated_at DESC,operation_id LIMIT 50 OFFSET ?`, offset)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var op, kind, state, at string
			var key, panel, inbound, expiry, due, attempts int64
			if err := rows.Scan(&op, &kind, &key, &panel, &inbound, &expiry, &due, &state, &attempts, &at); err != nil {
				capacityResponse(w, err)
				return
			}
			items = append(items, map[string]any{"operation_id": op, "key_kind": kind, "key_id": key, "panel_id": panel, "inbound_id": inbound, "expiry_ms": expiry, "due_ms": due, "state": state, "attempt_count": attempts, "updated_at": at})
		}
		if err := rows.Err(); err != nil {
			capacityResponse(w, err)
			return
		}
		customerJSON(w, items)
	}
}

func keyCleanupPreviewHandler(shop *sql.DB, service *capacityService, clock func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		kind := r.PathValue("kind")
		if err != nil || id < 1 || kind != "order" && kind != "free" {
			capacityResponse(w, errInvalid)
			return
		}
		ctx := r.Context()
		key, err := loadManagedCleanupKey(ctx, shop, kind, id)
		if err != nil {
			capacityResponse(w, err)
			return
		}
		renewalKind := "o"
		if kind == "free" {
			renewalKind = "f"
		}
		var pending bool
		if err := shop.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM key_renewals WHERE status IN ('pending','reserved','recovery') AND key_kind=? AND key_id=?)`, renewalKind, id).Scan(&pending); err != nil {
			capacityResponse(w, err)
			return
		}
		var state string
		if err := shop.QueryRowContext(ctx, `SELECT coalesce((SELECT state FROM key_cleanup_operations WHERE key_kind=? AND key_id=? ORDER BY updated_at DESC LIMIT 1),'none')`, kind, id).Scan(&state); err != nil {
			capacityResponse(w, err)
			return
		}
		mode, version := "manual_review", ""
		if err := shop.QueryRowContext(ctx, `SELECT coalesce((SELECT mode FROM panel_cleanup_policy WHERE panel_id=?),'manual_review'),
			coalesce((SELECT declared_version FROM panel_cleanup_policy WHERE panel_id=?),'')`, key.Panel, key.Panel).Scan(&mode, &version); err != nil {
			capacityResponse(w, err)
			return
		}
		result := map[string]any{"key_kind": kind, "key_id": id, "panel_id": key.Panel, "inbound_id": key.Inbound,
			"pending_renewal": pending, "state": state, "automatic_deletion_available": false, "eligible": false,
			"mode": mode, "capability": upstreamCleanupCapability(version), "connectivity": "unknown", "fresh": false, "identity_verified": false}
		var reviewState string
		var reviewRevision int64
		if err := shop.QueryRowContext(ctx, `SELECT coalesce((SELECT state FROM key_cleanup_reviews WHERE key_kind=? AND key_id=?),'none'),
			coalesce((SELECT max(id) FROM key_cleanup_review_events WHERE key_kind=? AND key_id=?),0)`, kind, id, kind, id).Scan(&reviewState, &reviewRevision); err != nil {
			capacityResponse(w, err)
			return
		}
		result["review_state"], result["review_revision"] = reviewState, reviewRevision
		reasons := []string{"safe_automatic_deletion_unavailable"}
		if pending {
			reasons = append(reasons, "pending_renewal")
		}
		if mode == "disabled" {
			reasons = append(reasons, "panel_cleanup_disabled")
		} else if upstreamCleanupCapability(version) != cleanupReadOnly || service == nil || service.cache == nil {
			reasons = append(reasons, "remote_adapter_unverified")
		} else {
			probeCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			client, err := service.cache.get(probeCtx, service.panels, key.Panel)
			if err != nil {
				reasons = append(reasons, "panel_unavailable")
			} else {
				reader := xuiCleanupReader{version: version, panel: key.Panel, client: client, now: clock}
				probe, err := reader.Probe(probeCtx, key)
				switch {
				case errors.Is(err, errConflict):
					result["connectivity"] = "reachable"
					reasons = append(reasons, "remote_identity_mismatch")
				case errors.Is(err, errCleanupEvidenceIncomplete):
					reasons = append(reasons, "remote_evidence_incomplete")
				case err != nil:
					reasons = append(reasons, "panel_unavailable")
				default:
					e := probe.Observation
					result["connectivity"], result["identity_verified"], result["fresh"] = "reachable", true, true
					result["observed_at"] = e.ReadAt.UTC()
					result["confirmed_expiry_ms"] = e.ExpiryMS
					if e.ExpiryMS <= 0 {
						reasons = append(reasons, "no_date_expiry")
					} else {
						var days int
						if err := shop.QueryRowContext(ctx, "SELECT retention_days FROM key_retention_policy WHERE id=1").Scan(&days); err != nil {
							capacityResponse(w, err)
							return
						}
						now := clock()
						expiry := time.UnixMilli(e.ExpiryMS).UTC()
						due := expiry.AddDate(0, 0, days)
						result["scheduled_cleanup_at"] = due
						result["expired_seconds"] = max(0, int64(now.Sub(expiry)/time.Second))
						result["retention_remaining_seconds"] = max(0, int64(due.Sub(now)/time.Second))
						result["retention_elapsed"] = !now.Before(due)
					}
				}
			}
		}
		result["blocking_reasons"] = reasons
		customerJSON(w, result)
	}
}

func retentionImpact(ctx context.Context, db schemaReader) (int, int64, error) {
	var count int
	var revision int64
	err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM go_provisioning_operations p JOIN orders k ON k.id=p.order_id WHERE p.state='completed' AND k.deleted_at IS NULL)+
		(SELECT count(*) FROM go_free_key_operations p JOIN free_keys k ON k.id=p.free_key_id WHERE p.state='completed' AND k.deleted_at IS NULL),
		coalesce((SELECT max(id) FROM capacity_audit WHERE action LIKE 'key_retention_policy:%'),0)`).Scan(&count, &revision)
	return count, revision, err
}
