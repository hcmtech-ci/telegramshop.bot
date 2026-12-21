package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var botCredentialPattern = regexp.MustCompile(`^[0-9]{5,16}:[A-Za-z0-9_-]{20,128}$`)

const botCredentialDomain = "hcm-telegram-bot-v1:"

type consoleBotOptions struct {
	api             *telegramAPI
	interval, quota int
	enabled         bool
	validate        func(context.Context, string) bool
}

type botSettings struct {
	token                     string
	interval, quota, revision int
}

func loadBotSettings(ctx context.Context, db *sql.DB, key, fallback string, interval, quota int) (botSettings, error) {
	v := botSettings{token: fallback, interval: interval, quota: quota}
	var encrypted sql.NullString
	err := db.QueryRowContext(ctx, "SELECT token_enc,reminder_minutes,low_quota_percent,revision FROM console_bot_settings WHERE id=1").Scan(&encrypted, &v.interval, &v.quota, &v.revision)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	if encrypted.Valid {
		raw, e := openFernet(key, encrypted.String, 4096)
		if e != nil || !strings.HasPrefix(string(raw), botCredentialDomain) {
			return v, errInvalid
		}
		v.token = strings.TrimPrefix(string(raw), botCredentialDomain)
		if !botCredentialPattern.MatchString(v.token) {
			return v, errInvalid
		}
	}
	if v.interval < 1 || v.interval > 1440 || v.quota < 1 || v.quota > 50 || v.revision < 1 {
		return v, errInvalid
	}
	return v, nil
}

func validateTelegramCredential(ctx context.Context, token string) bool {
	if !botCredentialPattern.MatchString(token) {
		return false
	}
	return verifyTelegramBot(ctx, newTelegramAPI(token))
}

func verifyTelegramBot(ctx context.Context, api *telegramAPI) bool {
	var me struct {
		ID    int64 `json:"id"`
		IsBot bool  `json:"is_bot"`
	}
	return api.call(ctx, "getMe", map[string]any{}, &me) == nil && me.ID > 0 && me.IsBot
}

func mountConsoleBotSettings(mux *http.ServeMux, shop *sql.DB, sec securityStore, check systemActorCheck, clock func() time.Time, fallback string, opt consoleBotOptions) {
	var changed atomic.Bool
	if opt.interval < 1 {
		opt.interval = 15
	}
	if opt.quota < 1 {
		opt.quota = 10
	}
	validate := opt.validate
	if validate == nil {
		validate = validateTelegramCredential
	}
	mux.HandleFunc("GET /api/console/bot-settings", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := check(w, r, "owner", false, false)
		if !ok {
			return
		}
		v, err := loadBotSettings(r.Context(), shop, sec.key, fallback, opt.interval, opt.quota)
		if err != nil {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, map[string]any{"configured": v.token != "", "enabled": opt.enabled, "reminder_minutes": v.interval, "low_quota_percent": v.quota, "revision": v.revision, "restart_required": changed.Load()})
	})
	mux.HandleFunc("POST /api/console/bot-settings", func(w http.ResponseWriter, r *http.Request) {
		a, session, ok := check(w, r, "owner", true, true)
		if !ok {
			return
		}
		for k := range r.PostForm {
			if k != "csrf" && k != "token" && k != "reminder_minutes" && k != "low_quota_percent" && k != "revision" {
				systemFailure(w, 400)
				return
			}
		}
		interval, e1 := strconv.Atoi(r.PostForm.Get("reminder_minutes"))
		quota, e2 := strconv.Atoi(r.PostForm.Get("low_quota_percent"))
		revision, e3 := strconv.Atoi(r.PostForm.Get("revision"))
		token := strings.TrimSpace(r.PostForm.Get("token"))
		if e1 != nil || e2 != nil || e3 != nil || interval < 1 || interval > 1440 || quota < 1 || quota > 50 || revision < 0 || (token != "" && !botCredentialPattern.MatchString(token)) {
			systemFailure(w, 400)
			return
		}
		// Validate outside the database transaction. Never return provider errors.
		var encrypted any
		if token != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			valid := validate(ctx, token)
			cancel()
			if !valid {
				systemFailure(w, 400)
				return
			}
			sealed, e := sealFernet(sec.key, []byte(botCredentialDomain+token), clock())
			if e != nil {
				systemFailure(w, 503)
				return
			}
			encrypted = sealed
		}
		current, e := sec.session(r.Context(), session, clock())
		if e != nil || current.ID != a.ID || !current.allows("owner") {
			systemFailure(w, 403)
			return
		}
		err := financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			var existing int
			e := c.QueryRowContext(r.Context(), "SELECT revision FROM console_bot_settings WHERE id=1").Scan(&existing)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if existing != revision {
				return errConflict
			}
			if existing == 0 {
				_, e = c.ExecContext(r.Context(), "INSERT INTO console_bot_settings(id,token_enc,reminder_minutes,low_quota_percent,revision,updated_at) VALUES(1,?,?,?,?,?)", encrypted, interval, quota, 1, clock().Unix())
			} else {
				_, e = c.ExecContext(r.Context(), "UPDATE console_bot_settings SET token_enc=coalesce(?,token_enc),reminder_minutes=?,low_quota_percent=?,revision=revision+1,updated_at=? WHERE id=1 AND revision=?", encrypted, interval, quota, clock().Unix(), revision)
			}
			if e != nil {
				return e
			}
			return systemAudit(r.Context(), c, a.ID, "bot_settings_updated", "telegram", clock())
		})
		if errors.Is(err, errConflict) {
			systemFailure(w, 409)
			return
		}
		if err != nil {
			systemFailure(w, 503)
			return
		}
		changed.Store(true)
		w.WriteHeader(204)
	})
}
