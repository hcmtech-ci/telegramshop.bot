package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

var reminderEnqueueMu sync.Mutex

type reminderKey struct {
	Kind                                  string
	ID, Customer, Creator, Panel, Inbound int64
	Plan, Raw                             string
	ExpirySent                            int
}

func (b goTelegramBot) runReminderWorker(ctx context.Context) {
	interval := b.reminderInterval
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	if b.lowQuotaPercent <= 0 || b.lowQuotaPercent > 50 {
		b.lowQuotaPercent = 10
	}
	if err := b.reminderPass(ctx, b.now()); err != nil {
		slog.Error("telegram reminder pass failed", "error", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := b.reminderPass(ctx, b.now()); err != nil {
				slog.Error("telegram reminder pass failed", "error", err)
			}
		}
	}
}

func (b goTelegramBot) reminderPass(ctx context.Context, now time.Time) error {
	var maintenance string
	if err := b.shop.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='maintenance_mode'").Scan(&maintenance); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if maintenance == "1" {
		return nil
	}
	offset := int64(0)
	if b.reminderOffset != nil {
		offset = *b.reminderOffset
	}
	rows, err := b.shop.QueryContext(ctx, `SELECT kind,id,customer_id,creator_id,panel_id,inbound_id,plan,client_info,expiry_reminder_sent FROM (
 SELECT 'o' kind,id,user_id customer_id,0 creator_id,coalesce(panel_id,0) panel_id,coalesce(inbound_id,0) inbound_id,plan,client_info,expiry_reminder_sent FROM orders WHERE status='completed' AND deleted_at IS NULL AND key_enabled=1 AND client_info IS NOT NULL
 UNION ALL SELECT 'f',id,user_id,admin_id,coalesce(panel_id,0),coalesce(inbound_id,0),plan,client_info,expiry_reminder_sent FROM free_keys WHERE deleted_at IS NULL AND key_enabled=1 AND client_info IS NOT NULL)
	 ORDER BY kind,id LIMIT 20 OFFSET ?`, offset)
	if err != nil {
		return err
	}
	items := []reminderKey{}
	for rows.Next() {
		var k reminderKey
		if err := rows.Scan(&k.Kind, &k.ID, &k.Customer, &k.Creator, &k.Panel, &k.Inbound, &k.Plan, &k.Raw, &k.ExpirySent); err != nil {
			_ = rows.Close()
			return err
		}
		items = append(items, k)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if b.reminderOffset != nil {
		if len(items) < 20 {
			*b.reminderOffset = 0
		} else {
			*b.reminderOffset += int64(len(items))
		}
	}
	for _, key := range items {
		if err := b.inspectReminderKey(ctx, key, now); err != nil {
			continue
		}
	}
	return nil
}

func (b goTelegramBot) inspectReminderKey(ctx context.Context, key reminderKey, now time.Time) error {
	if key.Customer < 1 || key.Panel < 1 || key.Inbound < 1 {
		return nil
	}
	var saved issuedClient
	if json.Unmarshal([]byte(key.Raw), &saved) != nil || saved.ID == "" || saved.Email == "" || saved.SubID == "" {
		return nil
	}
	if b.cache == nil || b.panels.db == nil {
		return nil
	}
	client, err := b.cache.get(ctx, b.panels, key.Panel)
	if err != nil {
		return nil
	}
	readCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	current, err := client.readClient(readCtx, saved.Email)
	if err != nil || !keyMatchesPanelClient(current, key.Panel, key.Inbound, saved) {
		return nil
	}
	used := trafficSum(&current.Up, &current.Down)
	if used == nil {
		return nil
	}
	remaining := int64(0)
	if current.Quota > 0 {
		remaining = current.Quota - *used
		if remaining < 0 {
			remaining = 0
		}
	}
	var schemaVersion int
	if err := b.shop.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schemaVersion); err != nil {
		return err
	}
	legacyExpiry := schemaVersion < 16
	if schemaVersion >= 16 && current.Expiry > 0 {
		err := b.queueRetentionExpiry(ctx, key, saved, current.Expiry, now)
		legacyExpiry = errors.Is(err, sql.ErrNoRows)
	}
	if legacyExpiry && current.Expiry > 0 {
		if current.Expiry <= now.UnixMilli() {
			body := b.template(ctx, "reminder_expired", "သင့် {plan} Key သက်တမ်းကုန်ပါပြီ။ Renewal တောင်းဆိုရန် /renew ကိုရွေးပါ။", map[string]string{"plan": key.Plan})
			if err := b.queueReminder(ctx, key, "expired", body, now, 0); err == nil {
				_, _ = b.shop.ExecContext(ctx, "UPDATE "+map[bool]string{true: "free_keys", false: "orders"}[key.Kind == "f"]+" SET expiry_reminder_sent=1,expiry_reminder_at=? WHERE id=? AND expiry_reminder_sent=0", now.UTC().Format(time.RFC3339Nano), key.ID)
			}
		} else if key.ExpirySent == 0 && current.Expiry <= now.Add(48*time.Hour).UnixMilli() {
			hours := maxInt64(1, (current.Expiry-now.UnixMilli()+int64(time.Hour/time.Millisecond)-1)/int64(time.Hour/time.Millisecond))
			body := b.template(ctx, "reminder_expiry", "သင့် {plan} Key သည် {hours} နာရီအတွင်း သက်တမ်းကုန်မည်။ Expiry: {expiry}", map[string]string{"plan": key.Plan, "hours": strconv.FormatInt(hours, 10), "expiry": time.UnixMilli(current.Expiry).UTC().Format("2006-01-02 15:04 UTC")})
			if err := b.queueReminder(ctx, key, "expiry", body, now, 0); err == nil {
				_, _ = b.shop.ExecContext(ctx, "UPDATE "+map[bool]string{true: "free_keys", false: "orders"}[key.Kind == "f"]+" SET expiry_reminder_sent=1,expiry_reminder_at=? WHERE id=? AND expiry_reminder_sent=0", now.UTC().Format(time.RFC3339Nano), key.ID)
			}
		}
	}
	if current.Quota > 0 && float64(remaining)*100 <= float64(current.Quota)*float64(b.lowQuotaPercent) {
		body := b.template(ctx, "reminder_low_quota", "သင့် {plan} Key တွင် Data {remaining} GB သာ ကျန်ပါသည်။", map[string]string{"plan": key.Plan, "remaining": formatGBBytes(remaining)})
		_ = b.queueReminder(ctx, key, "low_quota", body, now, 24*time.Hour)
	}
	return nil
}

func (b goTelegramBot) queueReminder(ctx context.Context, key reminderKey, event, body string, now time.Time, cooldown time.Duration) error {
	reminderEnqueueMu.Lock()
	defer reminderEnqueueMu.Unlock()
	if len(body) == 0 || len(body) > 4000 {
		return errInvalid
	}
	allowed, err := customerHTTPAllowed(ctx, b.shop, key.Customer, now)
	if err != nil {
		return err
	}
	if !allowed {
		return errInvalid
	}
	date := now.In(time.FixedZone("Asia/Yangon", 6*60*60+30*60)).Format("2006-01-02")
	stamp := now.UTC().Format(time.RFC3339Nano)
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		var last string
		err := c.QueryRowContext(ctx, "SELECT last_notice_at FROM go_telegram_reminder_state WHERE key_kind=? AND key_id=? AND event=?", key.Kind, key.ID, event).Scan(&last)
		if err == nil {
			if cooldown == 0 {
				return nil
			}
			previous, parseErr := time.Parse(time.RFC3339Nano, last)
			if parseErr == nil && now.Sub(previous) < cooldown {
				return nil
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		outboxID := fmt.Sprintf("tg-reminder:%s:%d:%s:%s:%s", key.Kind, key.ID, event, date, hashText(body)[:10])
		if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at) VALUES(?,?,'telegram_customer:reminder',?,?,'')`, outboxID, key.Customer, body, stamp); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_telegram_reminder_state(key_kind,key_id,event,last_notice_at,detail) VALUES(?,?,?,?,?)
 ON CONFLICT(key_kind,key_id,event) DO UPDATE SET last_notice_at=excluded.last_notice_at,detail=excluded.detail`, key.Kind, key.ID, event, stamp, body); err != nil {
			return err
		}
		if key.Kind == "f" && key.Creator > 0 && event != "low_quota" {
			adminBody := b.template(ctx, "reminder_free_admin", "Free key #{key_id} ({plan}) customer {customer_id}: {body}", map[string]string{"key_id": strconv.FormatInt(key.ID, 10), "plan": key.Plan, "customer_id": strconv.FormatInt(key.Customer, 10), "body": body})
			if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at) VALUES(?,?,'telegram_admin:keys',?,?,'')`, outboxID+":admin", key.Creator, adminBody, stamp); err != nil {
				return err
			}
		}
		return nil
	})
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
