package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Customer identity must come from the authenticated transport.
func (s financeStore) recordPaymentProof(ctx context.Context, customer, account, amount int64, key, telegramFile string, now time.Time) (int64, error) {
	if customer <= 0 || account <= 0 || amount <= 0 || strings.TrimSpace(key) != key || len(key) == 0 || len(key) > 128 || strings.TrimSpace(telegramFile) != telegramFile || len(telegramFile) == 0 || len(telegramFile) > 512 {
		return 0, errInvalid
	}
	key = fmt.Sprintf("go-topup:%d:%s", customer, key)
	var id int64
	err := financeTransaction(ctx, s.shop, func(c *sql.Conn) error {
		var savedAmount, savedAccount int64
		var savedProof string
		err := c.QueryRowContext(ctx, "SELECT id,amount,payment_account_id,proof_file FROM topups WHERE user_id=? AND checkout_token=?", customer, key).Scan(&id, &savedAmount, &savedAccount, &savedProof)
		if err == nil {
			if savedAmount != amount || savedAccount != account || savedProof != telegramFile {
				return errConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var name, number string
		if err := c.QueryRowContext(ctx, `SELECT name,account_number FROM kbzpay_accounts WHERE id=? AND active=1`, account).Scan(&name, &number); err != nil {
			return err
		}
		var known int
		if err := c.QueryRowContext(ctx, "SELECT 1 FROM users WHERE id=?", customer).Scan(&known); err != nil {
			return err
		}
		row, err := c.ExecContext(ctx, `INSERT INTO topups(user_id,amount,proof_file,status,created,payment_account_id,payment_account_name,payment_account_number,checkout_token) VALUES(?,?,?,'pending',?,?,?,?,?)`, customer, amount, telegramFile, now.UTC().Format(time.RFC3339Nano), account, name, number, key)
		if err != nil {
			return err
		}
		id, err = row.LastInsertId()
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

type financialNotice struct {
	ID       string
	Customer int64
	Kind     string
}

func pendingFinancialNotices(ctx context.Context, db *sql.DB, limit int) ([]financialNotice, error) {
	if limit < 1 || limit > 100 {
		return nil, errInvalid
	}
	rows, err := db.QueryContext(ctx, `SELECT action_id,customer_id,kind FROM go_financial_notifications WHERE delivered_at IS NULL ORDER BY created_at,action_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []financialNotice{}
	for rows.Next() {
		var notice financialNotice
		if err := rows.Scan(&notice.ID, &notice.Customer, &notice.Kind); err != nil {
			return nil, err
		}
		result = append(result, notice)
	}
	return result, rows.Err()
}

func acknowledgeFinancialNotice(ctx context.Context, db *sql.DB, id string, now time.Time) error {
	_, err := db.ExecContext(ctx, `UPDATE go_financial_notifications SET delivered_at=? WHERE action_id=? AND delivered_at IS NULL`, now.UTC().Format(time.RFC3339Nano), id)
	return err
}
