package main

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

const recoveryEventsSQL = recoveryListSQL + `, events AS (
 SELECT kind,id,'ambiguous' event FROM operations WHERE kind IN ('checkout','manual','free_key','renewal') AND state IN ('unknown','recovery')
 UNION SELECT r.kind,r.ref,'completed' FROM recovery_reviews r JOIN operations o ON o.kind=r.kind AND o.id=r.ref WHERE o.state IN ('completed','complete','refunded')
 UNION SELECT r.kind,r.ref,'required' FROM recovery_reviews r JOIN operations o ON o.kind=r.kind AND o.id=r.ref WHERE r.state='open' AND o.state NOT IN ('completed','complete','refunded','declined')
 UNION SELECT h.kind,h.ref,'financial' FROM recovery_history h JOIN operations o ON o.kind=h.kind AND o.id=h.ref WHERE h.reason='financial_conflict' AND o.state NOT IN ('completed','complete','refunded','declined')
 UNION SELECT h.kind,h.ref,'exhausted' FROM recovery_history h JOIN operations o ON o.kind=h.kind AND o.id=h.ref WHERE h.action='evidence_claim' AND o.state IN ('unknown','recovery') GROUP BY h.kind,h.ref HAVING count(*)>=5
 UNION SELECT h.kind,h.ref,'exhausted' FROM recovery_history h JOIN operations o ON o.kind=h.kind AND o.id=h.ref WHERE h.action='retry_claim' AND o.state='reserved' GROUP BY h.kind,h.ref HAVING count(*)>=3
 UNION SELECT h.kind,h.ref,'retry_blocked' FROM recovery_history h JOIN operations o ON o.kind=h.kind AND o.id=h.ref WHERE h.action='retry_blocked' AND o.state='reserved'
 )`

func (w monitoringWorker) recoveryEventCurrent(ctx context.Context, id string) (bool, error) {
	p := strings.Split(id, ":")
	if len(p) != 4 || p[0] != "recovery-event" {
		return false, errInvalid
	}
	ref, e := strconv.ParseInt(p[2], 10, 64)
	if e != nil {
		return false, errInvalid
	}
	var present bool
	e = w.shop.QueryRowContext(ctx, recoveryEventsSQL+" SELECT EXISTS(SELECT 1 FROM events WHERE kind=? AND id=? AND event=?)", p[1], ref, p[3]).Scan(&present)
	return present, e
}

// Materialize recovery events into the existing outbox. This never dispatches
// or settles an operation. Permanent event keys provide restart-safe suppression.
func (w monitoringWorker) recoveryNotifications(ctx context.Context) error {
	if w.admin == nil {
		return nil
	}
	recipient, err := w.ownerRecipient(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		rows, err := c.QueryContext(ctx, recoveryEventsSQL+` SELECT kind,id,event FROM events WHERE NOT EXISTS(SELECT 1 FROM go_notification_outbox n WHERE n.id='recovery-event:'||events.kind||':'||events.id||':'||events.event) ORDER BY kind,id,event LIMIT 50`)
		if err != nil {
			return err
		}
		type event struct {
			kind, code string
			ref        int64
		}
		items := []event{}
		for rows.Next() {
			var e event
			if err = rows.Scan(&e.kind, &e.ref, &e.code); err != nil {
				rows.Close()
				return err
			}
			items = append(items, e)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		defaults := map[string]string{
			"ambiguous":     "လုပ်ဆောင်မှု {kind} #{ref} ၏ ရလဒ်ကို မသေချာပါ။ ထပ်မလုပ်မီ စစ်ဆေးရန်လိုပါသည်။",
			"completed":     "လုပ်ဆောင်မှု {kind} #{ref} ကို ပြန်လည်ဖြေရှင်းပြီးပါပြီ။",
			"required":      "လုပ်ဆောင်မှု {kind} #{ref} ကို ပြန်လည်စစ်ဆေးရန် လိုအပ်ပါသည်။",
			"financial":     "လုပ်ဆောင်မှု {kind} #{ref} ၏ ငွေစာရင်းအထောက်အထားကို စစ်ဆေးရန်လိုပါသည်။",
			"exhausted":     "လုပ်ဆောင်မှု {kind} #{ref} အတွက် စစ်ဆေးမှုအကြိမ်ရေ ပြည့်သွားပါပြီ။",
			"retry_blocked": "လုပ်ဆောင်မှု {kind} #{ref} ကို ထပ်လုပ်ရန် လုံခြုံရေးစစ်ဆေးမှုက တားဆီးထားပါသည်။",
		}
		for _, e := range items {
			key := "operation_recovery_" + e.code
			fallback := defaults[e.code]
			if _, err = c.ExecContext(ctx, "INSERT OR IGNORE INTO bot_message_templates(template_key,body) VALUES(?,?)", key, fallback); err != nil {
				return err
			}
			var body string
			if err = c.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key=?", key).Scan(&body); err != nil {
				return err
			}
			body = renderTelegramTemplate(key, body, fallback, map[string]string{"kind": e.kind, "ref": strconv.FormatInt(e.ref, 10)})
			id := "recovery-event:" + e.kind + ":" + strconv.FormatInt(e.ref, 10) + ":" + e.code
			if _, err = c.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at) VALUES(?,?,'recovery_owner',?,?)`, id, recipient, body, w.now().UTC().Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
		return nil
	})
}
