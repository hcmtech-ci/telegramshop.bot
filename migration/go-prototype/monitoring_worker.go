package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type monitoringWorker struct {
	shop                *sql.DB
	admin               *sql.DB
	panels              panelStore
	panelCache          *panelReadCache
	monitors            *monitorReads
	botToken            string
	started             time.Time
	now                 func() time.Time
	send                func(context.Context, string, int64, string) error
	readRetentionClient func(context.Context, managedCleanupKey) (xuiClientSnapshot, error)
	pollPanel           func(context.Context, panelMonitoringConfig) pollResult
}

type panelMonitoringConfig struct {
	id                           int64
	name                         string
	interval, failures, cooldown int
	policy                       *healthPolicy
	cpu, memory, disk            float64
	alerts                       bool
}

type pollResult struct {
	config                  panelMonitoringConfig
	metrics, panelReachable bool
	sample                  healthSample
	reading                 *monitorReading
}

func (w monitoringWorker) configs(ctx context.Context) ([]panelMonitoringConfig, error) {
	var v int
	if err := w.shop.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return nil, err
	}
	if v >= 23 {
		return w.healthJobs(ctx)
	}
	rows, err := w.shop.QueryContext(ctx, `SELECT p.id,coalesce(p.name,''),m.poll_interval_sec,m.failure_threshold,
 m.cooldown_minutes,m.cpu_limit,m.memory_limit,m.disk_limit,m.alerts_enabled
 FROM panel_monitoring m JOIN panels p ON p.id=m.panel_id WHERE p.enabled=1 ORDER BY p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []panelMonitoringConfig
	for rows.Next() {
		var c panelMonitoringConfig
		var alerts int
		if err := rows.Scan(&c.id, &c.name, &c.interval, &c.failures, &c.cooldown, &c.cpu, &c.memory, &c.disk, &alerts); err != nil {
			return nil, err
		}
		if c.id < 1 || c.interval < 15 || c.interval > 25 || c.failures < 1 || c.failures > 10 || c.cooldown < 5 || c.cooldown > 1440 {
			continue
		}
		c.alerts = alerts == 1
		result = append(result, c)
	}
	return result, rows.Err()
}

func (w monitoringWorker) poll(ctx context.Context, c panelMonitoringConfig) pollResult {
	if c.policy != nil {
		return w.probe(ctx, c)
	}
	result := pollResult{config: c}
	pollCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result.reading = w.monitors.read(pollCtx, w.panels, c.id, w.now)
	result.metrics = result.reading != nil && result.reading.fresh(w.now())
	client, err := w.panelCache.get(pollCtx, w.panels, c.id)
	if err == nil {
		_, err = client.inbounds(pollCtx)
		result.panelReachable = err == nil
	}
	return result
}

// run uses two workers, skips panels already in flight, and polls each configured
// panel only after its own persisted interval. The caller owns the runtime guard.
func (w monitoringWorker) run(ctx context.Context) {
	if w.now == nil {
		w.now = time.Now
	}
	if w.send == nil {
		w.send = sendTelegramOwnerMessage
	}
	jobs := make(chan panelMonitoringConfig, 8)
	results := make(chan pollResult, 8)
	var workers sync.WaitGroup
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for c := range jobs {
				poll := w.poll
				if w.pollPanel != nil {
					poll = w.pollPanel
				}
				result := poll(ctx, c)
				select {
				case results <- result:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	next := map[int64]time.Time{}
	inflight := map[int64]bool{}
	for {
		select {
		case result := <-results:
			delete(inflight, result.config.id)
			w.evaluate(ctx, result)
		case <-ticker.C:
			configs, err := w.configs(ctx)
			if err != nil {
				continue
			}
			now := w.now()
			for id, deadline := range next {
				if !now.Before(deadline) {
					delete(next, id)
				}
			}
			for _, c := range configs {
				if inflight[c.id] || now.Before(next[c.id]) {
					continue
				}
				select {
				case jobs <- c:
					inflight[c.id] = true
					next[c.id] = now.Add(time.Duration(c.interval) * time.Second)
				default:
				}
			}
			w.drainOutbox(ctx, now)
		case <-ctx.Done():
			close(jobs)
			workers.Wait()
			close(results)
			finish, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			for result := range results {
				w.evaluate(finish, result)
			}
			cancel()
			return
		}
	}
}

func (w monitoringWorker) evaluate(ctx context.Context, r pollResult) {
	if r.config.policy != nil {
		if ctx.Err() == nil {
			_ = w.recordHealth(ctx, r)
		}
		return
	}
	if !r.config.alerts {
		return
	}
	known := map[string]*bool{}
	known["panel_unreachable"] = boolValue(!r.panelReachable)
	known["agent_unavailable"] = boolValue(!r.metrics)
	if r.metrics {
		known["three_x_ui_down"] = statusDown(r.reading.Services.Panel)
		known["xray_down"] = statusDown(r.reading.Services.Xray)
		known["cpu_threshold"] = thresholdExceeded(r.reading.CPU, r.config.cpu)
		known["memory_threshold"] = thresholdBytes(r.reading.Memory, r.config.memory)
		known["disk_threshold"] = thresholdBytes(r.reading.Disk, r.config.disk)
	}
	for event, condition := range known {
		if condition == nil {
			continue
		}
		_ = w.transition(ctx, r.config, event, *condition, w.now())
	}
}

func boolValue(v bool) *bool { return &v }
func statusDown(v *string) *bool {
	if v == nil {
		return nil
	}
	return boolValue(*v == "down")
}
func thresholdExceeded(v *float64, limit float64) *bool {
	if v == nil {
		return nil
	}
	return boolValue(*v >= limit)
}
func thresholdBytes(v *monitorBytes, limit float64) *bool {
	if v == nil || v.Total == nil || *v.Total <= 0 {
		return nil
	}
	return boolValue((*v.Used / *v.Total * 100) >= limit)
}

func (w monitoringWorker) transition(ctx context.Context, c panelMonitoringConfig, event string, problem bool, now time.Time) error {
	return financeTransaction(ctx, w.shop, func(conn *sql.Conn) error {
		active, failures, lastAlert := 0, 0, int64(0)
		err := conn.QueryRowContext(ctx, `SELECT active,failures,last_alert_at FROM go_panel_monitor_alert_state WHERE panel_id=? AND event=?`, c.id, event).Scan(&active, &failures, &lastAlert)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		stamp := now.Unix()
		if problem {
			failures++
			shouldAlert := failures >= c.failures && (active == 0 || stamp-lastAlert >= int64(c.cooldown*60))
			if shouldAlert {
				recipient, err := w.ownerRecipient(ctx)
				if err != nil {
					return err
				}
				body := monitoringAlertText(c, event, false)
				id := fmt.Sprintf("monitor:%d:%s:%d", c.id, event, stamp)
				if _, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES(?,?,?,?,?)`, id, recipient, "monitoring", body, now.UTC().Format(time.RFC3339Nano)); err != nil {
					return err
				}
				active, lastAlert = 1, stamp
			}
		} else {
			if active == 1 {
				recipient, err := w.ownerRecipient(ctx)
				if err != nil {
					return err
				}
				id := fmt.Sprintf("monitor:%d:%s:recovered:%d", c.id, event, stamp)
				if _, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES(?,?,?,?,?)`, id, recipient, "monitoring_recovery", monitoringAlertText(c, event, true), now.UTC().Format(time.RFC3339Nano)); err != nil {
					return err
				}
			}
			active, failures = 0, 0
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO go_panel_monitor_alert_state(panel_id,event,active,failures,last_alert_at,updated_at)
 VALUES(?,?,?,?,?,?) ON CONFLICT(panel_id,event) DO UPDATE SET active=excluded.active,failures=excluded.failures,last_alert_at=excluded.last_alert_at,updated_at=excluded.updated_at`, c.id, event, active, failures, lastAlert, stamp)
		return err
	})
}

func (w monitoringWorker) ownerRecipient(ctx context.Context) (int64, error) {
	var id int64
	err := w.admin.QueryRowContext(ctx, `SELECT telegram_id FROM admin_accounts WHERE role='owner' AND active=1 AND telegram_id>0`).Scan(&id)
	return id, err
}

func monitoringAlertText(c panelMonitoringConfig, event string, recovered bool) string {
	labels := map[string]string{
		"panel_unreachable": "Panel ချိတ်ဆက်မှု", "agent_unavailable": "Monitoring Agent",
		"three_x_ui_down": "3x-UI ဝန်ဆောင်မှု", "xray_down": "Xray ဝန်ဆောင်မှု",
		"cpu_threshold": "CPU အသုံးပြုမှု", "memory_threshold": "RAM အသုံးပြုမှု", "disk_threshold": "Disk အသုံးပြုမှု",
	}
	label := labels[event]
	if label == "" {
		label = "Panel အခြေအနေ"
	}
	state := "ပြဿနာတွေ့ရှိသည်"
	prefix := "⚠️"
	if recovered {
		state = "ပြန်လည်ကောင်းမွန်လာသည်"
		prefix = "✅"
	}
	return fmt.Sprintf("%s HCM Manager: Panel #%d တွင် %s %s။", prefix, c.id, label, state)
}

func (w monitoringWorker) drainOutbox(ctx context.Context, now time.Time) {
	rows, err := w.shop.QueryContext(ctx, `SELECT id,recipient_telegram_id,kind,body,attempt_count FROM go_notification_outbox WHERE delivered_at IS NULL AND (next_attempt_at='' OR next_attempt_at<=?) ORDER BY created_at,id LIMIT 10`, now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return
	}
	type notice struct {
		id        string
		recipient int64
		kind      string
		body      string
		attempts  int
	}
	items := []notice{}
	for rows.Next() {
		var n notice
		if rows.Scan(&n.id, &n.recipient, &n.kind, &n.body, &n.attempts) == nil {
			items = append(items, n)
		}
	}
	_ = rows.Close()
	for _, n := range items {
		if strings.HasPrefix(n.id, "recovery-event:") {
			current, e := w.recoveryEventCurrent(ctx, n.id)
			if e != nil {
				continue
			}
			if !current {
				_, _ = w.shop.ExecContext(ctx, "UPDATE go_notification_outbox SET next_attempt_at='9999-12-31' WHERE id=? AND delivered_at IS NULL", n.id)
				continue
			}
		}
		if (strings.HasPrefix(n.id, "health:") || n.kind == "recovery_owner") && n.attempts >= 6 {
			_, _ = w.shop.ExecContext(ctx, "UPDATE go_notification_outbox SET next_attempt_at=\x279999-12-31\x27 WHERE id=?", n.id)
			continue
		}
		allowed, err := w.notificationRecipientActive(ctx, n.recipient, n.kind)
		if err != nil {
			continue
		}
		if !allowed {
			_, _ = w.shop.ExecContext(ctx, `UPDATE go_notification_outbox SET delivered_at=? WHERE id=? AND delivered_at IS NULL`, now.UTC().Format(time.RFC3339Nano), n.id)
			continue
		}
		if strings.HasPrefix(n.id, "capacity:") {
			ready, obsolete := w.capacityNoticeStatus(ctx, n.id, n.kind, now)
			if obsolete {
				_, _ = w.shop.ExecContext(ctx, "UPDATE go_notification_outbox SET delivered_at=? WHERE id=? AND delivered_at IS NULL", now.UTC().Format(time.RFC3339Nano), n.id)
			}
			if !ready {
				continue
			}
		}
		if retire, hold := w.legacyManagedExpiryNotice(ctx, n.id); retire || hold {
			if retire {
				_, _ = w.shop.ExecContext(ctx, "UPDATE go_notification_outbox SET delivered_at=? WHERE id=? AND delivered_at IS NULL", now.UTC().Format(time.RFC3339Nano), n.id)
			}
			continue
		}
		if strings.HasPrefix(n.id, "tg-retention:") {
			ready, obsolete := w.retentionNoticeStatus(ctx, n.id, n.recipient, now)
			if !ready {
				if obsolete {
					_, _ = w.shop.ExecContext(ctx, "UPDATE go_notification_outbox SET delivered_at=? WHERE id=? AND delivered_at IS NULL", now.UTC().Format(time.RFC3339Nano), n.id)
				} else {
					_, _ = w.shop.ExecContext(ctx, "UPDATE go_notification_outbox SET next_attempt_at=? WHERE id=? AND delivered_at IS NULL", now.Add(time.Minute).UTC().Format(time.RFC3339Nano), n.id)
				}
				continue
			}
		}
		if n.kind == "recovery_owner" {
			// Persist the attempt before delivery. A lost response or restart
			// consumes the attempt and cannot reset the backoff or retry budget.
			delay := jitterPanelSyncDelay(time.Minute<<n.attempts, time.Minute)
			claim, e := w.shop.ExecContext(ctx, `UPDATE go_notification_outbox SET attempt_count=attempt_count+1,next_attempt_at=? WHERE id=? AND delivered_at IS NULL AND attempt_count=? AND (next_attempt_at='' OR next_attempt_at<=?)`, now.Add(delay).UTC().Format(time.RFC3339Nano), n.id, n.attempts, now.UTC().Format(time.RFC3339Nano))
			if e != nil {
				continue
			}
			if changed, e := claim.RowsAffected(); e != nil || changed != 1 {
				continue
			}
		}
		if err := w.send(ctx, w.botToken, n.recipient, n.body); err != nil {
			if n.kind == "recovery_owner" {
				continue
			}
			delay := time.Second * time.Duration(1<<min(n.attempts, 10))
			if delay > time.Hour {
				delay = time.Hour
			}
			next := now.Add(delay).UTC().Format(time.RFC3339Nano)
			_, _ = w.shop.ExecContext(ctx, `UPDATE go_notification_outbox SET attempt_count=attempt_count+1,next_attempt_at=? WHERE id=? AND delivered_at IS NULL`, next, n.id)
			continue
		}
		_, _ = w.shop.ExecContext(ctx, `UPDATE go_notification_outbox SET delivered_at=? WHERE id=? AND delivered_at IS NULL`, now.UTC().Format(time.RFC3339Nano), n.id)
	}
}

func (w monitoringWorker) notificationRecipientActive(ctx context.Context, recipient int64, kind string) (bool, error) {
	if recipient <= 0 {
		return false, nil
	}
	var allowed int
	if kind == "health_panels" {
		ok, e := w.notificationRecipientActive(ctx, recipient, "telegram_admin:panels")
		if !ok || e != nil {
			return false, e
		}
		return w.notificationRecipientActive(ctx, recipient, "telegram_admin:monitoring")
	}
	if strings.HasPrefix(kind, "telegram_admin:") {
		permission := strings.TrimPrefix(kind, "telegram_admin:")
		if !knownAdminPermission(permission) {
			return false, nil
		}
		err := w.admin.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_accounts a WHERE a.telegram_id=? AND a.active=1 AND
 (a.role='owner' OR (a.role='admin' AND NOT EXISTS(SELECT 1 FROM admin_denied_permissions d WHERE d.account_id=a.id AND d.permission=?) AND
 (NOT EXISTS(SELECT 1 FROM admin_security_policy WHERE id=1 AND require_admin_totp=1) OR EXISTS(SELECT 1 FROM account_factors f WHERE f.account_id=a.id)))))`, recipient, permission).Scan(&allowed)
		return allowed == 1, err
	}
	if kind == "telegram_customer:free-key" || kind == "telegram_customer:account" || kind == "telegram_customer:reminder" || kind == "telegram_customer:automation" {
		err := w.shop.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", recipient).Scan(&allowed)
		return allowed == 1, err
	}
	err := w.admin.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM admin_accounts WHERE telegram_id=? AND active=1 AND role='owner')", recipient).Scan(&allowed)
	return allowed == 1, err
}

func sendTelegramOwnerMessage(ctx context.Context, token string, recipient int64, message string) error {
	if token == "" || recipient < 1 || len(message) < 1 || len(message) > 4000 {
		return errors.New("notification unavailable")
	}
	endpoint := "https://api.telegram.org/bot" + token + "/sendMessage"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(url.Values{"chat_id": {fmt.Sprint(recipient)}, "text": {message}}.Encode()))
	if err != nil {
		return errors.New("notification unavailable")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("notification unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("notification unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 2049))
	if err != nil || len(data) > 2048 {
		return errors.New("notification unavailable")
	}
	var result struct {
		OK bool `json:"ok"`
	}
	if json.Unmarshal(data, &result) != nil || !result.OK {
		return errors.New("notification unavailable")
	}
	return nil
}
