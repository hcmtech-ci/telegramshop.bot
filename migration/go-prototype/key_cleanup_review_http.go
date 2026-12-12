package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

type panelCleanupPolicyView struct {
	Mode        string            `json:"mode"`
	Version     string            `json:"declared_version"`
	Capability  cleanupCapability `json:"capability"`
	ManagedKeys int               `json:"potentially_affected_keys"`
	Revision    int64             `json:"revision"`
}

func readCleanupPanelPolicy(ctx context.Context, db schemaReader, panel int64) (panelCleanupPolicyView, error) {
	var v panelCleanupPolicyView
	err := db.QueryRowContext(ctx, `SELECT coalesce(c.mode,'manual_review'),coalesce(c.declared_version,''),
		(SELECT count(*) FROM go_provisioning_operations o JOIN orders k ON k.id=o.order_id WHERE o.panel_id=p.id AND o.state='completed' AND k.deleted_at IS NULL)+
		(SELECT count(*) FROM go_free_key_operations o JOIN free_keys k ON k.id=o.free_key_id WHERE o.panel_id=p.id AND o.state='completed' AND k.deleted_at IS NULL),
		coalesce((SELECT max(id) FROM capacity_audit WHERE panel_id=p.id AND action LIKE 'cleanup_panel_policy:%'),0)
		FROM panels p LEFT JOIN panel_cleanup_policy c ON c.panel_id=p.id WHERE p.id=?`, panel).Scan(&v.Mode, &v.Version, &v.ManagedKeys, &v.Revision)
	v.Capability = upstreamCleanupCapability(v.Version)
	return v, err
}

func panelCleanupPolicyHandler(shop *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			capacityResponse(w, errInvalid)
			return
		}
		view, err := readCleanupPanelPolicy(r.Context(), shop, id)
		if err != nil {
			cleanupReviewResponse(w, err)
			return
		}
		customerJSON(w, view)
	}
}

func cleanupReviewResponse(w http.ResponseWriter, err error) {
	if err == errConflict {
		http.Error(w, "cleanup review is stale or conflicts with current state", http.StatusConflict)
		return
	}
	capacityResponse(w, err)
}

func panelCleanupPolicyWriteHandler(shop *sql.DB, security securityStore, clock func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		panel, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		revision, rErr := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
		count, cErr := strconv.Atoi(r.PostForm.Get("expected_affected_keys"))
		mode, version := r.PostForm.Get("mode"), r.PostForm.Get("declared_version")
		if err != nil || rErr != nil || cErr != nil || panel < 1 || revision < 0 || count < 0 || r.PostForm.Get("confirm") != "true" ||
			(mode != "manual_review" && mode != "disabled") || (version != "" && version != "v2.8.11" && version != "v3.12.0") {
			capacityResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		ctx, now := r.Context(), clock()
		err = financeTransaction(ctx, shop, func(c *sql.Conn) error {
			actor, user, err := mutationActor(ctx, security, cookie.Value, now)
			verified, vErr := security.recentVerification(ctx, cookie.Value, now)
			if err != nil || actor.Role != "owner" || vErr != nil || !verified {
				return errPanelAuth
			}
			live, err := readCleanupPanelPolicy(ctx, c, panel)
			if err != nil {
				return err
			}
			if live.Revision != revision || live.ManagedKeys != count {
				return errConflict
			}
			if live.Mode == mode && live.Version == version {
				return nil
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO panel_cleanup_policy VALUES(?,?,?) ON CONFLICT(panel_id) DO UPDATE SET mode=excluded.mode,declared_version=excluded.declared_version`, panel, mode, version); err != nil {
				return err
			}
			_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,actor_account_id,actor_username,actor_role,action,created_at)
				VALUES(?,?,?,?,?,?)`, panel, actor.ID, user, actor.Role, "cleanup_panel_policy:"+mode+":"+version, now.UTC().Format(time.RFC3339Nano))
			return err
		})
		if err != nil {
			cleanupReviewResponse(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func cleanupReviewWriteHandler(shop *sql.DB, security securityStore, clock func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		kind, expected, next := r.PathValue("kind"), r.PostForm.Get("expected_state"), r.PostForm.Get("state")
		revision, revErr := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
		if err != nil || revErr != nil || revision < 0 || id < 1 || (kind != "order" && kind != "free") || expected == "" || r.PostForm.Get("confirm") != "true" {
			capacityResponse(w, errInvalid)
			return
		}
		switch next {
		case "pending_review", "reviewed", "deferred", "rejected", "awaiting_remote_status", "manual_intervention":
		default:
			capacityResponse(w, errInvalid)
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		ctx, now := r.Context(), clock()
		err = financeTransaction(ctx, shop, func(c *sql.Conn) error {
			actor, _, err := mutationActor(ctx, security, cookie.Value, now)
			verified, vErr := security.recentVerification(ctx, cookie.Value, now)
			if err != nil || !actor.allows("keys") || vErr != nil || !verified {
				return errPanelAuth
			}
			key, err := loadManagedCleanupKey(ctx, c, kind, id)
			if err != nil {
				return err
			}
			var prior, owner string
			var currentRevision int64
			if err := c.QueryRowContext(ctx, `SELECT coalesce((SELECT state FROM key_cleanup_reviews WHERE key_kind=? AND key_id=?),'none'),
				coalesce((SELECT provisioning_id FROM key_cleanup_reviews WHERE key_kind=? AND key_id=?),''),
				coalesce((SELECT max(id) FROM key_cleanup_review_events WHERE key_kind=? AND key_id=?),0)`, kind, id, kind, id, kind, id).Scan(&prior, &owner, &currentRevision); err != nil {
				return err
			}
			if publicRetentionState(prior) != expected || currentRevision != revision || owner != "" && owner != key.Operation || prior == "confirmed_deletion" {
				return errConflict
			}
			if publicRetentionState(prior) == next {
				return nil
			}
			if prior == "none" && next != "pending_review" || next == "awaiting_remote_status" && prior != "reviewed" {
				return errConflict
			}
			if next == "awaiting_remote_status" {
				renewalKind := "o"
				if kind == "free" {
					renewalKind = "f"
				}
				var pending bool
				if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM key_renewals WHERE status IN ('pending','reserved','recovery')
					AND ((key_kind=? AND key_id=?) OR (panel_id=? AND client_email=? COLLATE NOCASE)))`, renewalKind, id, key.Panel, key.Email).Scan(&pending); err != nil {
					return err
				}
				if pending {
					return errConflict
				}
			}
			stamp := now.UTC().Format(time.RFC3339Nano)
			storedNext := next
			if next == "awaiting_remote_status" {
				storedNext = "awaiting_external_verification"
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO key_cleanup_reviews VALUES(?,?,?,?,?,?) ON CONFLICT(key_kind,key_id)
				DO UPDATE SET state=excluded.state,actor_account_id=excluded.actor_account_id,updated_at=excluded.updated_at`, kind, id, key.Operation, storedNext, actor.ID, stamp); err != nil {
				return err
			}
			_, err = c.ExecContext(ctx, "INSERT INTO key_cleanup_review_events(key_kind,key_id,prior_state,new_state,actor_account_id,created_at) VALUES(?,?,?,?,?,?)", kind, id, prior, storedNext, actor.ID, stamp)
			return err
		})
		if err != nil {
			cleanupReviewResponse(w, err)
			return
		}
		w.Header().Set("X-Key-Retention-Review", fmt.Sprint(publicRetentionState(next)))
		w.WriteHeader(http.StatusNoContent)
	}
}
