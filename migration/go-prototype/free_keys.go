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

func recoverInterruptedRedeems(ctx context.Context, shop *sql.DB, now time.Time) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		stamp := now.UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `UPDATE go_free_key_operations SET state='unknown',updated_at=? WHERE state='working'`, stamp); err != nil {
			return err
		}
		present, err := capacityReservationsExist(ctx, c)
		if err != nil || !present {
			return err
		}
		_, err = c.ExecContext(ctx, `UPDATE capacity_reservations SET state='uncertain',updated_at=? WHERE state='reserved' AND operation_id IN (SELECT operation_id FROM go_free_key_operations WHERE state='unknown')`, stamp)
		return err
	})
}

func newRedeemCode() (string, error) {
	value, err := randomToken(10)
	if err != nil {
		return "", err
	}
	return "FREE-" + strings.ToUpper(value), nil
}

// createRedeemBatch mirrors the Python bot's five-code batch, JP/SG catalog,
// 1–3650 day duration, one use, and no default expiry or cooldown.
func (b goTelegramBot) createRedeemBatch(ctx context.Context, actor int64, plan string, days int, panel, inbound int64, validators ...targetValidator) ([]string, error) {
	return b.createRedeemBatchTarget(ctx, actor, plan, days, panel, inbound, 0, validators...)
}

func (b goTelegramBot) createRedeemBatchTarget(ctx context.Context, actor int64, plan string, days int, panel, inbound, group int64, validators ...targetValidator) ([]string, error) {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "keys"); err != nil {
		return nil, errInvalid
	}
	plan = strings.ToLower(strings.TrimSpace(plan))
	if plan != "jp" && plan != "sg" || days < 1 || days > 3650 || group < 0 || group == 0 && (panel < 1 || inbound < 1) || group > 0 && (b.capacity == nil || panel != 0 || inbound != 0) {
		return nil, errInvalid
	}
	var validator targetValidator = xuiProvision{b.panels, b.cache}
	if len(validators) > 1 {
		return nil, errInvalid
	}
	if len(validators) == 1 {
		validator = validators[0]
	}
	if group == 0 && (validator == nil || validator.ValidateTarget(ctx, panel, inbound) != nil) {
		return nil, errInvalid
	}
	batchID, err := randomToken(16)
	if err != nil {
		return nil, err
	}
	stamp := b.now().UTC().Format(time.RFC3339Nano)
	codes := make([]string, 0, 5)
	err = financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := b.admin.authorizeTelegram(ctx, actor, "keys"); err != nil {
			return errInvalid
		}
		if group > 0 {
			var active bool
			if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM server_groups WHERE id=? AND status='active')", group).Scan(&active); err != nil || !active {
				return errInvalid
			}
		}
		for i := 0; i < 5; i++ {
			var code string
			for tries := 0; tries < 8; tries++ {
				code, err = newRedeemCode()
				if err != nil {
					return err
				}
				var exists int
				if scanErr := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM redeem_codes WHERE code=?)", code).Scan(&exists); scanErr != nil {
					return scanErr
				}
				if exists == 0 {
					break
				}
				code = ""
			}
			if code == "" {
				return errors.New("could not allocate unique redeem code")
			}
			res, err := c.ExecContext(ctx, `INSERT INTO free_keys(admin_id,user_id,plan,months,devices,panel_id,inbound_id,created,duration_days)
 VALUES(?,0,?,NULL,1,?,?,?,?)`, actor, strings.ToUpper(plan), nullablePositive(panel), nullablePositive(inbound), stamp, days)
			if err != nil {
				return err
			}
			freeID, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if group > 0 {
				if _, err := c.ExecContext(ctx, "INSERT INTO free_key_allocation_groups VALUES(?,?)", freeID, group); err != nil {
					return err
				}
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO redeem_codes(code,admin_id,free_key_id,batch_id,created,is_active,usage_limit,use_count)
 VALUES(?,?,?,?,?,1,1,0)`, code, actor, freeID, batchID, stamp); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO go_redeem_events(code,free_key_id,customer_id,action,created_at,detail)
 VALUES(?,?,0,'created',?,?)`, code, freeID, stamp, fmt.Sprintf("batch=%s plan=%s days=%d", batchID, plan, days)); err != nil {
				return err
			}
			codes = append(codes, code)
		}
		return nil
	})
	return codes, err
}

func randomToken(n int) (string, error) {
	value, err := operationUUID()
	if err != nil {
		return "", err
	}
	value = strings.ReplaceAll(value, "-", "")
	if n < 1 || n > len(value) {
		return "", errInvalid
	}
	return value[:n], nil
}

func (b goTelegramBot) redeemCode(ctx context.Context, customer int64, raw string, reconcile bool, providers ...provisionRemote) error {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if customer < 1 || len(code) != 15 || !strings.HasPrefix(code, "FREE-") {
		return errInvalid
	}
	var op provisionOperation
	var freeID int64
	stamp := b.now().UTC().Format(time.RFC3339Nano)
	var capacityRemote *remotePanelCapacity
	var group, selectedPanel, selectedInbound int64
	var groupClient, groupOp, groupEmail string
	if b.capacity != nil {
		var panel, inbound int64
		var existingState string
		err := b.shop.QueryRowContext(ctx, `SELECT coalesce((SELECT o.panel_id FROM go_free_key_operations o WHERE o.code=r.code),f.panel_id,0),coalesce((SELECT o.inbound_id FROM go_free_key_operations o WHERE o.code=r.code),f.inbound_id,0),coalesce((SELECT o.state FROM go_free_key_operations o WHERE o.code=r.code),'')
			FROM redeem_codes r JOIN free_keys f ON f.id=r.free_key_id WHERE r.code=? AND f.deleted_at IS NULL`, code).Scan(&panel, &inbound, &existingState)
		if err != nil {
			return err
		}
		if existingState == "" && panel == 0 && inbound == 0 {
			if err := b.shop.QueryRowContext(ctx, "SELECT group_id FROM free_key_allocation_groups g JOIN redeem_codes r ON r.free_key_id=g.free_key_id WHERE r.code=?", code).Scan(&group); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if group > 0 {
			if reconcile {
				return errConflict
			}
			var name string
			if err := b.shop.QueryRowContext(ctx, "SELECT name FROM users WHERE id=?", customer).Scan(&name); err != nil {
				return err
			}
			groupClient, err = operationUUID()
			if err != nil {
				return err
			}
			groupOp = "redeem:" + hashText(code)
			groupEmail = assignedClientEmail(name, customer, hashText(groupOp))
		} else if existingState == "" || existingState == "failed" && !reconcile {
			remote, readErr := b.capacity.remote(ctx, panel)
			if readErr != nil || b.now().Before(remote.ReadAt) || b.now().Sub(remote.ReadAt) > capacityFreshness {
				return errCapacityUnavailable
			}
			if target, ok := remote.ByInbound[inbound]; !ok || !target.Eligible {
				return errCapacityUnavailable
			}
			if _, err := b.capacity.buildView(ctx, remote); err != nil {
				return errCapacityUnavailable
			}
			capacityRemote = &remote
		}
	}
	claim := func(c *sql.Conn) error {
		var exists bool
		var usedBy sql.NullInt64
		var active, usageLimit, useCount int64
		var expiry sql.NullString
		var days, devices, panel, inbound int64
		err := c.QueryRowContext(ctx, `SELECT r.free_key_id,r.used_by,r.is_active,r.usage_limit,r.use_count,r.expires_at,
 coalesce(f.duration_days,30),f.devices,coalesce(f.panel_id,0),coalesce(f.inbound_id,0),
 EXISTS(SELECT 1 FROM go_free_key_operations o WHERE o.code=r.code)
 FROM redeem_codes r JOIN free_keys f ON f.id=r.free_key_id WHERE r.code=? AND f.deleted_at IS NULL`, code).
			Scan(&freeID, &usedBy, &active, &usageLimit, &useCount, &expiry, &days, &devices, &panel, &inbound, &exists)
		if err != nil {
			return err
		}
		if exists {
			err := c.QueryRowContext(ctx, `SELECT o.operation_id,o.free_key_id,o.customer_id,o.client_id,o.client_email,o.subscription_id,
 o.panel_id,o.inbound_id,o.expiry_ms,o.state,f.devices,coalesce(f.duration_days,30)
 FROM go_free_key_operations o JOIN free_keys f ON f.id=o.free_key_id WHERE o.code=?`, code).
				Scan(&op.ID, &freeID, &op.Customer, &op.ClientID, &op.Email, &op.SubID, &op.PanelID, &op.InboundID, &op.ExpiryMS, &op.State, &op.DeviceLimit, &op.ValidityDays)
			op.QuotaBytes = 0
			if err == nil && capacityRemote != nil && op.State == "failed" {
				if err := reserveCapacityTx(ctx, c, *capacityRemote, op.ID, op.InboundID, op.ClientID, op.Email, b.now()); err != nil {
					return err
				}
			}
			return err
		}
		if group > 0 {
			var savedGroup int64
			if err := c.QueryRowContext(ctx, "SELECT group_id FROM free_key_allocation_groups WHERE free_key_id=?", freeID).Scan(&savedGroup); err != nil || savedGroup != group {
				return errConflict
			}
			panel, inbound = selectedPanel, selectedInbound
		}
		if active != 1 || useCount >= usageLimit || usedBy.Valid && usedBy.Int64 != customer || days < 1 || devices < 1 || panel < 1 || inbound < 1 {
			return errConflict
		}
		if expiry.Valid && expiry.String != "" {
			when, parseErr := time.Parse(time.RFC3339Nano, expiry.String)
			if parseErr != nil || !b.now().Before(when) {
				return errConflict
			}
		}
		var name string
		if err := c.QueryRowContext(ctx, "SELECT name FROM users WHERE id=?", customer).Scan(&name); err != nil {
			return err
		}
		clientID, id := groupClient, groupOp
		if group == 0 {
			clientID, err = operationUUID()
			if err != nil {
				return err
			}
			id, err = operationUUID()
			if err != nil {
				return err
			}
		}
		subID, err := randomToken(12)
		if err != nil {
			return err
		}
		email := assignedClientEmail(name, customer, hashText("free:"+code+":"+clientID))
		if group > 0 {
			email = groupEmail
		}
		expires := b.now().Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
		if expires < 1 {
			return errInvalid
		}
		if stopErr := emergencyGuard(ctx, c, panel); stopErr != nil {
			return stopErr
		}
		changed, err := c.ExecContext(ctx, `UPDATE redeem_codes SET used_by=?,used_at=?,use_count=use_count+1
 WHERE code=? AND is_active=1 AND used_by IS NULL AND use_count<usage_limit`, customer, stamp, code)
		if err != nil {
			return err
		}
		if n, _ := changed.RowsAffected(); n != 1 {
			return errConflict
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_free_key_operations(operation_id,code,free_key_id,customer_id,client_id,client_email,subscription_id,panel_id,inbound_id,expiry_ms,state,updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,'reserved',?)`, id, code, freeID, customer, clientID, email, subID, panel, inbound, expires, stamp); err != nil {
			return err
		}
		if capacityRemote != nil {
			if err := reserveCapacityTx(ctx, c, *capacityRemote, id, inbound, clientID, email, b.now()); err != nil {
				return err
			}
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_redeem_events(code,free_key_id,customer_id,action,created_at) VALUES(?,?,?,'claimed',?)`, code, freeID, customer, stamp); err != nil {
			return err
		}
		op = provisionOperation{ID: id, State: "reserved", ClientID: clientID, Customer: customer, CustomerName: name, Email: email, SubID: subID,
			PanelID: panel, InboundID: inbound, ValidityDays: days, DeviceLimit: devices, ExpiryMS: expires}
		return nil
	}
	var err error
	if group > 0 {
		err = b.capacity.allocateInGroup(ctx, group, groupOp, groupClient, groupEmail, func(c *sql.Conn, panel, inbound int64) error {
			selectedPanel, selectedInbound = panel, inbound
			return claim(c)
		})
		if errors.Is(err, errAllocationExists) {
			err = financeTransaction(ctx, b.shop, claim)
		}
	} else {
		err = financeTransaction(ctx, b.shop, claim)
	}
	if err != nil && !errors.Is(err, errConflict) {
		return err
	}
	if err != nil {
		return b.redeemReply(ctx, customer, b.template(ctx, "redeem_unusable_contact_admin", "ဤ Redeem Code ကို အသုံးမပြုနိုင်ပါ။ Admin ထံ ဆက်သွယ်ပါ။", nil), nil)
	}
	if op.Customer != customer {
		return b.redeemReply(ctx, customer, b.template(ctx, "redeem_unusable", "ဤ Redeem Code ကို အသုံးမပြုနိုင်ပါ။", nil), nil)
	}
	if op.State == "completed" {
		return b.redeemReply(ctx, customer, b.template(ctx, "redeem_already_used", "ဤ Redeem Code ကို အသုံးပြုပြီးပါပြီ။ Key ကို /keys မှ ကြည့်နိုင်ပါသည်။", nil), nil)
	}
	if op.State == "working" {
		return b.redeemReply(ctx, customer, b.template(ctx, "free_key_pending", "သင့် Free Key ကို ထုတ်ပေးနေဆဲဖြစ်ပါသည်။ ခဏအကြာ /keys ကိုစစ်ပါ။", nil), nil)
	}
	if op.State == "failed" && reconcile {
		return b.redeemReply(ctx, customer, b.template(ctx, "free_key_not_found_panel", "Panel တွင် Key မတွေ့သေးပါ။ Admin ကို ဆက်သွယ်ပါ။", nil), nil)
	}
	var provider provisionRemote = xuiProvision{b.panels, b.cache}
	if len(providers) > 1 {
		return errInvalid
	}
	if len(providers) == 1 {
		provider = providers[0]
	}
	if provider == nil {
		return errInvalid
	}
	var release releaseCheck
	if !reconcile && op.State != "unknown" && b.capacity != nil {
		check, e := b.capacity.afterRelease(ctx, op.PanelID)
		if e != nil {
			return e
		}
		release = check
	}
	claimErr := financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if !reconcile && op.State != "unknown" {
			if err := emergencyGuard(ctx, c, op.PanelID); err != nil {
				return err
			}
			if b.capacity != nil {
				if e := release.verify(ctx, c, op); e != nil {
					return e
				}
			}
		}
		result, err := c.ExecContext(ctx, "UPDATE go_free_key_operations SET state='working',updated_at=? WHERE operation_id=? AND state=?", stamp, op.ID, op.State)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return errConflict
		}
		return nil
	})
	if errors.Is(claimErr, errConflict) {
		return b.redeemReply(ctx, customer, b.template(ctx, "free_key_pending", "သင့် Free Key ကို ထုတ်ပေးနေဆဲဖြစ်ပါသည်။ ခဏအကြာ /keys ကိုစစ်ပါ။", nil), nil)
	}
	if claimErr != nil {
		return claimErr
	}
	var result provisionResult
	var issued issuedClient
	if reconcile || op.State == "unknown" {
		result, issued = provider.Reconcile(ctx, op)
	} else {
		result, issued = provider.Create(ctx, op)
	}
	if result == remoteSucceeded && !issued.validFor(op) {
		result = remoteUnknown
	}
	state := "unknown"
	if result == remoteFailed {
		state = "failed"
	} else if result == remoteSucceeded {
		state = "completed"
	}
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if result == remoteSucceeded {
			blob, err := json.Marshal(issued)
			if err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `UPDATE free_keys SET user_id=?,client_info=?,panel_id=?,inbound_id=?,connection_notified=0,first_connected_at=NULL,expiry_reminder_sent=0,expiry_reminder_at=NULL
 WHERE id=? AND deleted_at IS NULL AND (user_id=0 OR user_id=?)`, customer, string(blob), op.PanelID, op.InboundID, freeID, customer); err != nil {
				return err
			}
			body, err := freeKeyReceipt(ctx, c, op, freeID, issued)
			if err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at)
 VALUES(?,?,?,?,?,'')`, "tg-free:"+op.ID, customer, "telegram_customer:free-key", body, stamp); err != nil {
				return err
			}
			var adminTelegram int64
			if err := c.QueryRowContext(ctx, "SELECT admin_id FROM redeem_codes WHERE code=?", code).Scan(&adminTelegram); err != nil {
				return err
			}
			var adminTemplate string
			if err := c.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key='free_key_admin_notice'").Scan(&adminTemplate); err != nil {
				adminTemplate = "Redeem Code {code} ကို customer {customer_name} (Telegram ID {customer_id}) အသုံးပြုပြီး Free Key ထုတ်ပေးပြီးပါပြီ။"
			}
			adminMessage := renderTelegramTemplate("free_key_admin_notice", adminTemplate, "Redeem Code {code} ကို customer {customer_name} (Telegram ID {customer_id}) အသုံးပြုပြီး Free Key ထုတ်ပေးပြီးပါပြီ။", map[string]string{"code": code, "customer_name": op.CustomerName, "customer_id": strconv.FormatInt(customer, 10)})
			if adminTelegram > 0 {
				if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at)
 VALUES(?,?,?,?,?,'')`, "tg-free-admin:"+op.ID, adminTelegram, "telegram_admin:keys", adminMessage, stamp); err != nil {
					return err
				}
			}
		}
		if _, err := c.ExecContext(ctx, "UPDATE go_free_key_operations SET state=?,updated_at=? WHERE operation_id=?", state, stamp, op.ID); err != nil {
			return err
		}
		capacityState := "uncertain"
		if state == "completed" {
			capacityState = "confirmed"
		} else if state == "failed" {
			capacityState = "released"
		}
		if err := setReservationState(ctx, c, op.ID, capacityState, stamp); err != nil {
			return err
		}
		action := "reconciled"
		if !reconcile {
			action = "completed"
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_redeem_events(code,free_key_id,customer_id,action,created_at,detail) VALUES(?,?,?,?,?,?)`, code, freeID, customer, action, stamp, state); err != nil {
			return err
		}
		return nil
	})
}

func freeKeyReceipt(ctx context.Context, c *sql.Conn, op provisionOperation, freeKeyID int64, key issuedClient) (string, error) {
	if !key.validFor(op) {
		return "", errors.New("free key receipt failed verification")
	}
	var name, panelName, plan string
	var days int64
	if err := c.QueryRowContext(ctx, `SELECT coalesce(u.name,''),coalesce(p.name,''),f.plan,coalesce(f.duration_days,30)
 FROM free_keys f LEFT JOIN users u ON u.id=f.user_id LEFT JOIN panels p ON p.id=f.panel_id WHERE f.id=? AND f.user_id=? AND f.deleted_at IS NULL`, freeKeyID, op.Customer).Scan(&name, &panelName, &plan, &days); err != nil {
		return "", err
	}
	if name == "" {
		name = fmt.Sprintf("TG-%d", op.Customer)
	}
	if panelName == "" {
		if err := c.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key='customer_value_unavailable'").Scan(&panelName); err != nil || panelName == "" {
			panelName = "မရရှိပါ"
		}
	}
	panelName = renderTelegramTemplate("customer_value_unavailable", panelName, "မရရှိပါ", nil)
	expiry := time.UnixMilli(op.ExpiryMS).UTC().Format("2006-01-02 15:04 UTC")
	var bodyTemplate string
	if err := c.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key='free_key_delivery'").Scan(&bodyTemplate); err != nil {
		bodyTemplate = "🎁 Free key ကို ထုတ်ပေးပြီးပါပြီ။ အသုံးပြုပေးသည့်အတွက် ကျေးဇူးတင်ပါသည်။"
	}
	prefix := renderTelegramTemplate("free_key_delivery", bodyTemplate, "🎁 Free key ကို ထုတ်ပေးပြီးပါပြီ။ အသုံးပြုပေးသည့်အတွက် ကျေးဇူးတင်ပါသည်။", nil)
	fallback := "{message}\n\n👤 Customer: {customer}\n📡 Panel: {panel}\n📊 Data quota: Unlimited · {days} ရက်\n⏳ သက်တမ်းကုန်မည့်ရက်: {expiry}\nSubscription: {subscription}\nConfig Key: {config}"
	body := renderTelegramTemplate("free_key_receipt", fallback, fallback, map[string]string{"message": prefix, "customer": name, "panel": panelName, "days": strconv.FormatInt(days, 10), "expiry": expiry, "subscription": key.SubscriptionURL, "config": key.URI})
	if len(body) > 4000 {
		return "", errInvalid
	}
	return body, nil
}

func (b goTelegramBot) setRedeemCodeActive(ctx context.Context, actor int64, code string, active bool) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "keys"); err != nil {
		return errInvalid
	}
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := b.admin.authorizeTelegram(ctx, actor, "keys"); err != nil {
			return errInvalid
		}
		result, err := c.ExecContext(ctx, "UPDATE redeem_codes SET is_active=? WHERE code=? AND used_by IS NULL", boolInt(active), strings.ToUpper(code))
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return errConflict
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_redeem_events(code,free_key_id,customer_id,action,created_at,detail)
 SELECT code,free_key_id,0,?, ?,? FROM redeem_codes WHERE code=?`, map[bool]string{true: "activated", false: "deactivated"}[active], b.now().UTC().Format(time.RFC3339Nano), fmt.Sprintf("actor=%d", actor), strings.ToUpper(code))
		return err
	})
}

func (b goTelegramBot) setRedeemCodePolicy(ctx context.Context, actor int64, code string, limit int64, expiry string) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "keys"); err != nil || limit != 1 {
		return errInvalid
	}
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) != 15 || !strings.HasPrefix(code, "FREE-") {
		return errInvalid
	}
	var expiryValue any
	if !strings.EqualFold(expiry, "none") {
		parsed, err := time.Parse(time.RFC3339, expiry)
		if err != nil {
			return errInvalid
		}
		expiryValue = parsed.UTC().Format(time.RFC3339Nano)
	}
	return financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := b.admin.authorizeTelegram(ctx, actor, "keys"); err != nil {
			return errInvalid
		}
		result, err := c.ExecContext(ctx, `UPDATE redeem_codes SET usage_limit=?,expires_at=? WHERE code=? AND used_by IS NULL AND use_count<=?`, limit, expiryValue, code, limit)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return errConflict
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_redeem_events(code,free_key_id,customer_id,action,created_at,detail)
	 SELECT code,free_key_id,0,'configured',?,? FROM redeem_codes WHERE code=?`, b.now().UTC().Format(time.RFC3339Nano), fmt.Sprintf("one_use expiry=%s actor=%d", expiry, actor), code)
		return err
	})
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (b goTelegramBot) handleRedeemCommand(ctx context.Context, chat, actor int64, raw string) error {
	fields := strings.Fields(raw)
	if len(fields) == 2 && strings.EqualFold(fields[1], "MANAGE") {
		if _, err := b.admin.authorizeTelegram(ctx, actor, "keys"); err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.showRedeemCodes(ctx, chat)
	}
	if len(fields) == 5 && strings.EqualFold(fields[1], "CONFIG") {
		limit, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || limit != 1 || b.setRedeemCodePolicy(ctx, actor, fields[2], limit, fields[4]) != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "redeem_config_usage", "Code တစ်ခုကို တစ်ကြိမ်သာ အသုံးပြုနိုင်သည်။ သက်တမ်းကုန်ရက်ကို RFC3339 UTC သို့မဟုတ် none ဖြင့်ထည့်ပါ။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "redeem_config_saved", "Redeem code သတ်မှတ်ချက်ကို သိမ်းပြီးပါပြီ။", nil), nil)
	}
	if len(fields) == 2 {
		return b.redeemCode(ctx, actor, fields[1], false)
	}
	if len(fields) != 4 || !strings.EqualFold(fields[1], "GENERATED") {
		return b.api.sendText(ctx, chat, b.template(ctx, "redeem_usage", "Code: /redeem [code]. Admin batch: /redeem GENERATED [jp|sg] [days]. Manage: /redeem MANAGE.", nil), nil)
	}
	if _, err := b.admin.authorizeTelegram(ctx, actor, "keys"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	days, err := strconv.Atoi(fields[3])
	plan := strings.ToLower(fields[2])
	if err != nil || (plan != "jp" && plan != "sg") || days < 1 || days > 3650 {
		return b.api.sendText(ctx, chat, b.template(ctx, "redeem_region_invalid", "JP သို့မဟုတ် SG ကိုရွေးပြီး ရက်ကို 1 မှ 3650 အတွင်း ထည့်ပါ။", nil), nil)
	}
	if b.capacity != nil {
		rows, err := b.shop.QueryContext(ctx, "SELECT id,display_name FROM server_groups WHERE status='active' ORDER BY priority,stable_id")
		if err != nil {
			return err
		}
		defer rows.Close()
		var buttons [][]telegramButton
		for rows.Next() {
			var group int64
			var name string
			if err := rows.Scan(&group, &name); err != nil {
				return err
			}
			buttons = append(buttons, []telegramButton{{trimButton(name), fmt.Sprintf("redeem-group:%s:%d:%d", plan, days, group)}})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		if len(buttons) == 0 {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_groups_empty", "လက်ရှိ ရွေးချယ်နိုင်သော Server Group မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_group_prompt", "Server Group ကို ရွေးပါ။", nil), &telegramMarkup{Inline: buttons})
	}
	targets, err := b.eligibleTargets(ctx)
	if err != nil || len(targets) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "redeem_target_missing", "အသုံးပြုနိုင်သော Panel သို့မဟုတ် Inbound မရှိပါ။", nil), nil)
	}
	buttons := [][]telegramButton{}
	for _, target := range targets {
		label := b.template(ctx, "redeem_target_button", "{panel} · {inbound}", map[string]string{"panel": target.panelName, "inbound": target.inboundName})
		buttons = append(buttons, []telegramButton{{label, fmt.Sprintf("redeem-target:%s:%d:%d:%d", plan, days, target.panelID, target.inboundID)}})
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "redeem_batch_preview", "Free Key batch ကြိုတင်ကြည့်ရန်\nPlan: {plan}\nသက်တမ်း: {days} ရက်\nCode: 5 ခု\nCode တစ်ခုလျှင်: 1 ကြိမ်\nသက်တမ်းကုန်ရက်: မသတ်မှတ်\nPanel နှင့် Inbound ကိုရွေးပါ။", map[string]string{"plan": strings.ToUpper(plan), "days": strconv.Itoa(days)}), &telegramMarkup{Inline: buttons})
}

func (b goTelegramBot) showRedeemCodes(ctx context.Context, chat int64) error {
	rows, err := b.shop.QueryContext(ctx, `SELECT r.code,r.is_active,r.expires_at,r.usage_limit,r.use_count,f.plan,coalesce(f.duration_days,30),coalesce(u.name,'')
 FROM redeem_codes r JOIN free_keys f ON f.id=r.free_key_id LEFT JOIN users u ON u.id=r.used_by ORDER BY r.created DESC LIMIT 20`)
	if err != nil {
		return errors.New("redeem code history unavailable")
	}
	defer rows.Close()
	type redeemRow struct {
		code                  string
		active, expiry        sql.NullInt64
		validExpiry, customer sql.NullString
		limit, used, days     int
		plan                  string
	}
	var records []redeemRow
	for rows.Next() {
		var item redeemRow
		var expiryText sql.NullString
		if err := rows.Scan(&item.code, &item.active, &expiryText, &item.limit, &item.used, &item.plan, &item.days, &item.customer); err != nil {
			return err
		}
		item.validExpiry = expiryText
		records = append(records, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	lines := []string{}
	buttons := [][]telegramButton{}
	for _, item := range records {
		code, plan, active, limit, used, days := item.code, item.plan, int(item.active.Int64), item.limit, item.used, item.days
		expiry, customer := item.validExpiry, item.customer
		state := b.template(ctx, "redeem_status_active", "ဖွင့်ထားသည်", nil)
		if active != 1 {
			state = b.template(ctx, "redeem_status_disabled", "ပိတ်ထားသည်", nil)
		}
		expiryText := b.template(ctx, "redeem_expiry_unset", "မသတ်မှတ်", nil)
		if expiry.Valid {
			expiryText = expiry.String
		}
		customerText := b.template(ctx, "redeem_customer_unused", "မသုံးရသေး", nil)
		if customer.Valid {
			customerText = customer.String
		}
		lines = append(lines, b.template(ctx, "redeem_code_row", "{code} · {plan} · {days} ရက် · {used}/{limit} ကြိမ် · {status} · {expiry} · {customer}", map[string]string{"code": code, "plan": strings.ToUpper(plan), "days": strconv.Itoa(days), "used": strconv.Itoa(used), "limit": strconv.Itoa(limit), "status": state, "expiry": expiryText, "customer": customerText}))
		next := 0
		if active == 1 {
			next = 0
		} else {
			next = 1
		}
		labelKey, labelFallback := "redeem_toggle_button_enable", "ဖွင့်ရန်"
		if active == 1 {
			labelKey, labelFallback = "redeem_toggle_button_disable", "ပိတ်ရန်"
		}
		buttons = append(buttons, []telegramButton{{b.template(ctx, labelKey, labelFallback, nil), fmt.Sprintf("redeem-toggle:%s:%d", code, next)}})
	}
	if len(lines) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "redeem_codes_empty", "ကုဒ်မရှိသေးပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "redeem_codes_list", "Redeem Code များ · မကြာသေးမီ 20 ခု\n{entries}\nBatch: /redeem GENERATED [jp|sg] [days] · Policy: /redeem CONFIG [code] 1 [RFC3339-or-none]", map[string]string{"entries": strings.Join(lines, "\n")}), &telegramMarkup{Inline: buttons})
}

func (b goTelegramBot) showFreeKeyHistory(ctx context.Context, chat int64) error {
	rows, err := b.shop.QueryContext(ctx, `SELECT f.id,f.plan,coalesce(f.duration_days,30),f.user_id,coalesce(u.name,''),f.key_enabled,f.client_info,r.code,r.is_active
 FROM free_keys f LEFT JOIN users u ON u.id=f.user_id LEFT JOIN redeem_codes r ON r.free_key_id=f.id
 WHERE f.deleted_at IS NULL ORDER BY f.id DESC LIMIT 20`)
	if err != nil {
		return errors.New("free key history unavailable")
	}
	defer rows.Close()
	type freeHistoryRow struct {
		id, user, days, enabled int
		plan, name              string
		info, code              sql.NullString
		codeActive              sql.NullInt64
	}
	var records []freeHistoryRow
	for rows.Next() {
		var item freeHistoryRow
		if err := rows.Scan(&item.id, &item.plan, &item.days, &item.user, &item.name, &item.enabled, &item.info, &item.code, &item.codeActive); err != nil {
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
	lines := []string{}
	for _, item := range records {
		state := b.template(ctx, "free_key_history_unclaimed", "မရွေးရသေး", nil)
		if item.info.Valid {
			state = b.template(ctx, "free_key_history_customer", "Customer {customer_id} · {name}", map[string]string{"customer_id": strconv.Itoa(item.user), "name": item.name})
		}
		if item.enabled == 0 {
			state += " · " + b.template(ctx, "free_key_history_disabled", "ပိတ်ထားသည်", nil)
		}
		codeText := b.template(ctx, "free_key_history_no_code", "မရှိပါ", nil)
		if item.code.Valid {
			codeText = item.code.String
		}
		lines = append(lines, b.template(ctx, "free_key_history_row", "#{key_id} · {plan} · {days} ရက် · {state} · {code}", map[string]string{"key_id": strconv.Itoa(item.id), "plan": strings.ToUpper(item.plan), "days": strconv.Itoa(item.days), "state": state, "code": codeText}))
	}
	if len(lines) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "free_key_history_empty", "Free Key မရှိသေးပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "free_key_history_list", "Free Key မှတ်တမ်း · မကြာသေးမီ 20 ခု\n{entries}", map[string]string{"entries": strings.Join(lines, "\n")}), nil)
}

func (b goTelegramBot) redeemReply(ctx context.Context, chat int64, text string, markup *telegramMarkup) error {
	if b.quietRedeem {
		return errConflict
	}
	return b.api.sendText(ctx, chat, text, markup)
}
