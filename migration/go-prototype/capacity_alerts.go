package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

const capacityAlertDDL = `CREATE TABLE IF NOT EXISTS capacity_alert_settings (
	panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE CASCADE,
	inbound_id INTEGER NOT NULL CHECK(inbound_id>=0),
	warning_clients INTEGER NOT NULL CHECK(warning_clients BETWEEN 1 AND 1000000),
	cooldown_seconds INTEGER NOT NULL CHECK(cooldown_seconds BETWEEN 60 AND 86400),
	PRIMARY KEY(panel_id,inbound_id));
CREATE TABLE IF NOT EXISTS capacity_alert_state (
	panel_id INTEGER NOT NULL REFERENCES panels(id) ON DELETE CASCADE,
	inbound_id INTEGER NOT NULL CHECK(inbound_id>=0),
	state TEXT NOT NULL CHECK(state IN ('normal','warning','full')),
	last_observed TEXT NOT NULL,
	last_warning TEXT NOT NULL,
	sequence INTEGER NOT NULL,
	PRIMARY KEY(panel_id,inbound_id));`

func migrateCapacityAlerts(ctx context.Context, db *sql.DB) error {
	if err := migrateAllocationControls(ctx, db); err != nil {
		return err
	}
	return financeTransaction(ctx, db, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil || version.version >= 15 {
			return err
		}
		if _, err := c.ExecContext(ctx, capacityAlertDDL+" PRAGMA user_version=15"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		for key, body := range capacityAlertDefaults {
			if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO bot_message_templates(template_key,body) VALUES(?,?)", key, body); err != nil {
				return err
			}
		}
		return integrity(ctx, c, "main")
	})
}

var capacityAlertDefaults = map[string]string{
	"capacity_warning":   "Panel #{panel} · Inbound #{inbound} တွင် အသုံးပြုမှု {used}/{limit} ရောက်ပါပြီ။",
	"capacity_full":      "Panel #{panel} · Inbound #{inbound} ပြည့်နေပါပြီ။ အသုံးပြုမှု {used}/{limit} ဖြစ်ပါသည်။",
	"capacity_recovered": "Panel #{panel} · Inbound #{inbound} တွင် capacity ပြန်လည်ရရှိပါပြီ။ အသုံးပြုမှု {used}/{limit} ဖြစ်ပါသည်။",
}

func (w monitoringWorker) observeCapacity(ctx context.Context, view capacityView, now time.Time) error {
	at, err := time.Parse(time.RFC3339Nano, view.LastSuccessfulSync)
	if !view.Fresh || view.PanelID < 1 || err != nil || now.Before(at) || now.Sub(at) > capacityFreshness {
		return nil
	}
	owner, err := w.ownerRecipient(ctx)
	if err != nil {
		return err
	}
	return financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		if err := validateCapacitySnapshot(ctx, c, remotePanelCapacity{PanelID: view.PanelID, ReadAt: at}); err != nil {
			if errors.Is(err, errCapacityUnavailable) {
				return nil
			}
			return err
		}
		if err := observeCapacityScope(ctx, c, view.PanelID, 0, view.ActualClients+view.ReservedClients, view.EffectivePanelMaximum, owner, at, now); err != nil {
			return err
		}
		for _, in := range view.Inbounds {
			if err := observeCapacityScope(ctx, c, view.PanelID, in.InboundID, in.ActualClients+in.ReservedClients, in.MaxClients, owner, at, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func observeCapacityScope(ctx context.Context, c *sql.Conn, panel, inbound int64, used, limit int, owner int64, at, now time.Time) error {
	if limit < 1 {
		return nil
	}
	warning, cooldown := min(70, limit), 900
	if inbound > 0 {
		warning = max(1, (limit*7)/8)
	}
	err := c.QueryRowContext(ctx, "SELECT warning_clients,cooldown_seconds FROM capacity_alert_settings WHERE panel_id=? AND inbound_id=?", panel, inbound).Scan(&warning, &cooldown)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	prior, lastSeen, lastWarning, seq := "normal", "", "", 0
	err = c.QueryRowContext(ctx, "SELECT state,last_observed,last_warning,sequence FROM capacity_alert_state WHERE panel_id=? AND inbound_id=?", panel, inbound).Scan(&prior, &lastSeen, &lastWarning, &seq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if lastSeen != "" {
		previous, err := time.Parse(time.RFC3339Nano, lastSeen)
		if err != nil {
			return err
		}
		if !at.After(previous) {
			return nil
		}
	}
	state, event := "normal", ""
	switch {
	case used >= limit:
		state = "full"
	case used >= min(warning, limit):
		state = "warning"
	}
	if state != prior {
		switch state {
		case "full":
			event = "capacity_full"
		case "warning":
			if prior == "full" {
				event = "capacity_recovered"
			} else if last, err := time.Parse(time.RFC3339Nano, lastWarning); err != nil || now.Sub(last) >= time.Duration(cooldown)*time.Second {
				event = "capacity_warning"
			}
		case "normal":
			event = "capacity_recovered"
		}
	}
	if event != "" {
		seq++
		if event == "capacity_warning" {
			lastWarning = now.UTC().Format(time.RFC3339Nano)
		}
		var body string
		if err := c.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key=?", event).Scan(&body); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		body = renderTelegramTemplate(event, body, capacityAlertDefaults[event], map[string]string{"panel": strconv.FormatInt(panel, 10), "inbound": strconv.FormatInt(inbound, 10), "used": strconv.Itoa(used), "limit": strconv.Itoa(limit)})
		id := fmt.Sprintf("capacity:%d:%d:%d", panel, inbound, seq)
		if _, err := c.ExecContext(ctx, "INSERT INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES(?,?,?,?,?)", id, owner, event, body, now.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	_, err = c.ExecContext(ctx, `INSERT INTO capacity_alert_state VALUES(?,?,?,?,?,?) ON CONFLICT(panel_id,inbound_id) DO UPDATE SET
		state=excluded.state,last_observed=excluded.last_observed,last_warning=excluded.last_warning,sequence=excluded.sequence`, panel, inbound, state, at.UTC().Format(time.RFC3339Nano), lastWarning, seq)
	return err
}

func (w monitoringWorker) pollCapacityAlerts(ctx context.Context, service *capacityService) {
	if service == nil || w.botToken == "" {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rows, err := w.shop.QueryContext(ctx, "SELECT id FROM panels WHERE enabled=1 ORDER BY id")
			if err != nil {
				continue
			}
			var ids []int64
			for rows.Next() {
				var id int64
				if rows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			rows.Close()
			for _, id := range ids {
				readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				view, _, err := service.snapshot(readCtx, id)
				if err == nil {
					_ = w.observeCapacity(readCtx, view, w.now())
				}
				cancel()
				if ctx.Err() != nil {
					return
				}
			}
		}
	}
}

func (w monitoringWorker) capacityNoticeStatus(ctx context.Context, id, kind string, now time.Time) (bool, bool) {
	var panel, inbound, seq int64
	if n, err := fmt.Sscanf(id, "capacity:%d:%d:%d", &panel, &inbound, &seq); err != nil || n != 3 {
		return false, true
	}
	var latest int64
	var state, stamp string
	err := w.shop.QueryRowContext(ctx, "SELECT state,sequence,last_observed FROM capacity_alert_state WHERE panel_id=? AND inbound_id=?", panel, inbound).Scan(&state, &latest, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return false, true
	}
	if err != nil {
		return false, false
	}
	if latest != seq || kind == "capacity_warning" && state != "warning" || kind == "capacity_full" && state != "full" || kind == "capacity_recovered" && state == "full" {
		return false, true
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	return err == nil && !now.Before(at) && now.Sub(at) <= capacityFreshness && !at.Before(w.started), false
}
