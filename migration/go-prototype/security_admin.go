package main

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"time"
)

var adminPermissions = []string{"customers", "payments", "wallet", "keys", "renewals", "manual_keys", "plans", "kbzpay", "panels", "support", "broadcast", "templates", "monitoring"}
var sessionReference = regexp.MustCompile("^[0-9a-f]{24}$")

func knownAdminPermission(value string) bool {
	for _, permission := range adminPermissions {
		if permission == value {
			return true
		}
	}
	return false
}

// All checks and changes share the same write transaction. The store requires
// SQLite connections opened with _txlock=immediate and foreign keys enabled.
func (s securityStore) adminChange(ctx context.Context, token, operation string, target int64, value any, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var owner int64
	err = tx.QueryRowContext(ctx, `SELECT a.id FROM admin_sessions s
 JOIN admin_accounts a ON a.id=s.account_id
 LEFT JOIN admin_session_security m ON m.token_hash=s.token_hash
 WHERE s.token_hash=? AND s.expires_at>? AND a.active=1 AND a.role='owner'
 AND (NOT EXISTS(SELECT 1 FROM account_factors f WHERE f.account_id=a.id)
 OR m.verified_at BETWEEN ? AND ?)`, hashText(token), now.Unix(), now.Unix()-299, now.Unix()).Scan(&owner)
	if err != nil {
		return err
	}
	var action string
	switch operation {
	case "permissions":
		enabled, ok := value.([]string)
		if !ok {
			return errInvalid
		}
		desired := map[string]bool{}
		for _, permission := range enabled {
			if !knownAdminPermission(permission) {
				return errInvalid
			}
			desired[permission] = true
		}
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM admin_accounts WHERE id=? AND role='admin' AND active=1", target).Scan(&exists); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM admin_denied_permissions WHERE account_id=?", target); err != nil {
			return err
		}
		for _, permission := range adminPermissions {
			if desired[permission] {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO admin_denied_permissions(account_id,permission) VALUES(?,?)", target, permission); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE account_id=?", target); err != nil {
			return err
		}
		action = "owner_permissions_updated"
	case "telegram":
		result, err := tx.ExecContext(ctx, "UPDATE admin_accounts SET telegram_id=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND role='admin' AND active=1", value, target)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return sql.ErrNoRows
		}
		action = "telegram_unlinked"
		if value != nil {
			action = "telegram_linked"
		}
	case "deactivate":
		result, err := tx.ExecContext(ctx, "UPDATE admin_accounts SET active=0,updated_at=CURRENT_TIMESTAMP WHERE id=? AND role='admin' AND active=1", target)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return sql.ErrNoRows
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE account_id=?", target); err != nil {
			return err
		}
		action = "admin_deactivated"
	case "policy":
		required, ok := value.(bool)
		if !ok {
			return errInvalid
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO admin_security_policy(id,require_admin_totp) VALUES(1,?)
  ON CONFLICT(id) DO UPDATE SET require_admin_totp=excluded.require_admin_totp`, required); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE account_id IN (SELECT id FROM admin_accounts WHERE role='admin')"); err != nil {
			return err
		}
		action = "admin_totp_policy_changed"
	default:
		return errInvalid
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_security_events(account_id,action,created_at) VALUES(?,?,?)", owner, action, now.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s securityStore) telegramActor(ctx context.Context, telegramID int64) (securityActor, error) {
	if telegramID <= 0 {
		return securityActor{}, errInvalid
	}
	var a securityActor
	var encrypted string
	var last int64
	err := s.db.QueryRowContext(ctx, "SELECT "+actorColumns+` FROM admin_accounts a
 LEFT JOIN account_factors f ON f.account_id=a.id WHERE a.telegram_id=? AND a.active=1`, telegramID).
		Scan(&a.ID, &a.Role, &encrypted, &last, &a.Required, &a.Denied)
	a.Factor = encrypted != ""
	if err != nil {
		return securityActor{}, err
	}
	if a.Required && !a.Factor {
		return securityActor{}, sql.ErrNoRows
	}
	return a, nil
}

// authorizeTelegram takes the identity already verified by the Bot or Mini App
// transport. Call on every privileged action so changes apply immediately.
func (s securityStore) authorizeTelegram(ctx context.Context, telegramID int64, permission string) (securityActor, error) {
	if permission != "owner" && !knownAdminPermission(permission) {
		return securityActor{}, errInvalid
	}
	actor, err := s.telegramActor(ctx, telegramID)
	if err != nil {
		return securityActor{}, err
	}
	if !actor.allows(permission) {
		return securityActor{}, errInvalid
	}
	return actor, nil
}

func (s securityStore) revokeOtherSessions(ctx context.Context, token string, now time.Time) error {
	return s.revokeSelectedSessions(ctx, token, "others", now)
}

func (s securityStore) revokeSelectedSessions(ctx context.Context, token, selection string, now time.Time) error {
	if selection != "others" && !sessionReference.MatchString(selection) {
		return errInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT a.id FROM admin_sessions s JOIN admin_accounts a ON a.id=s.account_id
 WHERE s.token_hash=? AND s.expires_at>? AND a.active=1`, hashText(token), now.Unix()).Scan(&id); err != nil {
		return err
	}
	var errWrite error
	if selection == "others" {
		_, errWrite = tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE account_id=? AND token_hash<>?", id, hashText(token))
	} else {
		_, errWrite = tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE account_id=? AND substr(token_hash,1,24)=?", id, selection)
	}
	if errWrite != nil {
		return errWrite
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_security_events(account_id,action,created_at) VALUES(?,'sessions_revoked',?)", id, now.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

type sessionSummary struct {
	Reference string `json:"reference"`
	ExpiresAt int64  `json:"expires_at"`
	Current   bool   `json:"current"`
}

func (s securityStore) sessionList(ctx context.Context, token string, now time.Time) ([]sessionSummary, error) {
	actor, err := s.session(ctx, token, now)
	if err != nil {
		return nil, err
	}
	hash := hashText(token)
	rows, err := s.db.QueryContext(ctx, `SELECT substr(token_hash,1,24),expires_at,token_hash=?
	 FROM admin_sessions WHERE account_id=? AND expires_at>? ORDER BY expires_at DESC LIMIT 200`, hash, actor.ID, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []sessionSummary{}
	for rows.Next() {
		var row sessionSummary
		if err := rows.Scan(&row.Reference, &row.ExpiresAt, &row.Current); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (s securityStore) resetOwnerFactorOffline(ctx context.Context, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM admin_accounts WHERE role='owner' AND active=1").Scan(&id); err != nil {
		return err
	}
	for _, table := range []string{"account_recovery_codes", "account_factors", "admin_sessions"} {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE account_id=?", table), id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_security_events(account_id,action,created_at) VALUES(?,'owner_factor_emergency_reset',?)", id, now.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}
