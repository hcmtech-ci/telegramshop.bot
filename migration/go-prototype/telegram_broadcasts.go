package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
)

type broadcastRecipient struct {
	ID                 int64
	FileID, Kind, Body string
	Attempts           int
}

func parseBroadcastAudience(raw string) ([]int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "all" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) == 0 || len(parts) > 100 {
		return nil, errInvalid
	}
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(parts))
	for _, part := range parts {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || id < 1 || seen[id] {
			return nil, errInvalid
		}
		seen[id] = true
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

func (b goTelegramBot) handleBroadcastCommand(ctx context.Context, chat, actor, updateID int64, raw string) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	fields := strings.Fields(raw)
	if len(fields) < 2 {
		return b.api.sendText(ctx, chat, b.template(ctx, "broadcast_usage", "အသုံးပြုပုံ: /broadcast all [စာသား] သို့မဟုတ် /broadcast [customer ID များ] [စာသား]", nil), nil)
	}
	if _, err := parseBroadcastAudience(fields[1]); err != nil && !strings.EqualFold(fields[1], "all") {
		return b.api.sendText(ctx, chat, b.template(ctx, "broadcast_audience_invalid", "Audience ကို all သို့မဟုတ် customer Telegram ID 100 ခုအထိ comma ဖြင့်ထည့်ပါ။", nil), nil)
	}
	flow := telegramTopupFlow{Token: hashText(fmt.Sprintf("broadcast:%d:%d", actor, updateID))[:24], Audience: strings.ToLower(fields[1])}
	if len(fields) > 2 {
		flow.MediaKind = "text"
		flow.Name = strings.TrimSpace(strings.TrimPrefix(raw, fields[0]+" "+fields[1]))
		return b.previewBroadcast(ctx, chat, actor, flow)
	}
	if err := b.saveFlow(ctx, actor, "broadcast-compose", flow); err != nil {
		return err
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "broadcast_content_prompt", "Broadcast စာသား သို့မဟုတ် ဓာတ်ပုံ၊ document၊ video၊ voice ပို့ပါ။ Preview ပြပြီးမှ အတည်ပြုနိုင်ပါသည်။", nil), nil)
}

func (b goTelegramBot) previewBroadcast(ctx context.Context, chat, actor int64, flow telegramTopupFlow) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	ids, err := b.resolveBroadcastAudience(ctx, flow.Audience)
	if err != nil || len(ids) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "broadcast_no_recipients", "ရွေးထားသော audience တွင် ပို့နိုင်သော customer မရှိပါ။", nil), nil)
	}
	if flow.MediaKind == "" {
		flow.MediaKind = "text"
	}
	if flow.MediaKind == "text" && (flow.Name == "" || len(flow.Name) > 4000) || flow.MediaKind != "text" && (flow.FileID == "" || len(flow.Name) > 1024) {
		return b.api.sendText(ctx, chat, b.template(ctx, "broadcast_content_invalid", "Broadcast စာသား သို့မဟုတ် media caption မမှန်ပါ။", nil), nil)
	}
	if err := b.saveFlow(ctx, actor, "broadcast-confirm", flow); err != nil {
		return err
	}
	kindLabel := telegramMediaLabel(ctx, b, flow.MediaKind)
	preview := b.template(ctx, "broadcast_preview", "Broadcast ကြိုတင်ကြည့်ရန်\nလက်ခံသူ: {recipients}\nအမျိုးအစား: {kind}\n\n{body}", map[string]string{"recipients": strconv.Itoa(len(ids)), "kind": kindLabel, "body": flow.Name})
	if len(preview) > 3900 {
		preview = preview[:3900]
	}
	markup := &telegramMarkup{Inline: [][]telegramButton{{{b.template(ctx, "button_broadcast_confirm", "အတည်ပြုပြီး ပို့ရန်", nil), "broadcast-confirm:" + flow.Token}, {b.template(ctx, "button_broadcast_cancel", "မလုပ်တော့ပါ", nil), "broadcast-cancel:" + flow.Token}}}}
	return b.api.sendText(ctx, chat, preview, markup)
}

func (b goTelegramBot) resolveBroadcastAudience(ctx context.Context, audience string) ([]int64, error) {
	selected, err := parseBroadcastAudience(audience)
	if err != nil && !strings.EqualFold(audience, "all") {
		return nil, errInvalid
	}
	admins := map[int64]bool{}
	rows, err := b.admin.db.QueryContext(ctx, "SELECT telegram_id FROM admin_accounts WHERE telegram_id IS NOT NULL")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			admins[id] = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	allowed := map[int64]bool{}
	if strings.EqualFold(audience, "all") {
		rows, err := b.shop.QueryContext(ctx, "SELECT id FROM users ORDER BY id")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			if id > 0 && !admins[id] {
				allowed[id] = true
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	} else {
		for _, id := range selected {
			if admins[id] {
				continue
			}
			var exists int
			if err := b.shop.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", id).Scan(&exists); err != nil {
				return nil, err
			}
			if exists == 1 {
				allowed[id] = true
			}
		}
	}
	ids := make([]int64, 0, len(allowed))
	for id := range allowed {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

func (b goTelegramBot) createBroadcast(ctx context.Context, actor int64, flow telegramTopupFlow, now time.Time) error {
	account, err := b.admin.authorizeTelegram(ctx, actor, "broadcast")
	if err != nil {
		return errInvalid
	}
	ids, err := b.resolveBroadcastAudience(ctx, flow.Audience)
	if err != nil || len(ids) == 0 {
		return errInvalid
	}
	kind := flow.MediaKind
	if kind == "" {
		kind = "text"
	}
	if kind != "text" && kind != "photo" && kind != "document" && kind != "video" && kind != "voice" {
		return errInvalid
	}
	if flow.Name == "" || len(flow.Name) > 4000 || kind != "text" && len(flow.Name) > 1024 || kind != "text" && flow.FileID == "" {
		return errInvalid
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
			return errInvalid
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_telegram_broadcasts(id,actor_account_id,actor_telegram_id,audience,kind,body,file_id,status,created_at,confirmed_at)
 VALUES(?,?,?,?,?,?,?,'queued',?,?) ON CONFLICT(id) DO NOTHING`, flow.Token, account.ID, actor, flow.Audience, kind, flow.Name, nullString(flow.FileID), stamp, stamp); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_telegram_broadcast_recipients(broadcast_id,customer_id,state,updated_at) VALUES(?,?,'pending',?)`, flow.Token, id, stamp); err != nil {
				return err
			}
		}
		return nil
	})
}

func (b goTelegramBot) runBroadcastWorker(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := b.deliverBroadcastBatch(ctx, b.now()); err != nil {
			slog.Error("telegram broadcast delivery pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (b goTelegramBot) recoverBroadcasts(ctx context.Context, now time.Time) error {
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE go_telegram_broadcast_recipients SET state='unconfirmed',updated_at=? WHERE state='sending'", now.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, `UPDATE go_telegram_broadcasts SET status='partial',completed_at=? WHERE status IN ('queued','sending')
 AND NOT EXISTS(SELECT 1 FROM go_telegram_broadcast_recipients r WHERE r.broadcast_id=go_telegram_broadcasts.id AND r.state IN ('pending','sending'))`, now.UTC().Format(time.RFC3339Nano))
		return err
	})
}

func (b goTelegramBot) deliverBroadcastBatch(ctx context.Context, now time.Time) error {
	rows, err := b.shop.QueryContext(ctx, `SELECT r.broadcast_id,r.customer_id,b.kind,b.body,coalesce(b.file_id,''),r.attempts
 FROM go_telegram_broadcast_recipients r JOIN go_telegram_broadcasts b ON b.id=r.broadcast_id
 WHERE r.state='pending' AND (r.next_attempt_at='' OR r.next_attempt_at<=?) AND b.status IN ('queued','sending')
 ORDER BY b.created_at,r.customer_id LIMIT 5`, now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	type pending struct {
		ID                 string
		Customer           int64
		Kind, Body, FileID string
		Attempts           int
	}
	items := []pending{}
	for rows.Next() {
		var n pending
		if err := rows.Scan(&n.ID, &n.Customer, &n.Kind, &n.Body, &n.FileID, &n.Attempts); err != nil {
			_ = rows.Close()
			return err
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, item := range items {
		if err := b.sendBroadcastRecipient(ctx, item.ID, item.Customer, item.Kind, item.Body, item.FileID, item.Attempts, now); err != nil {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

func (b goTelegramBot) sendBroadcastRecipient(ctx context.Context, id string, customer int64, kind, body, fileID string, attempts int, now time.Time) error {
	stamp := now.UTC().Format(time.RFC3339Nano)
	err := financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, `UPDATE go_telegram_broadcast_recipients SET state='sending',updated_at=? WHERE broadcast_id=? AND customer_id=? AND state='pending'`, stamp, id, customer)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errConflict
		}
		_, err = c.ExecContext(ctx, "UPDATE go_telegram_broadcasts SET status='sending' WHERE id=? AND status='queued'", id)
		return err
	})
	if errors.Is(err, errConflict) {
		return nil
	}
	if err != nil {
		return err
	}
	var sendErr error
	switch kind {
	case "text":
		sendErr = b.api.sendText(ctx, customer, body, nil)
	case "photo":
		sendErr = b.api.sendMediaFile(ctx, "sendPhoto", "photo", customer, fileID, body, nil)
	case "document":
		sendErr = b.api.sendMediaFile(ctx, "sendDocument", "document", customer, fileID, body, nil)
	case "video":
		sendErr = b.api.sendMediaFile(ctx, "sendVideo", "video", customer, fileID, body, nil)
	case "voice":
		sendErr = b.api.sendMediaFile(ctx, "sendVoice", "voice", customer, fileID, body, nil)
	default:
		sendErr = errInvalid
	}
	state, next := "sent", ""
	var limited *telegramRateLimitError
	if errors.As(sendErr, &limited) {
		state = "pending"
		delay := limited.RetryAfter
		if delay < time.Second {
			delay = time.Second
		}
		next = now.Add(delay).UTC().Format(time.RFC3339Nano)
		attempts++
	} else if sendErr != nil {
		if errors.Is(sendErr, errInvalid) {
			state = "failed"
		} else {
			state = "unconfirmed"
		}
		attempts++
	}
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE go_telegram_broadcast_recipients SET state=?,attempts=?,next_attempt_at=?,updated_at=? WHERE broadcast_id=? AND customer_id=? AND state='sending'", state, attempts, next, b.now().UTC().Format(time.RFC3339Nano), id, customer); err != nil {
			return err
		}
		var pendingCount, sendingCount, failedCount int
		if err := c.QueryRowContext(ctx, `SELECT sum(state='pending'),sum(state='sending'),sum(state IN ('failed','unconfirmed')) FROM go_telegram_broadcast_recipients WHERE broadcast_id=?`, id).Scan(&pendingCount, &sendingCount, &failedCount); err != nil {
			return err
		}
		if pendingCount == 0 && sendingCount == 0 {
			status := "completed"
			if failedCount > 0 {
				status = "partial"
			}
			_, err := c.ExecContext(ctx, "UPDATE go_telegram_broadcasts SET status=?,completed_at=? WHERE id=? AND status IN ('queued','sending')", status, b.now().UTC().Format(time.RFC3339Nano), id)
			return err
		}
		return nil
	})
}

func (b goTelegramBot) showBroadcastStatus(ctx context.Context, chat, actor int64) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	rows, err := b.shop.QueryContext(ctx, `SELECT b.id,b.status,count(r.customer_id),sum(r.state='sent'),sum(r.state IN ('failed','unconfirmed')),sum(r.state='pending') FROM go_telegram_broadcasts b LEFT JOIN go_telegram_broadcast_recipients r ON r.broadcast_id=b.id GROUP BY b.id ORDER BY b.created_at DESC LIMIT 10`)
	if err != nil {
		return err
	}
	type statusRow struct {
		id, status                   string
		total, sent, failed, pending int
	}
	var records []statusRow
	defer rows.Close()
	for rows.Next() {
		var item statusRow
		if err := rows.Scan(&item.id, &item.status, &item.total, &item.sent, &item.failed, &item.pending); err != nil {
			return err
		}
		records = append(records, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(records) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "broadcast_status_empty", "Broadcast မရှိသေးပါ။", nil), nil)
	}
	lines := []string{b.template(ctx, "broadcast_status_header", "နောက်ဆုံး Broadcast 10 ခု", nil)}
	for _, item := range records {
		lines = append(lines, b.template(ctx, "broadcast_status_row", "{id} · {status} · ပို့ပြီး {sent}/{total} · မအောင်မြင်/မသေချာ {failed} · ကျန် {pending}", map[string]string{"id": item.id, "status": b.broadcastStatusLabel(ctx, item.status), "sent": strconv.Itoa(item.sent), "total": strconv.Itoa(item.total), "failed": strconv.Itoa(item.failed), "pending": strconv.Itoa(item.pending)}))
	}
	return b.api.sendText(ctx, chat, strings.Join(lines, "\n"), nil)
}

func (b goTelegramBot) requestBroadcastCancel(ctx context.Context, chat, actor int64, id string) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "broadcast_cancel_prompt", "ဆိုင်းငံ့နေသော လက်ခံသူများကိုသာ ပယ်ဖျက်မည်။ ပို့နေသောစာကို ပြန်ရုပ်သိမ်း၍မရပါ။ အတည်ပြုပါ။", nil), &telegramMarkup{Inline: [][]telegramButton{{{b.template(ctx, "button_broadcast_stop", "ဆိုင်းငံ့စာများ ပယ်ဖျက်ရန်", nil), "broadcast-stop:" + id}}}})
}

func (b goTelegramBot) cancelBroadcast(ctx context.Context, actor int64, id string) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
		return errInvalid
	}
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
			return errInvalid
		}
		_, err := c.ExecContext(ctx, "UPDATE go_telegram_broadcast_recipients SET state='cancelled',updated_at=? WHERE broadcast_id=? AND state='pending'", b.now().UTC().Format(time.RFC3339Nano), id)
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `UPDATE go_telegram_broadcasts SET status=CASE WHEN EXISTS(SELECT 1 FROM go_telegram_broadcast_recipients WHERE broadcast_id=? AND state='sending') THEN 'sending' ELSE 'cancelled' END,
 completed_at=CASE WHEN EXISTS(SELECT 1 FROM go_telegram_broadcast_recipients WHERE broadcast_id=? AND state='sending') THEN NULL ELSE ? END WHERE id=? AND status IN ('queued','sending')`, id, id, b.now().UTC().Format(time.RFC3339Nano), id)
		return err
	})
}

func (b goTelegramBot) requestMaintenance(ctx context.Context, chat, actor int64, raw string) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	fields := strings.Fields(raw)
	if len(fields) != 2 || (fields[1] != "on" && fields[1] != "off") {
		return b.api.sendText(ctx, chat, b.template(ctx, "maintenance_usage", "အသုံးပြုပုံ: /maintenance on သို့မဟုတ် /maintenance off", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "maintenance_confirm", "Maintenance ကို {state} ပြောင်းမည်။ Customer Telegram နှင့် Mini App API အသစ်များ ခေတ္တပိတ်မည်။ အတည်ပြုပါ။", map[string]string{"state": maintenanceStateLabel(ctx, b, fields[1])}), &telegramMarkup{Inline: [][]telegramButton{{{b.template(ctx, "button_confirm", "အတည်ပြုရန်", nil), "maintenance-confirm:" + fields[1]}}}})
}

func (b goTelegramBot) setMaintenance(ctx context.Context, actor int64, enabled bool) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
		return errInvalid
	}
	value := "0"
	if enabled {
		value = "1"
	}
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := b.admin.authorizeTelegram(ctx, actor, "broadcast"); err != nil {
			return errInvalid
		}
		_, err := c.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES('maintenance_mode',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", value)
		return err
	})
}
