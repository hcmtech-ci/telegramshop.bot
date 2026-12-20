package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

var (
	errFunds    = errors.New("insufficient balance or amount outside accounting limits")
	errConflict = errors.New("operation already exists with different inputs or state")
)

type financeStore struct {
	shop     *sql.DB
	security securityStore
	capacity *capacityService
}

func migrateFinance(ctx context.Context, shop *sql.DB) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		before, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if err := integrity(ctx, c, "main"); err != nil {
			return err
		}
		if before.version >= 2 {
			return nil
		}
		_, err = c.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS go_financial_actions (
			id TEXT PRIMARY KEY, kind TEXT NOT NULL, target_id INTEGER NOT NULL,
			admin_id INTEGER NOT NULL, amount_mmk INTEGER NOT NULL, reason TEXT NOT NULL,
			created_at TEXT NOT NULL, ledger_id INTEGER UNIQUE REFERENCES ledger(id));
		CREATE TABLE IF NOT EXISTS go_financial_notifications (
			action_id TEXT PRIMARY KEY REFERENCES go_financial_actions(id),
			customer_id INTEGER NOT NULL, kind TEXT NOT NULL, created_at TEXT NOT NULL,
			delivered_at TEXT);`)
		if err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "PRAGMA user_version=2"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

func financeTransaction(ctx context.Context, shop *sql.DB, fn func(*sql.Conn) error) error {
	c, err := shop.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, "PRAGMA foreign_keys=ON; PRAGMA busy_timeout=3000; BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer c.ExecContext(context.Background(), "ROLLBACK")
	if err := fn(c); err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, "COMMIT")
	return err
}

func walletBalance(ctx context.Context, shop *sql.DB, customer int64) (int64, error) {
	var balance int64
	err := shop.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=? AND typeof(balance)='integer'", customer).Scan(&balance)
	return balance, err
}

// verifyRefundDebit ties compensation to the original immutable ledger entry.
// Manual reservations store a positive action amount, while their ledger delta is negative.
func verifyRefundDebit(ctx context.Context, c *sql.Conn, operation string, target, customer, amount int64, renewal bool) error {
	var proven bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM go_financial_actions a JOIN ledger l ON l.id=a.ledger_id
	WHERE a.id=? AND a.target_id=? AND l.user_id=? AND l.delta=-? AND
	((? AND a.kind='renewal-reservation' AND a.amount_mmk=l.delta) OR
	(NOT ? AND ((a.kind='reservation' AND a.amount_mmk=l.delta) OR
	(a.kind='manual_reservation' AND a.amount_mmk=-l.delta)))))`, operation, target, customer, amount, renewal, renewal).Scan(&proven)
	if err != nil {
		return err
	}
	if !proven || amount <= 0 {
		return errConflict
	}
	return nil
}

func changeWallet(ctx context.Context, c *sql.Conn, customer, delta, telegramAdmin int64, reason, at string) (int64, error) {
	if delta == 0 || delta == math.MinInt64 {
		return 0, errInvalid
	}
	floor, ceiling := int64(0), int64(math.MaxInt64)
	if delta < 0 {
		floor = -delta
	} else {
		ceiling -= delta
	}
	result, err := c.ExecContext(ctx, `UPDATE users SET balance=balance+?
	 WHERE id=? AND typeof(balance)='integer' AND balance BETWEEN ? AND ?`, delta, customer, floor, ceiling)
	if err != nil {
		return 0, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return 0, errFunds
	}
	entry, err := c.ExecContext(ctx, `INSERT INTO ledger(user_id,delta,note,admin_id,created) VALUES(?,?,?,?,?)`, customer, delta, reason, telegramAdmin, at)
	if err != nil {
		return 0, err
	}
	return entry.LastInsertId()
}

func (s financeStore) adjustWallet(ctx context.Context, token, id string, customer, delta int64, reason string, now time.Time, telegramActor ...int64) error {
	reason = strings.TrimSpace(reason)
	if id == "" || len(id) > 128 || customer <= 0 || reason == "" || len(reason) > 512 || delta == 0 || delta == math.MinInt64 {
		return errInvalid
	}
	id = "wallet:" + id
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var actor, telegram int64
		if len(telegramActor) > 0 {
			if len(telegramActor) != 1 {
				return errInvalid
			}
			telegram = telegramActor[0]
			account, err := s.security.authorizeTelegram(ctx, telegram, "wallet")
			if err != nil {
				return errInvalid
			}
			actor = account.ID
		} else {
			var err error
			actor, telegram, err = s.financialActor(ctx, token, "wallet", now)
			if err != nil {
				return err
			}
		}
		var kind, previousReason string
		var target, admin, amount int64
		err := c.QueryRowContext(ctx, "SELECT kind,target_id,admin_id,amount_mmk,reason FROM go_financial_actions WHERE id=?", id).Scan(&kind, &target, &admin, &amount, &previousReason)
		if err == nil {
			if kind == "wallet" && target == customer && admin == actor && amount == delta && previousReason == reason {
				return nil
			}
			return errConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		at := now.UTC().Format(time.RFC3339Nano)
		ledger, err := changeWallet(ctx, c, customer, delta, telegram, reason, at)
		if err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, id, "wallet", customer, actor, delta, reason, at, ledger); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_financial_notifications(action_id,customer_id,kind,created_at) VALUES(?,?,?,?)`, id, customer, "wallet-adjusted", at)
		return err
	})
}

func (s financeStore) financialActor(ctx context.Context, token, permission string, now time.Time) (id, telegram int64, err error) {
	actor, err := s.security.session(ctx, token, now)
	if err != nil || !actor.allows(permission) {
		return 0, 0, errInvalid
	}
	err = s.security.db.QueryRowContext(ctx, "SELECT coalesce(telegram_id,0) FROM admin_accounts WHERE id=? AND active=1", actor.ID).Scan(&telegram)
	return actor.ID, telegram, err
}

func (s financeStore) decideTopup(ctx context.Context, token string, id int64, approve bool, now time.Time, reviewReason ...string) error {
	if id < 1 {
		return errInvalid
	}
	if len(reviewReason) > 1 {
		return errInvalid
	}
	reason := ""
	if len(reviewReason) == 1 {
		reason = strings.TrimSpace(reviewReason[0])
		if len(reason) > 400 {
			return errInvalid
		}
	}
	decision := "rejected"
	if approve {
		decision = "approved"
	}
	return financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		actor, telegram, err := s.financialActor(ctx, token, "payments", now)
		if err != nil {
			return err
		}
		var customer, amount int64
		var status string
		if err := c.QueryRowContext(ctx, "SELECT user_id,amount,status FROM topups WHERE id=?", id).Scan(&customer, &amount, &status); err != nil {
			return err
		}
		if status == decision {
			return nil
		}
		if status != "pending" || customer < 1 || amount <= 0 {
			return errConflict
		}
		at := now.UTC().Format(time.RFC3339Nano)
		var ledger any
		if approve {
			ledger, err = changeWallet(ctx, c, customer, amount, telegram, "KBZPay top-up approved", at)
			if err != nil {
				return err
			}
		}
		if _, err := c.ExecContext(ctx, "UPDATE topups SET status=? WHERE id=? AND status='pending'", decision, id); err != nil {
			return err
		}
		operation := fmt.Sprintf("topup:%d", id)
		auditReason := decision
		if reason != "" {
			auditReason += " · " + reason
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)`, operation, "topup", id, actor, amount, auditReason, at, ledger); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_financial_notifications(action_id,customer_id,kind,created_at) VALUES(?,?,?,?)`, operation, customer, decision, at)
		return err
	})
}
