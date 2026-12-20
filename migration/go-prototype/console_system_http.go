package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/scrypt"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	_ "time/tzdata"
)

var systemPasswordWork = make(chan struct{}, 2)
var avatarWork = make(chan struct{}, 2)

const maxAvatarBytes = 10 << 20

func systemText(s string, max int) bool {
	if !utf8.ValidString(s) || len([]rune(s)) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func makeAccountHash(password string, owner bool) (string, error) {
	n := utf8.RuneCountInString(password)
	minimum := 15
	if owner {
		minimum = 6
	}
	if n < minimum || n > 128 || len(password) > 512 {
		return "", errInvalid
	}
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", err
	}
	key, err := scrypt.Key([]byte(password), salt[:], 1<<17, 8, 1, 32)
	if err != nil {
		return "", err
	}
	return "scrypt-v1:" + hex.EncodeToString(salt[:]) + ":" + hex.EncodeToString(key), nil
}

// Decode only bounded raster images, then re-encode a small metadata-free PNG.
func normalizeAvatar(encoded string) ([]byte, error) {
	if len(encoded) > 1400000 {
		return nil, errInvalid
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) > 1<<20 {
		return nil, errInvalid
	}
	return normalizeAvatarBytes(raw)
}

func normalizeAvatarBytes(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > maxAvatarBytes {
		return nil, errInvalid
	}
	select {
	case avatarWork <- struct{}{}:
		defer func() { <-avatarWork }()
	default:
		return nil, errThrottled
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (kind != "png" && kind != "jpeg" && kind != "webp") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || int64(cfg.Width)*int64(cfg.Height) > 16000000 {
		return nil, errInvalid
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errInvalid
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, 512, 512))
	side := b.Dx()
	if b.Dy() < side {
		side = b.Dy()
	}
	ox, oy := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, image.Rect(ox, oy, ox+side, oy+side), draw.Src, nil)
	var out bytes.Buffer
	if err = png.Encode(&out, dst); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func systemAudit(ctx context.Context, c *sql.Conn, actor int64, action, target string, now time.Time) error {
	_, err := c.ExecContext(ctx, "INSERT INTO console_system_audit(actor_id,action,target,at) VALUES(?,?,?,?)", actor, action, target, now.Unix())
	return err
}

func systemJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func systemFailure(w http.ResponseWriter, code int) { http.Error(w, http.StatusText(code), code) }

func mountConsoleSystem(mux *http.ServeMux, sec securityStore, shop *sql.DB, origin string, clock func() time.Time, botToken string, options ...consoleBotOptions) {
	// Permissions and session status are checked on every request, including writes.
	actor := func(w http.ResponseWriter, r *http.Request, permission string, write, step bool) (securityActor, string, bool) {
		w.Header().Set("Cache-Control", "no-store")
		c, e := r.Cookie(sessionCookie)
		if e != nil || !sessionPattern.MatchString(c.Value) {
			systemFailure(w, 401)
			return securityActor{}, "", false
		}
		a, e := sec.session(r.Context(), c.Value, clock())
		if e != nil || (permission != "" && !a.allows(permission)) {
			systemFailure(w, 403)
			return a, "", false
		}
		if write {
			limit := int64(1500000)
			multipart := r.URL.Path == "/api/console/profile" && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;")
			if multipart {
				limit = maxAvatarBytes + 65536
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			if !validOrigin(r, origin) || r.ParseForm() != nil {
				systemFailure(w, 403)
				return a, "", false
			}
			if multipart && r.ParseMultipartForm(1<<20) != nil {
				systemFailure(w, 400)
				return a, "", false
			}
			if !validCSRF(c.Value, r.PostForm.Get("csrf")) {
				systemFailure(w, 403)
				return a, "", false
			}
		}
		if step {
			now := clock().Unix()
			var ok int
			if sec.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM admin_security_events WHERE account_id=? AND action=? AND created_at>? AND created_at<=?)", a.ID, financeReauthEvent(c.Value), now-300, now).Scan(&ok) != nil || ok != 1 {
				systemFailure(w, 403)
				return a, "", false
			}
		}
		return a, c.Value, true
	}
	mountConsoleRelease(mux, actor, shop, clock)
	mux.HandleFunc("GET /api/console/profile", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", false, false)
		if !ok {
			return
		}
		var username, name string
		var avatar bool
		if sec.db.QueryRowContext(r.Context(), "SELECT username FROM admin_accounts WHERE id=? AND active=1", a.ID).Scan(&username) != nil {
			systemFailure(w, 403)
			return
		}
		e := shop.QueryRowContext(r.Context(), "SELECT display_name,avatar_png IS NOT NULL FROM console_account_profiles WHERE account_id=?", a.ID).Scan(&name, &avatar)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, map[string]any{"username": username, "display_name": name, "has_avatar": avatar, "role": a.Role, "factor": a.Factor, "required": a.Required})
	})
	mux.HandleFunc("GET /api/console/profile/avatar", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", false, false)
		if !ok {
			return
		}
		var raw []byte
		if shop.QueryRowContext(r.Context(), "SELECT avatar_png FROM console_account_profiles WHERE account_id=?", a.ID).Scan(&raw) != nil || len(raw) == 0 {
			systemFailure(w, 404)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(raw)
	})
	mux.HandleFunc("POST /api/console/profile", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", true, true)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if !ok {
			return
		}
		name := strings.TrimSpace(r.PostForm.Get("display_name"))
		if !systemText(name, 80) {
			systemFailure(w, 400)
			return
		}
		var avatar any
		mode := r.PostForm.Get("avatar_mode")
		switch mode {
		case "keep", "remove":
		case "replace":
			var raw []byte
			var e error
			if r.MultipartForm != nil {
				file, _, openErr := r.FormFile("avatar_file")
				if openErr != nil {
					systemFailure(w, 400)
					return
				}
				input, readErr := io.ReadAll(io.LimitReader(file, maxAvatarBytes+1))
				file.Close()
				if readErr != nil {
					systemFailure(w, 400)
					return
				}
				raw, e = normalizeAvatarBytes(input)
			} else {
				raw, e = normalizeAvatar(r.PostForm.Get("avatar"))
			}
			if e != nil {
				systemFailure(w, 400)
				return
			}
			avatar = raw
		default:
			systemFailure(w, 400)
			return
		}
		err := financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			if _, e := c.ExecContext(r.Context(), "INSERT INTO console_account_profiles(account_id,display_name,updated_at) VALUES(?,?,?) ON CONFLICT(account_id) DO UPDATE SET display_name=excluded.display_name,updated_at=excluded.updated_at", a.ID, name, clock().Unix()); e != nil {
				return e
			}
			if mode != "keep" {
				if _, e := c.ExecContext(r.Context(), "UPDATE console_account_profiles SET avatar_png=? WHERE account_id=?", avatar, a.ID); e != nil {
					return e
				}
			}
			return systemAudit(r.Context(), c, a.ID, "profile_updated", "self", clock())
		})
		if err != nil {
			systemFailure(w, 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/console/password", func(w http.ResponseWriter, r *http.Request) {
		a, token, ok := actor(w, r, "", true, true)
		if !ok {
			return
		}
		select {
		case systemPasswordWork <- struct{}{}:
			defer func() { <-systemPasswordWork }()
		default:
			systemFailure(w, 429)
			return
		}
		password := r.PostForm.Get("password")
		if password != r.PostForm.Get("confirm") {
			systemFailure(w, 400)
			return
		}
		var old string
		if sec.db.QueryRowContext(r.Context(), "SELECT password_hash FROM admin_accounts WHERE id=? AND active=1", a.ID).Scan(&old) != nil {
			systemFailure(w, 403)
			return
		}
		hash, e := makeAccountHash(password, a.Role == "owner")
		if e != nil {
			systemFailure(w, 400)
			return
		}
		tx, e := sec.db.BeginTx(r.Context(), nil)
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer tx.Rollback()
		res, e := tx.ExecContext(r.Context(), `UPDATE admin_accounts SET password_hash=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND active=1 AND password_hash=? AND EXISTS(SELECT 1 FROM admin_sessions WHERE token_hash=? AND account_id=? AND expires_at>?)`, hash, a.ID, old, hashText(token), a.ID, clock().Unix())
		if e != nil {
			systemFailure(w, 503)
			return
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			systemFailure(w, 403)
			return
		}
		if _, e = tx.ExecContext(r.Context(), "DELETE FROM admin_sessions WHERE account_id=?", a.ID); e != nil {
			systemFailure(w, 503)
			return
		}
		if e = securityEvent(r.Context(), tx, a.ID, "password_changed", clock()); e != nil {
			systemFailure(w, 503)
			return
		}
		if tx.Commit() != nil {
			systemFailure(w, 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/console/admins", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := actor(w, r, "owner", false, false)
		if !ok {
			return
		}
		rows, e := sec.db.QueryContext(r.Context(), "SELECT id,username,role,active,coalesce(telegram_id,0) FROM admin_accounts ORDER BY id")
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer rows.Close()
		type account struct {
			ID          int64           `json:"id"`
			Username    string          `json:"username"`
			Role        string          `json:"role"`
			Active      bool            `json:"active"`
			Telegram    int64           `json:"telegram_id"`
			Permissions map[string]bool `json:"permissions"`
		}
		result := []account{}
		for rows.Next() {
			var v account
			if rows.Scan(&v.ID, &v.Username, &v.Role, &v.Active, &v.Telegram) != nil {
				systemFailure(w, 503)
				return
			}
			result = append(result, v)
		}
		if rows.Err() != nil {
			systemFailure(w, 503)
			return
		}
		rows.Close()
		denied, e := sec.db.QueryContext(r.Context(), "SELECT account_id,permission FROM admin_denied_permissions")
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer denied.Close()
		for i := range result {
			result[i].Permissions = map[string]bool{}
			for _, p := range adminPermissions {
				result[i].Permissions[p] = true
			}
		}
		for denied.Next() {
			var id int64
			var p string
			if denied.Scan(&id, &p) != nil {
				systemFailure(w, 503)
				return
			}
			for i := range result {
				if result[i].ID == id {
					result[i].Permissions[p] = false
				}
			}
		}
		if denied.Err() != nil {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, map[string]any{"accounts": result, "permissions": adminPermissions})
	})
	mux.HandleFunc("POST /api/console/admins", func(w http.ResponseWriter, r *http.Request) {
		a, token, ok := actor(w, r, "owner", true, true)
		if !ok {
			return
		}
		name := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
		if len(name) < 3 || len(name) > 64 {
			systemFailure(w, 400)
			return
		}
		for _, c := range name {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-') {
				systemFailure(w, 400)
				return
			}
		}
		select {
		case systemPasswordWork <- struct{}{}:
			defer func() { <-systemPasswordWork }()
		default:
			systemFailure(w, 429)
			return
		}
		hash, e := makeAccountHash(r.PostForm.Get("password"), false)
		if e != nil {
			systemFailure(w, 400)
			return
		}
		tx, e := sec.db.BeginTx(r.Context(), nil)
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer tx.Rollback()
		var valid int
		if tx.QueryRowContext(r.Context(), "SELECT 1 FROM admin_accounts a JOIN admin_sessions s ON s.account_id=a.id WHERE a.id=? AND a.role='owner' AND a.active=1 AND s.token_hash=? AND s.expires_at>?", a.ID, hashText(token), clock().Unix()).Scan(&valid) != nil {
			systemFailure(w, 403)
			return
		}
		if _, e = tx.ExecContext(r.Context(), "INSERT INTO admin_accounts(username,password_hash,role,active) VALUES(?,?,'admin',1)", name, hash); e != nil {
			systemFailure(w, 409)
			return
		}
		if securityEvent(r.Context(), tx, a.ID, "admin_created", clock()) != nil || tx.Commit() != nil {
			systemFailure(w, 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/console/admins/{id}", func(w http.ResponseWriter, r *http.Request) {
		a, token, ok := actor(w, r, "owner", true, true)
		if !ok {
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		name := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
		active := r.PostForm.Get("active")
		if e != nil || id <= 0 || len(name) < 3 || len(name) > 64 || (active != "0" && active != "1") {
			systemFailure(w, 400)
			return
		}
		for _, c := range name {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-') {
				systemFailure(w, 400)
				return
			}
		}
		tx, e := sec.db.BeginTx(r.Context(), nil)
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer tx.Rollback()
		var valid int
		if tx.QueryRowContext(r.Context(), "SELECT 1 FROM admin_accounts a JOIN admin_sessions s ON s.account_id=a.id WHERE a.id=? AND a.role='owner' AND a.active=1 AND s.token_hash=? AND s.expires_at>?", a.ID, hashText(token), clock().Unix()).Scan(&valid) != nil {
			systemFailure(w, 403)
			return
		}
		result, e := tx.ExecContext(r.Context(), "UPDATE admin_accounts SET username=?,active=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND role='admin'", name, active, id)
		if e != nil {
			systemFailure(w, 409)
			return
		}
		n, _ := result.RowsAffected()
		if n != 1 {
			systemFailure(w, 404)
			return
		}
		if _, e = tx.ExecContext(r.Context(), "DELETE FROM admin_sessions WHERE account_id=?", id); e != nil {
			systemFailure(w, 503)
			return
		}
		if securityEvent(r.Context(), tx, a.ID, "admin_updated", clock()) != nil || tx.Commit() != nil {
			systemFailure(w, 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/console/security", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", false, false)
		if !ok {
			return
		}
		rows, e := sec.db.QueryContext(r.Context(), "SELECT action,created_at FROM admin_security_events WHERE account_id=? AND action NOT LIKE 'finance_reauthenticated:%' ORDER BY id DESC LIMIT 100", a.ID)
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var action string
			var at int64
			if rows.Scan(&action, &at) != nil {
				systemFailure(w, 503)
				return
			}
			out = append(out, map[string]any{"action": action, "at": at})
		}
		if rows.Err() != nil {
			systemFailure(w, 503)
			return
		}
		rows.Close()
		var required bool
		if a.Role == "owner" {
			err := sec.db.QueryRowContext(r.Context(), "SELECT require_admin_totp FROM admin_security_policy WHERE id=1").Scan(&required)
			if errors.Is(err, sql.ErrNoRows) {
				required = true
			} else if err != nil {
				systemFailure(w, 503)
				return
			}
		}
		systemJSON(w, map[string]any{"events": out, "factor": a.Factor, "required": a.Required, "require_admin_totp": required})
	})
	mux.HandleFunc("GET /api/console/system-settings", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := actor(w, r, "owner", false, false)
		if !ok {
			return
		}
		var zone string
		if shop.QueryRowContext(r.Context(), "SELECT timezone FROM console_system_settings WHERE id=1").Scan(&zone) != nil {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, map[string]any{"timezone": zone})
	})
	mux.HandleFunc("POST /api/console/system-settings", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "owner", true, true)
		if !ok {
			return
		}
		zone := r.PostForm.Get("timezone")
		if len(zone) > 100 || zone == "Local" {
			systemFailure(w, 400)
			return
		}
		if _, e := time.LoadLocation(zone); e != nil || zone == "" {
			systemFailure(w, 400)
			return
		}
		if r.PostForm.Has("backup_schedule") || r.PostForm.Has("backup_retention") {
			systemFailure(w, 400)
			return
		}
		e := financeTransaction(r.Context(), shop, func(c *sql.Conn) error {
			if _, e := c.ExecContext(r.Context(), "UPDATE console_system_settings SET timezone=?,updated_at=? WHERE id=1", zone, clock().Unix()); e != nil {
				return e
			}
			return systemAudit(r.Context(), c, a.ID, "settings_updated", "system", clock())
		})
		if e != nil {
			systemFailure(w, 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/console/system-audit", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := actor(w, r, "owner", false, false)
		if !ok {
			return
		}
		rows, e := shop.QueryContext(r.Context(), "SELECT actor_id,action,target,at FROM console_system_audit ORDER BY id DESC LIMIT 100")
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer rows.Close()
		result := []map[string]any{}
		for rows.Next() {
			var id, at int64
			var action, target string
			if rows.Scan(&id, &action, &target, &at) != nil {
				systemFailure(w, 503)
				return
			}
			result = append(result, map[string]any{"actor_id": id, "action": action, "target": target, "at": at})
		}
		if rows.Err() != nil {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, result)
	})
	var opt consoleBotOptions
	if len(options) > 0 {
		opt = options[0]
	}
	mountConsoleBotSettings(mux, shop, sec, actor, clock, botToken, opt)
	mountConsoleCommunication(mux, shop, sec, actor, clock, opt.api)
	mountConsoleBackup(mux, shop, sec.db, actor, clock)
	mux.HandleFunc("GET /api/console/communication", func(w http.ResponseWriter, r *http.Request) {
		_, _, ok := actor(w, r, "owner", false, false)
		if !ok {
			return
		}
		systemJSON(w, map[string]any{"bot_configured": botToken != ""})
	})
}

// Keep imports explicit as image decoding and response sizes are security boundaries.
