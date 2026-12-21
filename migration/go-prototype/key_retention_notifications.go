package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const retentionExpiryTemplate = "သင့် {plan} Key သက်တမ်းကုန်ချိန်မှာ {expiry} ဖြစ်ပါသည်။ မူလ Key သက်တမ်းတိုးရန် /renew ကို ရွေးပါ။"

func (b goTelegramBot) queueRetentionExpiry(ctx context.Context, key reminderKey, identity issuedClient, expiryMS int64, now time.Time) error {
	if expiryMS < 1 {
		return nil
	}
	kind := "order"
	if key.Kind == "f" {
		kind = "free"
	}
	allowed, err := customerHTTPAllowed(ctx, b.shop, key.Customer, now)
	if err != nil || !allowed {
		return err
	}
	location := time.FixedZone("Asia/Yangon", 6*3600+30*60)
	body := b.template(ctx, "retention_expiry", retentionExpiryTemplate, map[string]string{
		"plan": key.Plan, "expiry": time.UnixMilli(expiryMS).In(location).Format("2006-01-02 15:04 MST"),
	})
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		managed, err := loadManagedCleanupKey(ctx, c, kind, key.ID)
		if err != nil {
			return err
		}
		if managed.Customer != key.Customer || managed.Panel != key.Panel || managed.Inbound != key.Inbound ||
			managed.ClientID != identity.ID || managed.Email != identity.Email || managed.Subscription != identity.SubID {
			return errConflict
		}
		query := "SELECT client_info FROM orders WHERE id=?"
		if kind == "free" {
			query = "SELECT client_info FROM free_keys WHERE id=?"
		}
		var live string
		if err := c.QueryRowContext(ctx, query, key.ID).Scan(&live); err != nil {
			return err
		}
		if live != key.Raw {
			return errConflict
		}
		var pending bool
		if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM key_renewals WHERE key_kind=? AND key_id=? AND status IN ('reserved','recovery'))", key.Kind, key.ID).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return errConflict
		}
		var leadsJSON string
		var days int
		if err := c.QueryRowContext(ctx, "SELECT retention_days,expiry_lead_days FROM key_retention_policy WHERE id=1").Scan(&days, &leadsJSON); err != nil {
			return err
		}
		var leads []int
		if err := json.Unmarshal([]byte(leadsJSON), &leads); err != nil {
			return err
		}
		schedule, err := retentionReminderSchedule(expiryMS, days, leads, nil)
		if err != nil {
			return err
		}
		prefix := fmt.Sprintf("tg-retention:%s:%d:", key.Kind, key.ID)
		epoch := fmt.Sprintf("%s%d:%s:", prefix, expiryMS, hashText(leadsJSON)[:12])
		stamp := now.UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, "UPDATE go_notification_outbox SET delivered_at=? WHERE delivered_at IS NULL AND id LIKE ? AND id NOT LIKE ?", stamp, prefix+"%", epoch+"%"); err != nil {
			return err
		}
		var chosen time.Time
		expiry := time.UnixMilli(expiryMS)
		for _, item := range schedule {
			if item.At.After(now) || item.At.Before(expiry) && !now.Before(expiry) {
				continue
			}
			if chosen.IsZero() || item.At.After(chosen) {
				chosen = item.At
			}
		}
		if chosen.IsZero() {
			return nil
		}
		id := fmt.Sprintf("%s%d", epoch, chosen.UnixMilli())
		if _, err := c.ExecContext(ctx, "UPDATE go_notification_outbox SET delivered_at=? WHERE delivered_at IS NULL AND id LIKE ? AND id<>?", stamp, epoch+"%", id); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at)
			VALUES(?,?,'telegram_customer:reminder',?,?,'')`, id, key.Customer, body, stamp)
		return err
	})
}

func (w monitoringWorker) retentionNoticeStatus(ctx context.Context, id string, recipient int64, now time.Time) (ready, obsolete bool) {
	fields := strings.Split(id, ":")
	if len(fields) != 6 || (fields[1] != "o" && fields[1] != "f") {
		return false, true
	}
	keyID, kErr := strconv.ParseInt(fields[2], 10, 64)
	expiry, eErr := strconv.ParseInt(fields[3], 10, 64)
	scheduled, sErr := strconv.ParseInt(fields[5], 10, 64)
	if kErr != nil || eErr != nil || sErr != nil || keyID < 1 || expiry < 1 || scheduled < 1 {
		return false, true
	}
	kind := "order"
	if fields[1] == "f" {
		kind = "free"
	}
	key, err := loadManagedCleanupKey(ctx, w.shop, kind, keyID)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, errConflict) {
		return false, true
	}
	if err != nil {
		return false, false
	}
	if key.Customer != recipient {
		return false, true
	}
	// Check local state before and after remote I/O, without holding a write lock.
	checkLocal := func() (bool, bool) {
		query := "SELECT key_enabled FROM orders WHERE id=? AND deleted_at IS NULL"
		if kind == "free" {
			query = "SELECT key_enabled FROM free_keys WHERE id=? AND deleted_at IS NULL"
		}
		var enabled bool
		err := w.shop.QueryRowContext(ctx, query, keyID).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !enabled {
			return false, true
		}
		if err != nil {
			return false, false
		}
		var leadsJSON string
		var days int
		var pending, queued bool
		err = w.shop.QueryRowContext(ctx, `SELECT expiry_lead_days,retention_days,
			EXISTS(SELECT 1 FROM key_renewals WHERE status IN ('reserved','recovery')
				AND ((key_kind=? AND key_id=?) OR (panel_id=? AND client_email=? COLLATE NOCASE))),
			EXISTS(SELECT 1 FROM go_notification_outbox WHERE id=? AND recipient_telegram_id=? AND delivered_at IS NULL)
			FROM key_retention_policy WHERE id=1`, fields[1], keyID, key.Panel, key.Email, id, recipient).Scan(&leadsJSON, &days, &pending, &queued)
		if err != nil {
			return false, false
		}
		if !queued || hashText(leadsJSON)[:12] != fields[4] || scheduled < expiry && now.UnixMilli() >= expiry {
			return false, true
		}
		if pending {
			return false, false
		}
		var leads []int
		if json.Unmarshal([]byte(leadsJSON), &leads) != nil {
			return false, false
		}
		plan, err := retentionReminderSchedule(expiry, days, leads, nil)
		if err != nil {
			return false, false
		}
		var latest int64
		for _, reminder := range plan {
			at := reminder.At.UnixMilli()
			if at <= now.UnixMilli() && (at >= expiry || now.UnixMilli() < expiry) {
				latest = max(latest, at)
			}
		}
		return latest == scheduled, latest != scheduled
	}
	if ready, obsolete := checkLocal(); !ready {
		return false, obsolete
	}
	read := w.readRetentionClient
	if read == nil {
		if w.panelCache == nil || w.panels.db == nil {
			return false, false
		}
		read = func(ctx context.Context, key managedCleanupKey) (xuiClientSnapshot, error) {
			client, err := w.panelCache.get(ctx, w.panels, key.Panel)
			if err != nil {
				return xuiClientSnapshot{}, err
			}
			return client.readClient(ctx, key.Email)
		}
	}
	probe, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	current, err := read(probe, key)
	if err != nil {
		return false, false
	}
	if current.ID != key.ClientID || current.Email != key.Email || current.SubID != key.Subscription ||
		len(current.InboundIDs) != 1 || current.InboundIDs[0] != key.Inbound || current.Expiry != expiry {
		return false, true
	}
	live, err := loadManagedCleanupKey(ctx, w.shop, kind, keyID)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, errConflict) {
		return false, true
	}
	if err != nil {
		return false, false
	}
	if live != key {
		return false, true
	}
	return checkLocal()
}

// Legacy expiry IDs do not carry an expiry or policy fingerprint. Managed
// keys must use the retention queue instead of sending those restored notices.
func (w monitoringWorker) legacyManagedExpiryNotice(ctx context.Context, id string) (retire, hold bool) {
	fields := strings.Split(id, ":")
	if len(fields) < 6 || fields[0] != "tg-reminder" || (fields[3] != "expiry" && fields[3] != "expired") {
		return false, false
	}
	kind := "order"
	if fields[1] == "f" {
		kind = "free"
	} else if fields[1] != "o" {
		return false, true
	}
	keyID, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || keyID < 1 {
		return false, true
	}
	var version int
	if err := w.shop.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return false, true
	}
	if version < 16 {
		return false, false
	}
	query := "SELECT EXISTS(SELECT 1 FROM go_provisioning_operations WHERE order_id=? AND state='completed')"
	if kind == "free" {
		query = "SELECT EXISTS(SELECT 1 FROM go_free_key_operations WHERE free_key_id=? AND state='completed')"
	}
	var managed bool
	if err := w.shop.QueryRowContext(ctx, query, keyID).Scan(&managed); err != nil {
		return false, true
	}
	return managed, false
}
