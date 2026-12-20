package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

type reviewChange struct {
	kind, action, reason, key string
	ref, revision             int64
}

func (s financeStore) changeReview(ctx context.Context, token string, in reviewChange, now time.Time) error {
	// Generic notes cannot authorize settlement or mutation of these projections.
	switch in.kind {
	case "checkout", "manual", "free_key", "renewal":
	default:
		return errInvalid
	}
	switch in.reason {
	case "evidence_missing", "identity_conflict", "financial_conflict", "awaiting_panel", "verified_terminal":
	default:
		return errInvalid
	}
	switch in.action {
	case "open", "defer", "resolve", "note", "request_evidence":
	default:
		return errInvalid
	}
	if in.ref < 1 || in.revision < 0 || !sessionPattern.MatchString(in.key) {
		return errInvalid
	}
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		actor, err := s.security.session(ctx, token, now)
		if err != nil || !actor.allows("customers") || !actor.allows("keys") || !actor.allows("renewals") {
			return errPanelAuth
		}
		if fresh, e := s.security.recentVerification(ctx, token, now); e != nil || !fresh {
			return errPanelAuth
		}
		var old reviewChange
		err = c.QueryRowContext(ctx, "SELECT kind,ref,revision-1,action,reason FROM recovery_history WHERE actor=? AND request_key=?", actor.ID, in.key).Scan(&old.kind, &old.ref, &old.revision, &old.action, &old.reason)
		if err == nil {
			old.key = in.key
			if old == in {
				return nil
			}
			return errConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var native string
		if e := c.QueryRowContext(ctx, recoveryListSQL+" SELECT state FROM operations WHERE kind=? AND id=?", in.kind, in.ref).Scan(&native); e != nil {
			return e
		}
		before := "none"
		var revision int64
		err = c.QueryRowContext(ctx, "SELECT state,revision FROM recovery_reviews WHERE kind=? AND ref=?", in.kind, in.ref).Scan(&before, &revision)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if revision != in.revision {
			return errConflict
		}
		after := before
		switch in.action {
		case "request_evidence":
			if before != "open" || (native != "unknown" && native != "recovery") {
				return errConflict
			}
			var requested int
			if err = c.QueryRowContext(ctx, "SELECT count(*) FROM recovery_history WHERE kind=? AND ref=? AND action='request_evidence'", in.kind, in.ref).Scan(&requested); err != nil {
				return err
			}
			if requested != 0 {
				return errConflict
			}
		case "open":
			if before == "open" {
				return errConflict
			}
			after = "open"
		case "note":
			if before != "open" && before != "deferred" {
				return errConflict
			}
		case "defer":
			if before != "open" {
				return errConflict
			}
			after = "deferred"
		case "resolve":
			if before != "open" && before != "deferred" || in.reason != "verified_terminal" {
				return errConflict
			}
			switch native {
			case "completed", "complete", "refunded", "declined":
			default:
				return errConflict
			}
			after = "resolved"
		}
		var recent int
		if err = c.QueryRowContext(ctx, "SELECT count(*) FROM recovery_history WHERE actor=? AND at>=?", actor.ID, now.Unix()-60).Scan(&recent); err != nil {
			return err
		}
		if recent >= 20 {
			return errThrottled
		}
		if _, err = c.ExecContext(ctx, `INSERT INTO recovery_reviews VALUES(?,?,?,?) ON CONFLICT(kind,ref) DO UPDATE SET revision=excluded.revision,state=excluded.state`, in.kind, in.ref, revision+1, after); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO recovery_history(kind,ref,revision,actor,request_key,action,reason,before_state,after_state,native_state,at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, in.kind, in.ref, revision+1, actor.ID, in.key, in.action, in.reason, before, after, native, now.Unix())
		if err != nil || in.action == "note" {
			return err
		}
		recipient, err := (monitoringWorker{admin: s.security.db}).ownerRecipient(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		const fallback = "ပြန်လည်စစ်ဆေးမှု {kind} #{ref} — {state}"
		const template = "operation_recovery_review"
		if _, err = c.ExecContext(ctx, "INSERT OR IGNORE INTO bot_message_templates(template_key,body) VALUES(?,?)", template, fallback); err != nil {
			return err
		}
		var body string
		if err = c.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key=?", template).Scan(&body); err != nil {
			return err
		}
		body = renderTelegramTemplate(template, body, fallback, map[string]string{"kind": in.kind, "ref": strconv.FormatInt(in.ref, 10), "state": after})
		_, err = c.ExecContext(ctx, `INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES(?,?,'recovery_owner',?,?)`, fmt.Sprintf("review:%s:%d:%d", in.kind, in.ref, revision+1), recipient, body, now.UTC().Format(time.RFC3339Nano))
		return err
	})
}

func mountRecoveryReview(mux *http.ServeMux, s financeStore, authorize func(http.ResponseWriter, *http.Request, string, bool) (string, bool), clock func() time.Time) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		for _, p := range []string{"keys", "customers"} {
			if _, ok := authorize(w, r, p, false); !ok {
				return
			}
		}
		token, ok := authorize(w, r, "renewals", r.Method == "POST")
		if !ok {
			return
		}
		ref, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || ref < 1 {
			http.Error(w, "invalid operation", 400)
			return
		}
		kind := r.PathValue("kind")
		if r.Method == "GET" {
			after, e := optionalPositiveQuery(r, "after")
			if e != nil {
				http.Error(w, "invalid cursor", 400)
				return
			}
			rows, e := s.shop.QueryContext(r.Context(), `SELECT revision,actor,action,reason,before_state,after_state,native_state,at FROM recovery_history WHERE kind=? AND ref=? AND revision>? ORDER BY revision LIMIT 50`, kind, ref, after)
			if e != nil {
				http.Error(w, "history unavailable", 503)
				return
			}
			defer rows.Close()
			type record struct {
				Revision, Actor, At                   int64
				Action, Reason, Before, After, Native string
				Evidence                              recoveryProvenance `json:"evidence"`
			}
			items := []record{}
			for rows.Next() {
				var v record
				if e = rows.Scan(&v.Revision, &v.Actor, &v.Action, &v.Reason, &v.Before, &v.After, &v.Native, &v.At); e != nil {
					http.Error(w, "history unavailable", 503)
					return
				}
				v.Evidence = recoveryEvidenceProvenance(kind, ref, v.Actor, v.At, v.Action, clock())
				items = append(items, v)
			}
			if rows.Err() != nil {
				http.Error(w, "history unavailable", 503)
				return
			}
			customerJSON(w, items)
			return
		}
		rev, e := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		if e != nil {
			http.Error(w, "invalid revision", 400)
			return
		}
		e = s.changeReview(r.Context(), token, reviewChange{kind, r.PostForm.Get("action"), r.PostForm.Get("reason"), r.PostForm.Get("request_key"), ref, rev}, clock())
		if e == errThrottled {
			http.Error(w, "too many requests", 429)
			return
		}
		if e != nil {
			transferAPIError(w, transferHTTPStatus(e), transferErrorCode(e))
			return
		}
		w.WriteHeader(204)
	}
	mux.HandleFunc("GET /api/recovery/operations/{kind}/{id}/history", handler)
	mux.HandleFunc("POST /api/recovery/operations/{kind}/{id}/review", handler)
}
