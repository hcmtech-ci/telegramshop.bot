package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

type securityStore struct {
	db  *sql.DB
	key string
}
type securityActor struct {
	ID               int64
	Role             string
	Factor, Required bool
	Denied           string
}

func (a securityActor) allows(permission string) bool {
	if a.Role == "owner" {
		return true
	}
	if a.Role != "admin" || a.Required && !a.Factor || permission == "owner" {
		return false
	}
	for _, denied := range strings.Split(a.Denied, ",") {
		if denied == permission {
			return false
		}
	}
	return permission != ""
}

const actorColumns = `a.id, a.role, coalesce(f.secret_enc,''), coalesce(f.last_counter,-1),
 (a.role='admin' AND NOT EXISTS(SELECT 1 FROM admin_security_policy WHERE id=1 AND require_admin_totp=0)),
 coalesce((SELECT group_concat(permission,',') FROM admin_denied_permissions WHERE account_id=a.id),'')`

func hashText(s string) string {
	digest := sha256.Sum256([]byte(s))
	return hex.EncodeToString(digest[:])
}

// login uses the Python credential and session tables. Callers must provide rate limiting
// and bound concurrent scrypt work before using it on any network surface.
func (s securityStore) login(ctx context.Context, username, password, code string, now time.Time) (string, error) {
	return s.loginFrom(ctx, username, password, code, "", now)
}

func (s securityStore) loginFrom(ctx context.Context, username, password, code, ip string, now time.Time) (string, error) {
	if err := s.takeVerificationSlot(ctx, username, ip, now); err != nil {
		return "", err
	}
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM admin_accounts WHERE username=? AND active=1", username).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		hash = "scrypt-v1:" + strings.Repeat("0", 32) + ":" + strings.Repeat("0", 64)
	} else if err != nil {
		return "", err
	}
	if !verifyPassword(hash, password) {
		return "", errInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var a securityActor
	var encrypted, current string
	var last int64
	err = tx.QueryRowContext(ctx, "SELECT "+actorColumns+`, a.password_hash FROM admin_accounts a
 LEFT JOIN account_factors f ON f.account_id=a.id WHERE a.username=? AND a.active=1`, username).
		Scan(&a.ID, &a.Role, &encrypted, &last, &a.Required, &a.Denied, &current)
	if err != nil || current != hash {
		return "", errInvalid
	}
	verified := now.Unix()
	if encrypted != "" {
		if counter, ok := s.checkTOTP(encrypted, code, now, last); ok {
			changed, err := tx.ExecContext(ctx, "UPDATE account_factors SET last_counter=? WHERE account_id=? AND last_counter<?", counter, a.ID, counter)
			if err != nil {
				return "", err
			}
			n, err := changed.RowsAffected()
			if err != nil || n != 1 {
				return "", errInvalid
			}
		} else {
			changed, err := tx.ExecContext(ctx, "DELETE FROM account_recovery_codes WHERE account_id=? AND code_hash=?", a.ID, hashText(strings.ToLower(code)))
			if err != nil {
				return "", err
			}
			n, err := changed.RowsAffected()
			if err != nil || n != 1 {
				return "", errInvalid
			}
		}
	} else if a.Required {
		verified = 0
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	digest := hashText(token)
	if _, err = tx.ExecContext(ctx, "INSERT INTO admin_sessions(token_hash,account_id,expires_at) VALUES(?,?,?)", digest, a.ID, now.Add(8*time.Hour).Unix()); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO admin_session_security(token_hash,created_at,verified_at) VALUES(?,?,?)", digest, now.Unix(), verified); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO admin_security_events(account_id,action,created_at) VALUES(?,'login_succeeded',?)", a.ID, now.Unix()); err != nil {
		return "", err
	}
	return token, tx.Commit()
}
func (s securityStore) checkTOTP(encrypted, code string, now time.Time, last int64) (int64, bool) {
	secret, err := openFernet(s.key, encrypted, 4096)
	if err != nil {
		return 0, false
	}
	return totpCounter(string(secret), code, now, last)
}
func (s securityStore) session(ctx context.Context, token string, now time.Time) (securityActor, error) {
	var a securityActor
	var encrypted string
	var last int64
	err := s.db.QueryRowContext(ctx, "SELECT "+actorColumns+` FROM admin_sessions s JOIN admin_accounts a ON a.id=s.account_id
 LEFT JOIN account_factors f ON f.account_id=a.id WHERE s.token_hash=? AND s.expires_at>? AND a.active=1`,
		hashText(token), now.Unix()).Scan(&a.ID, &a.Role, &encrypted, &last, &a.Required, &a.Denied)
	a.Factor = encrypted != ""
	return a, err
}
func (s securityStore) revoke(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM admin_sessions WHERE token_hash=?", hashText(token))
	return err
}

// Install only Go-owned metadata. Never use PRAGMA user_version, which belongs to the shared database.
func migrateSecurityProbe(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		"CREATE TABLE IF NOT EXISTS go_security_migrations(version INTEGER PRIMARY KEY)",
		"INSERT INTO go_security_migrations(version) VALUES(1) ON CONFLICT(version) DO NOTHING",
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}
