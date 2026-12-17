package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"
)

type recoveryRetryContextKey struct{}

// This resumes only never-dispatched, already-funded orders. Persisting a
// request consumes one attempt even if the process dies before dispatch.
// Repeating its key reads the outcome; it never dispatches again.
func (s financeStore) retryUnstarted(ctx context.Context, token, kind string, ref int64, key string, remote provisionRemote, now time.Time) error {
	if (kind != "checkout" && kind != "manual") || ref < 1 || !sessionPattern.MatchString(key) {
		return errInvalid
	}
	if remote == nil || s.capacity == nil {
		return errCapacityUnavailable
	}
	var panel, inbound, revision int64
	duplicate := false
	err := financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		actor, e := s.security.session(ctx, token, now)
		if e != nil || !actor.allows("keys") || !actor.allows("customers") || !actor.allows("renewals") {
			return errPanelAuth
		}
		fresh, e := s.security.recentVerification(ctx, token, now)
		if e != nil || !fresh {
			return errPanelAuth
		}
		var oldKind, action string
		var oldRef int64
		e = c.QueryRowContext(ctx, "SELECT kind,ref,action FROM recovery_history WHERE actor=? AND request_key=?", actor.ID, key).Scan(&oldKind, &oldRef, &action)
		if e == nil {
			if oldKind != kind || oldRef != ref || action != "retry_claim" {
				return errConflict
			}
			duplicate = true
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		var native, op, review string
		var eligible bool
		if e = c.QueryRowContext(ctx, recoveryListSQL+" SELECT state,panel,inbound FROM operations WHERE kind=? AND id=?", kind, ref).Scan(&native, &panel, &inbound); e != nil {
			return e
		}
		if native != "reserved" || panel < 1 || inbound < 1 {
			return errConflict
		}
		if e = c.QueryRowContext(ctx, `SELECT p.operation_id, EXISTS(SELECT 1 FROM users u WHERE u.id=o.user_id AND (coalesce(u.blocked_until,'')='' OR julianday(u.blocked_until)<=julianday(?))) FROM go_provisioning_operations p JOIN orders o ON o.id=p.order_id WHERE p.order_id=?`, now.UTC().Format(time.RFC3339Nano), ref).Scan(&op, &eligible); e != nil {
			return e
		}
		if !eligible {
			return errConflict
		}
		var amount, customer int64
		if e = c.QueryRowContext(ctx, "SELECT amount,user_id FROM orders WHERE id=?", ref).Scan(&amount, &customer); e != nil {
			return e
		}
		if amount < 0 {
			return errConflict
		}
		if amount > 0 {
			if e = verifyRefundDebit(ctx, c, op, ref, customer, amount, false); e != nil {
				return e
			}
		}
		var unsafe bool
		if e = c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM capacity_reservations WHERE operation_id=? AND state!='reserved')", op).Scan(&unsafe); e != nil {
			return e
		}
		if unsafe {
			return errConflict
		}
		if e = emergencyGuard(ctx, c, panel); e != nil {
			return e
		}
		if e = c.QueryRowContext(ctx, "SELECT revision,state FROM recovery_reviews WHERE kind=? AND ref=?", kind, ref).Scan(&revision, &review); e != nil {
			return e
		}
		if review != "open" {
			return errConflict
		}
		var count, last int64
		if e = c.QueryRowContext(ctx, "SELECT count(*),coalesce(max(at),0) FROM recovery_history WHERE kind=? AND ref=? AND action='retry_claim'", kind, ref).Scan(&count, &last); e != nil {
			return e
		}
		if count >= 3 {
			return errThrottled
		}
		if count > 0 && now.Unix() < last+(30<<count)+ref%29 {
			return errThrottled
		}
		if _, e = c.ExecContext(ctx, "UPDATE recovery_reviews SET revision=revision+1 WHERE kind=? AND ref=? AND revision=?", kind, ref, revision); e != nil {
			return e
		}
		_, e = c.ExecContext(ctx, `INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at) VALUES(?,?,?,?,?,'retry_claim','verified_unstarted','open','open','reserved',?)`, kind, ref, revision+1, actor.ID, key, now.Unix())
		return e
	})
	if err != nil {
		return err
	}
	if duplicate {
		return s.syncManualIssue(ctx, ref, now)
	}
	// Shared service rechecks authorization, original target, capacity/control
	// revisions and marks working durably before invoking the remote adapter.
	err = s.processProvision(context.WithValue(ctx, recoveryRetryContextKey{}, true), token, ref, panel, inbound, false, remote, now)
	if err == nil {
		err = s.syncManualIssue(ctx, ref, now)
	}
	action := "retry_completed"
	if err != nil {
		action = "retry_blocked"
	}
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	recordErr := financeTransaction(final, s.shop, func(c *sql.Conn) error {
		var native string
		if e := c.QueryRowContext(final, recoveryListSQL+" SELECT state FROM operations WHERE kind=? AND id=?", kind, ref).Scan(&native); e != nil {
			return e
		}
		if native == "unknown" || native == "working" {
			action = "retry_ambiguous"
		}
		return evidenceEvent(final, c, kind, ref, revision+1, native, action, time.Now().Unix())
	})
	if err != nil {
		return err
	}
	return recordErr
}

func mountRecoveryRetry(mux *http.ServeMux, s financeStore, authorize func(http.ResponseWriter, *http.Request, string, bool) (string, bool), clock func() time.Time, remote provisionRemote) {
	mux.HandleFunc("POST /api/recovery/operations/{kind}/{id}/retry", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		for _, p := range []string{"customers", "renewals"} {
			if _, ok := authorize(w, r, p, false); !ok {
				return
			}
		}
		token, ok := authorize(w, r, "keys", true)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "invalid operation", 400)
			return
		}
		err = s.retryUnstarted(r.Context(), token, r.PathValue("kind"), id, r.PostForm.Get("request_key"), remote, clock())
		if err == errThrottled {
			http.Error(w, "retry cooldown or limit reached", 429)
			return
		}
		financialResponse(w, err)
	})
}
