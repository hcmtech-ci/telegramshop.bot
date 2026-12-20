package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

var errThrottled = errors.New("verification temporarily throttled")

// takeVerificationSlot matches the Python persistent fixed-window contract.
// The caller must pass an IP obtained from the direct peer or clientIP.
func (s securityStore) takeVerificationSlot(ctx context.Context, name, ip string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM admin_auth_limits WHERE until<=?", now.Unix()); err != nil {
		return err
	}
	buckets := []struct {
		key string
		cap int
	}{{hashText("account:" + canonicalAccount(name)), 8}}
	if ip != "" {
		buckets = append(buckets, struct {
			key string
			cap int
		}{hashText("ip:" + ip), 40})
	}
	for _, bucket := range buckets {
		var count int
		err = tx.QueryRowContext(ctx, "SELECT attempts FROM admin_auth_limits WHERE bucket=?", bucket.key).Scan(&count)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if count >= bucket.cap {
			return errThrottled
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO admin_auth_limits(bucket,until,attempts) VALUES(?,?,1)
   ON CONFLICT(bucket) DO UPDATE SET attempts=attempts+1`, bucket.key, now.Add(5*time.Minute).Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// recentVerification is a gate only; callers still need an Origin, CSRF and permission check.
func (s securityStore) recentVerification(ctx context.Context, token string, now time.Time) (bool, error) {
	var factor, required bool
	var verified int64
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account_factors f WHERE f.account_id=a.id),
  (a.role='admin' AND NOT EXISTS(SELECT 1 FROM admin_security_policy WHERE id=1 AND require_admin_totp=0)),
  coalesce(m.verified_at,0)
  FROM admin_sessions s JOIN admin_accounts a ON a.id=s.account_id
  LEFT JOIN admin_session_security m ON m.token_hash=s.token_hash
  WHERE s.token_hash=? AND s.expires_at>? AND a.active=1`, hashText(token), now.Unix()).Scan(&factor, &required, &verified)
	if err != nil {
		return false, err
	}
	return (!factor && !required) || (factor && verified > 0 && verified <= now.Unix() && now.Unix()-verified < 300), nil
}

func canonicalAccount(name string) string {
	r := []rune(name)
	if len(r) > 64 {
		r = r[:64]
	}
	return strings.ToLower(string(r))
}
