package main

import (
	"context"
	"database/sql"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Telegram initData is a short-lived bearer assertion. Exchange its signed
// hash once for an in-memory session; the raw assertion is never stored.
func miniAssertion(raw string) string {
	values, _ := url.ParseQuery(raw)
	return strings.ToLower(values.Get("hash"))
}

func startMiniSession(ctx context.Context, db *sql.DB, raw string, now time.Time) (string, error) {
	values, _ := url.ParseQuery(raw)
	stamp, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil {
		return "", errInvalid
	}
	assertion := miniAssertion(raw)
	if len(assertion) != 64 {
		return "", errInvalid
	}
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	expires := stamp + 300
	err = financeTransaction(ctx, db, func(c *sql.Conn) error {
		// Expired session markers cannot authorize a request. Remove only our keys.
		if _, e := c.ExecContext(ctx, "DELETE FROM settings WHERE (key GLOB 'mini-init:*' OR key GLOB 'mini-session:*') AND CAST(value AS INTEGER)<=?", now.Unix()); e != nil {
			return e
		}
		row, e := c.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO NOTHING", "mini-init:"+assertion, strconv.FormatInt(expires, 10))
		if e != nil {
			return e
		}
		n, e := row.RowsAffected()
		if e != nil || n != 1 {
			return errConflict
		}
		_, e = c.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?)", "mini-session:"+hashText(token), strconv.FormatInt(expires, 10)+":"+assertion)
		return e
	})
	return token, err
}

func validMiniSession(ctx context.Context, db *sql.DB, raw, token string, now time.Time) bool {
	if len(token) < 32 || len(token) > 128 {
		return false
	}
	var value string
	if db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", "mini-session:"+hashText(token)).Scan(&value) != nil {
		return false
	}
	parts := strings.SplitN(value, ":", 2)
	if len(parts) != 2 || parts[1] != miniAssertion(raw) {
		return false
	}
	expires, err := strconv.ParseInt(parts[0], 10, 64)
	return err == nil && now.Unix() < expires
}
