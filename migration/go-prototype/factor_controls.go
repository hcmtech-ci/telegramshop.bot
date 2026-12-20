package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"
)

type factorSession struct {
	ID, Expiry, Last          int64
	Username, Hash, Encrypted string
	Required                  bool
}
type rowQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readFactorSession(ctx context.Context, q rowQuery, token string, now time.Time) (factorSession, error) {
	var result factorSession
	err := q.QueryRowContext(ctx, `SELECT a.id,s.expires_at,a.username,a.password_hash,
 coalesce(f.secret_enc,''),coalesce(f.last_counter,-1),
 (a.role='admin' AND NOT EXISTS(SELECT 1 FROM admin_security_policy WHERE id=1 AND require_admin_totp=0))
 FROM admin_sessions s JOIN admin_accounts a ON a.id=s.account_id
 LEFT JOIN account_factors f ON f.account_id=a.id
 WHERE s.token_hash=? AND s.expires_at>? AND a.active=1`, hashText(token), now.Unix()).
		Scan(&result.ID, &result.Expiry, &result.Username, &result.Hash, &result.Encrypted, &result.Last, &result.Required)
	return result, err
}

func (s securityStore) consumeFactor(ctx context.Context, tx *sql.Tx, a factorSession, code string, now time.Time) error {
	if a.Encrypted == "" {
		if a.Required {
			return errInvalid
		}
		return nil
	}
	if counter, ok := s.checkTOTP(a.Encrypted, code, now, a.Last); ok {
		r, err := tx.ExecContext(ctx, "UPDATE account_factors SET last_counter=? WHERE account_id=? AND last_counter<?", counter, a.ID, counter)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 1 {
			return nil
		}
		return errInvalid
	}
	r, err := tx.ExecContext(ctx, "DELETE FROM account_recovery_codes WHERE account_id=? AND code_hash=?", a.ID, hashText(strings.ToLower(code)))
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return errInvalid
	}
	return securityEvent(ctx, tx, a.ID, "recovery_code_used", now)
}

func securityEvent(ctx context.Context, tx *sql.Tx, id int64, action string, now time.Time) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO admin_security_events(account_id,action,created_at) VALUES(?,?,?)", id, action, now.Unix())
	return err
}

type factorResult struct {
	Token, Secret string
	Codes         []string
}

func (s securityStore) factorChange(ctx context.Context, token, operation, password, code, ip string, now time.Time) (factorResult, error) {
	initial, err := readFactorSession(ctx, s.db, token, now)
	if err != nil {
		return factorResult{}, err
	}
	if err := s.takeVerificationSlot(ctx, initial.Username, ip, now); err != nil {
		return factorResult{}, err
	}
	if operation != "confirm" && !verifyPassword(initial.Hash, password) {
		return factorResult{}, errInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return factorResult{}, err
	}
	defer tx.Rollback()
	a, err := readFactorSession(ctx, tx, token, now)
	if err != nil || a.Hash != initial.Hash {
		return factorResult{}, errInvalid
	}
	if operation == "enroll" {
		if a.Encrypted != "" {
			return factorResult{}, errInvalid
		}
		var seed [20]byte
		if _, err := rand.Read(seed[:]); err != nil {
			return factorResult{}, err
		}
		secret := base32.StdEncoding.EncodeToString(seed[:])
		sealed, err := sealFernet(s.key, []byte(secret), now)
		if err != nil {
			return factorResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO factor_enrollments(token_hash,secret_enc,expires_at) VALUES(?,?,?)
  ON CONFLICT(token_hash) DO UPDATE SET secret_enc=excluded.secret_enc,expires_at=excluded.expires_at`,
			hashText(token), sealed, now.Add(10*time.Minute).Unix()); err != nil {
			return factorResult{}, err
		}
		return factorResult{Secret: secret}, tx.Commit()
	}
	result := factorResult{}
	all := false
	var action string
	if operation == "confirm" {
		if a.Encrypted != "" {
			return factorResult{}, errInvalid
		}
		var encrypted string
		if err := tx.QueryRowContext(ctx, "SELECT secret_enc FROM factor_enrollments WHERE token_hash=? AND expires_at>?", hashText(token), now.Unix()).Scan(&encrypted); err != nil {
			return factorResult{}, err
		}
		counter, ok := s.checkTOTP(encrypted, code, now, -1)
		if !ok {
			return factorResult{}, errInvalid
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO account_factors(account_id,secret_enc,last_counter) VALUES(?,?,?)", a.ID, encrypted, counter); err != nil {
			return factorResult{}, err
		}
		all, action = true, "totp_enabled"
	} else {
		if err := s.consumeFactor(ctx, tx, a, code, now); err != nil {
			return factorResult{}, err
		}
		switch operation {
		case "disable":
			if a.Required || a.Encrypted == "" {
				return factorResult{}, errInvalid
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM account_factors WHERE account_id=?", a.ID); err != nil {
				return factorResult{}, err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM account_recovery_codes WHERE account_id=?", a.ID); err != nil {
				return factorResult{}, err
			}
			all, action = true, "totp_disabled"
		case "regenerate":
			if a.Encrypted == "" {
				return factorResult{}, errInvalid
			}
			all, action = true, "recovery_codes_regenerated"
		case "reauthenticate":
			action = "reauthenticated"
		default:
			return factorResult{}, errInvalid
		}
	}
	if operation == "confirm" || operation == "regenerate" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM account_recovery_codes WHERE account_id=?", a.ID); err != nil {
			return factorResult{}, err
		}
		for i := 0; i < 8; i++ {
			var raw [12]byte
			if _, err := rand.Read(raw[:]); err != nil {
				return factorResult{}, err
			}
			text := hex.EncodeToString(raw[:])
			code := text[:6] + "-" + text[6:12] + "-" + text[12:18] + "-" + text[18:]
			if _, err := tx.ExecContext(ctx, "INSERT INTO account_recovery_codes(account_id,code_hash) VALUES(?,?)", a.ID, hashText(code)); err != nil {
				return factorResult{}, err
			}
			result.Codes = append(result.Codes, code)
		}
	}
	if all {
		_, err = tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE account_id=?", a.ID)
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE token_hash=?", hashText(token))
	}
	if err != nil {
		return factorResult{}, err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return factorResult{}, err
	}
	result.Token = base64.RawURLEncoding.EncodeToString(raw[:])
	hash := hashText(result.Token)
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_sessions(token_hash,account_id,expires_at) VALUES(?,?,?)", hash, a.ID, a.Expiry); err != nil {
		return factorResult{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_session_security(token_hash,created_at,verified_at) VALUES(?,?,?)", hash, now.Unix(), now.Unix()); err != nil {
		return factorResult{}, err
	}
	if err := securityEvent(ctx, tx, a.ID, action, now); err != nil {
		return factorResult{}, err
	}
	if operation == "reauthenticate" {
		if err := securityEvent(ctx, tx, a.ID, financeReauthEvent(result.Token), now); err != nil {
			return factorResult{}, err
		}
	}
	return result, tx.Commit()
}
