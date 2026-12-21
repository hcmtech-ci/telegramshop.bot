package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var goTemplatePlaceholder = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)
var customerGateMu sync.Mutex
var customerMessageWindows = map[int64][]time.Time{}
var customerGateNotices = map[int64]time.Time{}

var goTemplateRequired = map[string][]string{
	"operation_recovery_review":        {"kind", "ref", "state"},
	"operation_recovery_required":      {"kind", "ref"},
	"operation_recovery_ambiguous":     {"kind", "ref"},
	"operation_recovery_completed":     {"kind", "ref"},
	"operation_recovery_financial":     {"kind", "ref"},
	"operation_recovery_exhausted":     {"kind", "ref"},
	"operation_recovery_retry_blocked": {"kind", "ref"},
	"welcome":                          {"shop_name", "customer_name", "balance"},
	"telegram_id":                      {"customer_id"},
	"plans_list":                       {"plans"},
	"wallet_balance":                   {"balance", "details"},
	"payment_instructions":             {"account_name", "account_number", "amount", "instructions"},
	"topup_received":                   {"topup_id"},
	"topup_approved":                   {"amount", "balance"},
	"topup_rejected":                   {"topup_id"},
	"order_placed":                     {"order_id", "plan", "payment", "balance"},
	"key_delivery":                     {"plan_name", "customer_name", "panel_name", "quota", "days", "expiry", "subscription", "config"},
	"renewal_receipt":                  {"plan", "renewal_id", "customer", "panel", "quota", "expiry", "subscription", "config"},
	"button_select":                    {"name"},
	"button_pay_account":               {"name"},
	"button_renew_plan":                {"plan"},
	"maintenance_confirm":              {"state"},
	"redeem_batch_preview":             {"plan", "days"},
	"redeem_batch_confirm":             {"plan", "days", "panel", "inbound"},
	"redeem_created_list":              {"codes"},
	"redeem_target_button":             {"panel", "inbound"},
	"broadcast_preview":                {"recipients", "kind", "body"},
	"broadcast_status_row":             {"id", "status", "sent", "total", "failed", "pending"},
	"redeem_code_row":                  {"code", "plan", "days", "used", "limit", "status", "expiry", "customer"},
	"redeem_codes_list":                {"entries"},
	"free_key_history_list":            {"entries"},
	"free_key_history_row":             {"key_id", "plan", "days", "state", "code"},
	"free_key_history_customer":        {"customer_id", "name"},
	"free_key_receipt":                 {"message", "customer", "panel", "days", "expiry", "subscription", "config"},
	"go_key_delivery":                  {"plan_name", "customer_name", "panel_name", "quota", "days", "expiry", "subscription", "config"},
	"go_purchase_summary":              {"group", "plan", "quota", "days", "devices", "amount"},
	"button_copy_key":                  {},
	"button_copy_sub":                  {},
	"go_renewal_receipt":               {"plan", "renewal_id", "customer", "panel", "quota", "expiry", "subscription", "config"},
	"customer_spam_admin_notice":       {"customer_id", "until"},
	"support_received_notice":          {"message_id", "customer_id", "kind"},
	"customer_history_row":             {"order_id", "plan", "amount", "status"},
	"free_key_admin_notice":            {"code", "customer_name", "customer_id"},
	"reminder_expired":                 {"plan"},
	"reminder_expiry":                  {"plan", "hours", "expiry"},
	"reminder_low_quota":               {"plan", "remaining"},
	"reminder_free_admin":              {"key_id", "plan", "customer_id", "body"},
	"wallet_adjusted_receipt":          {"action", "amount", "balance"},
	"wallet_adjustment_preview":        {"action", "customer_id", "amount", "reason", "before", "after"},
	"issue_preview":                    {"name", "customer_id", "plan", "quota", "days", "devices", "amount"},
	"allocation_drain_entered":         {"panel"},
	"allocation_drain_left":            {"panel"},
	"allocation_maintenance_entered":   {"panel"},
	"allocation_maintenance_left":      {"panel"},
	"retention_expiry":                 {"plan", "expiry"},
	"capacity_warning":                 {"panel", "inbound", "used", "limit"},
	"capacity_full":                    {"panel", "inbound", "used", "limit"},
	"capacity_recovered":               {"panel", "inbound", "used", "limit"},
	"issue_group_confirm":              {"name", "customer_id", "plan", "quota", "days", "devices", "group", "amount"},
	"issue_confirm":                    {"name", "customer_id", "plan", "quota", "days", "devices", "panel", "inbound", "amount"},
	"admin_order_details":              {"order_id", "customer", "customer_id", "plan", "quota", "amount", "status", "operation"},
	"admin_order_reject_confirm":       {"order_id"},
	"admin_order_panel_inbound":        {"panel", "inbound", "inbound_id"},
	"admin_order_target_confirm":       {"order_id", "panel", "inbound"},
	"admin_broadcast_status_row":       {"id", "status", "sent", "total", "failed", "pending"},
	"customer_key_row":                 {"plan", "key_id", "customer", "panel", "used", "quota", "days", "expiry", "subscription", "config"},
	"customer_plan_confirm":            {"name", "quota", "days", "amount", "devices"},
	"customer_renewal_success":         {"renewal_id"},
	"customer_access_paused":           {"until"},
	"customer_gate_paused":             {"until"},
	"customer_plan_row":                {"name", "quota", "days", "amount", "devices"},
	"wallet_ledger_row":                {"action", "amount", "note"},
	"admin_order_row":                  {"order_id", "customer", "amount", "status"},
	"customer_renewal_plan_button":     {"plan", "quota", "days", "amount"},
	"customer_target_button":           {"panel", "inbound", "inbound_id"},
	"admin_target_button":              {"panel", "inbound", "count"},
	"customer_keys_list":               {"entries"},
	"customer_renewal_key_row":         {"plan", "key_id"},
	"customer_renewal_key_prompt":      {"entries"},
	"admin_topup_notice":               {"topup_id", "customer_id", "amount", "account"},
	"payment_qr_caption":               {"account_name"},
	"admin_renewal_notice":             {"renewal_id", "customer_id", "kind", "key_id"},
	"admin_order_notice":               {"order_id", "customer_id", "panel", "inbound_id"},
	"customer_order_plan_summary":      {"name", "quota", "days", "devices"},
	"payment_account_details_prompt":   {"account_name", "account_number", "instructions", "minimum"},
	"automation_suspended":             {"reason"},

	"automation_renewal_success":  {"renewal_id"},
	"automation_renewal_failed":   {"reason"},
	"automation_action_required":  {"reason"},
	"automation_help":             {"renewal_command"},
	"automation_customer_summary": {"kind", "plan", "group", "price", "frequency", "trigger", "data_policy", "time_policy", "spending_limit", "max_executions"},
	"automation_customer_created": {"mandate_id", "state"},
	"automation_customer_row":     {"kind", "plan_id", "price", "state", "next", "frequency", "trigger", "spending_limit", "max_executions", "terms"},
	"automation_customer_list":    {"entries"},
	"automation_customer_empty":   {"help"},
	"automation_history_empty":    {},
	"automation_history_header":   {"entries"},
	"automation_history_row":      {"kind", "state", "amount", "order_id", "renewal_id", "time"},
	"automation_frequency_days":   {"days"},
	"automation_trigger_expiry":   {"value"},
	"automation_trigger_quota":    {"value"},
	"automation_trigger_either":   {"value"},

	"automation_revoke_button":  {},
	"automation_confirm_button": {},
	"automation_terms_changed":  {},
}

func (b goTelegramBot) template(ctx context.Context, key, fallback string, values map[string]string) string {
	var body string
	if err := b.shop.QueryRowContext(ctx, "SELECT body FROM bot_message_templates WHERE template_key=?", key).Scan(&body); err != nil {
		body = fallback
	}
	return renderTelegramTemplate(key, body, fallback, values)
}

func customerValue(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func customerUsageText(ctx context.Context, b goTelegramBot, value string) string {
	switch value {
	case "Unavailable":
		return b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
	case "Unlimited":
		return b.template(ctx, "customer_value_unlimited", "အကန့်အသတ်မရှိ", nil)
	default:
		return value
	}
}

func telegramMediaLabel(ctx context.Context, b goTelegramBot, kind string) string {
	key := map[string]string{"text": "telegram_media_text", "photo": "telegram_media_photo", "document": "telegram_media_document", "video": "telegram_media_video", "voice": "telegram_media_voice"}[kind]
	if key == "" {
		key = "telegram_media_unknown"
	}
	return b.template(ctx, key, "မသတ်မှတ်ထားပါ", nil)
}

func maintenanceStateLabel(ctx context.Context, b goTelegramBot, state string) string {
	key := "maintenance_state_enabled"
	if state == "off" {
		key = "maintenance_state_disabled"
	}
	return b.template(ctx, key, "ပြုပြင်ထိန်းသိမ်းမှု", nil)
}

func (b goTelegramBot) orderStatusLabel(ctx context.Context, status string) string {
	key := map[string]string{
		"awaiting_admin": "order_status_pending", "pending": "order_status_pending",
		"provisioning": "order_status_provisioning", "reserved": "order_status_provisioning",
		"completed": "order_status_completed", "rejected": "order_status_rejected",
		"cancelled": "order_status_cancelled", "refunded": "order_status_refunded",
		"failed": "order_status_failed", "reconciliation_required": "order_status_review",
		"unknown": "order_status_review", "working": "order_status_provisioning",
	}[status]
	if key == "" {
		key = "order_status_unknown"
	}
	return b.template(ctx, key, "အခြေအနေ မရရှိပါ။", nil)
}

func (b goTelegramBot) operationStatusLabel(ctx context.Context, status string) string {
	key := map[string]string{"legacy": "operation_status_legacy", "reserved": "operation_status_reserved", "working": "operation_status_working", "unknown": "operation_status_unknown", "issued": "operation_status_issued", "failed": "operation_status_failed", "reconciliation_required": "operation_status_review"}[status]
	if key == "" {
		key = "operation_status_unknown"
	}
	return b.template(ctx, key, "လုပ်ဆောင်မှုအခြေအနေ မရရှိပါ။", nil)
}

func (b goTelegramBot) broadcastStatusLabel(ctx context.Context, status string) string {
	key := map[string]string{"queued": "broadcast_state_queued", "sending": "broadcast_state_sending", "completed": "broadcast_state_completed", "partial": "broadcast_state_partial", "cancelled": "broadcast_state_cancelled"}[status]
	if key == "" {
		key = "broadcast_state_unknown"
	}
	return b.template(ctx, key, "အခြေအနေ မရရှိပါ။", nil)
}

func renderTelegramTemplate(key, body, fallback string, values map[string]string) string {
	valid := true
	for _, match := range goTemplatePlaceholder.FindAllStringSubmatch(body, -1) {
		if _, ok := values[match[1]]; !ok {
			valid = false
			break
		}
	}
	for _, required := range goTemplateRequired[key] {
		if !strings.Contains(body, "{"+required+"}") {
			valid = false
			break
		}
	}
	literal := goTemplatePlaceholder.ReplaceAllString(body, "")
	if !valid || strings.ContainsAny(literal, "{}") || strings.Contains(body, "<") || strings.Contains(body, ">") || len([]rune(body)) > 4096 {
		body = fallback
	}
	return goTemplatePlaceholder.ReplaceAllStringFunc(body, func(field string) string {
		name := strings.TrimSuffix(strings.TrimPrefix(field, "{"), "}")
		return values[name]
	})
}

type goTelegramBot struct {
	quietRedeem      bool
	shop             *sql.DB
	admin            securityStore
	api              *telegramAPI
	panels           panelStore
	cache            *panelReadCache
	capacity         *capacityService
	now              func() time.Time
	miniAppURL       string
	reminderInterval time.Duration
	lowQuotaPercent  int
	reminderOffset   *int64
}

func newGoTelegramBot(shop *sql.DB, admin securityStore, panels panelStore, cache *panelReadCache, token string) goTelegramBot {
	offset := new(int64)
	return goTelegramBot{shop: shop, admin: admin, api: newTelegramAPI(token), panels: panels, cache: cache, now: time.Now, reminderOffset: offset}
}

func (b goTelegramBot) run(ctx context.Context) {
	(telegramBot{api: b.api, offset: b.readOffset, save: b.saveOffset, handle: b.handle}).run(ctx)
}

func (b goTelegramBot) runFinancialOutbox(ctx context.Context) {
	dispatch := &financialDispatcher{store: b.shop, send: b.sendFinancialNotice}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		_ = dispatch.drain(ctx, b.now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (b goTelegramBot) sendFinancialNotice(ctx context.Context, notice financialNotice) error {
	text := "ဘဏ္ဍာရေးလုပ်ဆောင်ချက်ကို လက်ခံရရှိပါသည်။"
	var markup *telegramMarkup
	switch notice.Kind {
	case "approved", "rejected":
		var amount int64
		_ = b.shop.QueryRowContext(ctx, "SELECT amount FROM topups WHERE id=(SELECT target_id FROM go_financial_actions WHERE id=?)", notice.ID).Scan(&amount)
		if notice.Kind == "approved" {
			var balance int64
			_ = b.shop.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=?", notice.Customer).Scan(&balance)
			text = b.template(ctx, "topup_approved", "ငွေဖြည့်အတည်ပြုပြီးပါပြီ။ +{amount}\nလက်ကျန် {balance}", map[string]string{"amount": moneyText(amount) + " MMK", "balance": moneyText(balance) + " MMK"})
		} else {
			text = b.template(ctx, "topup_rejected", "ငွေဖြည့် #{topup_id} ကို အတည်မပြုနိုင်ပါ။ Admin ကို ဆက်သွယ်ပါ။", map[string]string{"topup_id": strings.TrimPrefix(notice.ID, "topup:")})
		}
	case "wallet-adjusted":
		var delta, balance int64
		_ = b.shop.QueryRowContext(ctx, "SELECT amount_mmk FROM go_financial_actions WHERE id=?", notice.ID).Scan(&delta)
		_ = b.shop.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=?", notice.Customer).Scan(&balance)
		action := b.template(ctx, "wallet_action_credit", "ထည့်သွင်း", nil)
		if delta < 0 {
			action = b.template(ctx, "wallet_action_debit", "နှုတ်ယူ", nil)
		}
		text = b.template(ctx, "wallet_adjusted_receipt", "Wallet ကို Admin မှ {action} {amount} MMK ပြင်ဆင်ထားပါသည်။ လက်ကျန် {balance} MMK။", map[string]string{"action": action, "amount": moneyMagnitude(delta), "balance": moneyText(balance)})
	case "cancelled":
		text = b.template(ctx, "order_cancelled_receipt", "အော်ဒါကို မဆောင်ရွက်တော့ပါ။ Wallet သို့ ပြန်အမ်းငွေ ထည့်ပြီးပါပြီ။", nil)
	case "completed":
		var plan, quota, raw, customerName, panelName string
		var days int64
		if err := b.shop.QueryRowContext(ctx, `SELECT o.plan,coalesce(o.quota_gb,''),o.validity_days,o.client_info,coalesce(u.name,''),coalesce(p.name,'')
 FROM orders o LEFT JOIN users u ON u.id=o.user_id LEFT JOIN panels p ON p.id=o.panel_id
 WHERE o.id=(SELECT target_id FROM go_financial_actions WHERE id=?) AND o.user_id=?`, notice.ID, notice.Customer).Scan(&plan, &quota, &days, &raw, &customerName, &panelName); err != nil {
			return err
		}
		var key issuedClient
		if json.Unmarshal([]byte(raw), &key) != nil {
			return errors.New("provisioned key receipt is invalid")
		}
		expiry := b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		if key.ExpiryMS > 0 {
			expiry = time.UnixMilli(key.ExpiryMS).UTC().Format("2006-01-02 15:04 UTC")
		}
		if customerName == "" {
			customerName = b.template(ctx, "customer_name_unavailable", "မရရှိပါ", nil)
		}
		if panelName == "" {
			panelName = b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		}
		if quota == "" {
			quota = b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		}
		text = b.template(ctx, "go_key_delivery", "🎉 {plan_name} အတွက် Key ထုတ်ပေးပြီးပါပြီ။\n\n👤 Customer: {customer_name}\n📡 Panel: {panel_name}\n📊 Data quota: {quota} GB · {days} ရက်\n⏳ သက်တမ်းကုန်မည့်ရက်: {expiry}\nSubscription: {subscription}\nConfig Key: {config}", map[string]string{"plan_name": plan, "customer_name": customerName, "panel_name": panelName, "quota": quota, "days": strconv.FormatInt(days, 10), "expiry": expiry, "subscription": customerValue(key.SubscriptionURL, b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)), "config": customerValue(key.URI, b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil))})
		var group string
		var devices, amount int64
		if err := b.shop.QueryRowContext(ctx, "SELECT coalesce(g.display_name,''),coalesce(o.device_limit,0),o.amount FROM orders o LEFT JOIN server_groups g ON g.id=o.server_group_id WHERE o.id=(SELECT target_id FROM go_financial_actions WHERE id=?) AND o.user_id=? AND o.status='completed'", notice.ID, notice.Customer).Scan(&group, &devices, &amount); err != nil {
			return err
		}
		if group == "" {
			group = b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		}
		var orderID int64
		if err := b.shop.QueryRowContext(ctx, "SELECT target_id FROM go_financial_actions WHERE id=?", notice.ID).Scan(&orderID); err != nil {
			return err
		}
		modes, err := readUnlimitedTerms(ctx, b.shop, "orders", orderID)
		if err != nil {
			return err
		}
		quotaDisplay, daysDisplay := quota+" GB", strconv.FormatInt(days, 10)+" ရက်"
		if modes.UnlimitedData {
			quotaDisplay = b.template(ctx, "customer_value_unlimited", "အကန့်အသတ်မရှိ", nil)
		}
		if modes.UnlimitedValidity {
			daysDisplay = b.template(ctx, "customer_value_unlimited", "အကန့်အသတ်မရှိ", nil)
		}
		text += "\n\n" + b.template(ctx, "go_purchase_summary", "✅ ဝယ်ယူမှု အောင်မြင်ပါပြီ။\n🌐 {group}\n📦 {plan}\n📊 {quota}\n⏳ {days}\n📱 {devices} စက်\n💳 {amount} MMK", map[string]string{
			"group": group, "plan": plan, "quota": quotaDisplay, "days": daysDisplay, "devices": strconv.FormatInt(devices, 10), "amount": moneyText(amount),
		})
		var subscription string
		var panel, inbound int64
		if b.cache != nil && b.shop.QueryRowContext(ctx, "SELECT coalesce(panel_id,0),coalesce(inbound_id,0) FROM orders WHERE id=? AND user_id=? AND status='completed'", orderID, notice.Customer).Scan(&panel, &inbound) == nil {
			subscription = resolveXUISubscription(ctx, b.panels, b.cache, panel, inbound, key)
		}
		markup = &telegramMarkup{
			Copies: []telegramCopyButton{{b.template(ctx, "button_copy_key", "Copy key", nil), key.URI}, {b.template(ctx, "button_copy_sub", "Copy SUB", nil), subscription}},
			Inline: [][]telegramButton{{{b.template(ctx, "button_my_keys", "🔑 My Keys", nil), "keys"}, {b.template(ctx, "button_support", "💬 အကူအညီ", nil), "support"}}},
		}
	case "refunded":
		text = b.template(ctx, "order_refunded_receipt", "Provision မအောင်မြင်သဖြင့် ငွေကို Wallet သို့ ပြန်ထည့်ပေးပြီးပါပြီ။", nil)
	case "renewal-complete":
		var customerName, panelName, planName, targetJSON string
		var keyKind string
		var keyID int64
		if err := b.shop.QueryRowContext(ctx, `SELECT r.key_kind,r.key_id,r.plan_name,coalesce(u.name,''),coalesce(p.name,''),coalesce(r.target_json,'')
 FROM key_renewals r LEFT JOIN users u ON u.id=r.user_id LEFT JOIN panels p ON p.id=r.panel_id
		 WHERE r.id=(SELECT target_id FROM go_financial_actions WHERE id=?) AND r.user_id=?`, notice.ID, notice.Customer).Scan(&keyKind, &keyID, &planName, &customerName, &panelName, &targetJSON); err != nil {
			return err
		}
		var infoRaw string
		sourceTable := "orders"
		if keyKind == "f" {
			sourceTable = "free_keys"
		}
		if keyKind != "o" && keyKind != "f" {
			return errInvalid
		}
		query := fmt.Sprintf("SELECT client_info FROM %s WHERE id=? AND user_id=?", sourceTable)
		if err := b.shop.QueryRowContext(ctx, query, keyID, notice.Customer).Scan(&infoRaw); err != nil {
			return err
		}
		var key issuedClient
		if json.Unmarshal([]byte(infoRaw), &key) != nil {
			return errors.New("renewed key receipt is invalid")
		}
		var decision renewalDecision
		if json.Unmarshal([]byte(targetJSON), &decision) != nil {
			return errors.New("renewal receipt evidence is invalid")
		}
		if customerName == "" {
			customerName = b.template(ctx, "customer_name_unavailable", "မရရှိပါ", nil)
		}
		if panelName == "" {
			panelName = b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		}
		expiry := b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		if decision.Target.Expiry > 0 {
			expiry = time.UnixMilli(decision.Target.Expiry).UTC().Format("2006-01-02 15:04 UTC")
		}
		quota := fmt.Sprintf("%.2f GB", float64(decision.Target.Quota)/(1024*1024*1024))
		text = b.template(ctx, "go_renewal_receipt", "Key သက်တမ်းတိုးပြီးပါပြီ။ {plan} အစီအစဉ်အတွက် မူလ Key ကို ဆက်သုံးနိုင်ပါသည်။\nRenewal #{renewal_id}\n\n👤 Customer: {customer}\n📡 Panel: {panel}\n📊 Data quota: {quota}\n⏳ သက်တမ်းကုန်မည့်ရက်: {expiry}\nSubscription: {subscription}\nConfig Key: {config}", map[string]string{"plan": planName, "renewal_id": strings.TrimPrefix(notice.ID, "renewal-result:"), "customer": customerName, "panel": panelName, "quota": quota, "expiry": expiry, "subscription": customerValue(key.SubscriptionURL, b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)), "config": customerValue(key.URI, b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil))})
	case "renewal-refunded":
		text = b.template(ctx, "renewal_refunded_receipt", "Key သက်တမ်းတိုးမှု မအောင်မြင်သဖြင့် ငွေကို Wallet သို့ ပြန်အမ်းပေးပြီးပါပြီ။", nil)
	}
	return b.api.sendText(ctx, notice.Customer, text, markup)
}
func (b goTelegramBot) readOffset(ctx context.Context) (int64, error) {
	var offset int64
	err := b.shop.QueryRowContext(ctx, "SELECT update_offset FROM go_telegram_runtime WHERE id=1").Scan(&offset)
	return offset, err
}
func (b goTelegramBot) saveOffset(ctx context.Context, offset int64) error {
	if offset < 0 {
		return errInvalid
	}
	_, err := b.shop.ExecContext(ctx, "UPDATE go_telegram_runtime SET update_offset=? WHERE id=1 AND update_offset<=?", offset, offset)
	return err
}

func (b goTelegramBot) handle(ctx context.Context, update telegramUpdate) error {
	if update.Message != nil {
		return b.handleMessage(ctx, update.ID, *update.Message)
	}
	if update.Callback != nil {
		return b.handleCallback(ctx, update.ID, *update.Callback)
	}
	return nil
}
func tgName(u telegramUser) string {
	name := strings.TrimSpace(strings.Join([]string{u.FirstName, u.LastName}, " "))
	if name == "" {
		name = u.Username
	}
	if name == "" {
		name = fmt.Sprintf("TG-%d", u.ID)
	}
	if runes := []rune(name); len(runes) > 200 {
		name = string(runes[:200])
	}
	return name
}
func (b goTelegramBot) touch(ctx context.Context, u telegramUser) error {
	if u.ID <= 0 {
		return errInvalid
	}
	_, err := b.shop.ExecContext(ctx, `INSERT INTO users(id,name,created,username,first_name,last_name)
 VALUES(?,?,?,NULLIF(?,''),NULLIF(?,''),NULLIF(?,'')) ON CONFLICT(id) DO UPDATE SET
 name=excluded.name,username=coalesce(excluded.username,users.username),first_name=coalesce(excluded.first_name,users.first_name),last_name=coalesce(excluded.last_name,users.last_name)`,
		u.ID, tgName(u), b.now().UTC().Format(time.RFC3339Nano), u.Username, u.FirstName, u.LastName)
	return err
}

func (b goTelegramBot) customerGate(ctx context.Context, chat, user int64, countMessage bool) (bool, error) {
	if b.admin.db == nil {
		return false, nil
	}
	if _, err := b.admin.telegramActor(ctx, user); err == nil {
		return false, nil
	}
	var maintenance string
	err := b.shop.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='maintenance_mode'").Scan(&maintenance)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return true, err
	}
	var blockedUntil sql.NullString
	if err := b.shop.QueryRowContext(ctx, "SELECT blocked_until FROM users WHERE id=?", user).Scan(&blockedUntil); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return true, err
	}
	now := b.now().UTC()
	reason := ""
	if maintenance == "1" {
		reason = b.template(ctx, "customer_gate_maintenance", "ဝန်ဆောင်မှု ပြုပြင်ထိန်းသိမ်းနေပါသည်။ ခဏအကြာ ပြန်ကြိုးစားပါ။", nil)
	}
	if blockedUntil.Valid && blockedUntil.String != "" {
		until, parseErr := time.Parse(time.RFC3339Nano, blockedUntil.String)
		if parseErr == nil && until.After(now) {
			reason = b.template(ctx, "customer_gate_paused", "သင့်အကောင့်ကို ခေတ္တရပ်ထားသည်။ ပြန်ဖွင့်မည့်အချိန်: {until}", map[string]string{"until": until.UTC().Format("2006-01-02 15:04 UTC")})
		} else {
			_, _ = b.shop.ExecContext(ctx, "UPDATE users SET blocked_until=NULL WHERE id=?", user)
		}
	}
	if reason != "" {
		return true, b.sendGateNotice(ctx, chat, user, reason, now)
	}
	if !countMessage {
		return false, nil
	}
	customerGateMu.Lock()
	window := customerMessageWindows[user]
	kept := window[:0]
	for _, stamp := range window {
		if now.Sub(stamp) <= 15*time.Second {
			kept = append(kept, stamp)
		}
	}
	kept = append(kept, now)
	if len(kept) >= 9 {
		customerMessageWindows[user] = nil
		customerGateMu.Unlock()
		until := now.Add(time.Minute)
		if _, err := b.shop.ExecContext(ctx, "UPDATE users SET blocked_until=? WHERE id=?", until.Format(time.RFC3339), user); err != nil {
			return true, err
		}
		reason := b.template(ctx, "customer_gate_rate_limited", "မက်ဆေ့ချ်များလွန်းသဖြင့် ၁ မိနစ် ခေတ္တရပ်ထားပါသည်။", nil)
		_ = b.notifyAdmins(ctx, "customers", b.template(ctx, "customer_spam_admin_notice", "Customer {customer_id} အကောင့်ကို မက်ဆေ့ချ်များလွန်းသဖြင့် ခေတ္တရပ်ထားသည် · {until}", map[string]string{"customer_id": strconv.FormatInt(user, 10), "until": until.Format(time.RFC3339)}))
		return true, b.sendGateNotice(ctx, chat, user, reason, now)
	}
	customerMessageWindows[user] = kept
	if len(customerMessageWindows) > 10000 {
		for id, stamps := range customerMessageWindows {
			if len(stamps) == 0 || now.Sub(stamps[len(stamps)-1]) > 15*time.Second {
				delete(customerMessageWindows, id)
			}
		}
	}
	customerGateMu.Unlock()
	return false, nil
}

func (b goTelegramBot) sendGateNotice(ctx context.Context, chat, user int64, text string, now time.Time) error {
	customerGateMu.Lock()
	last := customerGateNotices[user]
	if now.Sub(last) < 30*time.Second {
		customerGateMu.Unlock()
		return nil
	}
	customerGateNotices[user] = now
	customerGateMu.Unlock()
	return b.api.sendText(ctx, chat, text, nil)
}
func (b goTelegramBot) keyboard(ctx context.Context, id int64) *telegramMarkup {
	rows := [][]telegramButton{
		{{b.template(ctx, "button_buy", "🛍 အစီအစဉ်များ", nil), "buy"}, {b.template(ctx, "button_balance", "💰 လက်ကျန်", nil), "balance"}},
		{{b.template(ctx, "button_topup", "💳 ငွေဖြည့်ရန်", nil), "topup"}, {b.template(ctx, "button_my_keys", "🔑 My Keys", nil), "keys"}},
		{{b.template(ctx, "button_order_history", "📜 မှတ်တမ်း", nil), "history"}, {b.template(ctx, "button_renew", "🔄 သက်တမ်းတိုး", nil), "renew"}},
		{{b.template(ctx, "button_support", "💬 အကူအညီ", nil), "support"}},
		{{b.template(ctx, "button_automation", "🤖 အလိုအလျောက်စီမံရန်", nil), "automation"}},
	}
	if actor, err := b.admin.telegramActor(ctx, id); err == nil && actor.allows("admin") {
		rows = append(rows, []telegramButton{{b.template(ctx, "button_admin", "⚙️ Admin", nil), "admin"}})
	}
	if b.miniAppURL != "" {
		rows = append([][]telegramButton{{{b.template(ctx, "button_open_shop", "🛍 Open Shop", nil), ""}}}, rows...)
	}
	markup := &telegramMarkup{Inline: rows}
	if b.miniAppURL != "" {
		markup.WebAppURL = b.miniAppURL
	}
	return markup
}

func (b goTelegramBot) handleMessage(ctx context.Context, updateID int64, m telegramMessage) error {
	if m.From == nil || m.Chat.Type != "private" || m.Chat.ID != m.From.ID {
		return nil
	}
	if _, adminErr := b.admin.telegramActor(ctx, m.From.ID); adminErr != nil {
		if err := b.touch(ctx, *m.From); err != nil {
			return err
		}
	}
	blocked, err := b.customerGate(ctx, m.Chat.ID, m.From.ID, true)
	if err != nil || blocked {
		return err
	}
	command := strings.TrimSpace(m.Text)
	if i := strings.IndexByte(command, ' '); i >= 0 {
		command = command[:i]
	}
	switch strings.ToLower(command) {
	case "/start", "/help", "":
		if m.Text != "" && command == "" {
			break
		}
		brand := "HCM Manager"
		_ = b.shop.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='branding.shop_name'").Scan(&brand)
		var balance int64
		_ = b.shop.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=?", m.From.ID).Scan(&balance)
		welcome := b.template(ctx, "welcome", "💎 {shop_name}\nမင်္ဂလာပါ {customer_name} 😊\nလက်ကျန်ငွေ: {balance}\nအောက်ပါမီနူးမှ ဝန်ဆောင်မှုကို ရွေးချယ်ပါ။", map[string]string{"shop_name": brand, "customer_name": tgName(*m.From), "balance": moneyText(balance) + " MMK"})
		welcome = strings.Replace(welcome, "LHA ONLINE SERVICE", "💎 "+brand, 1)
		return b.api.sendText(ctx, m.Chat.ID, welcome, b.keyboard(ctx, m.From.ID))
	case "/id":
		return b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "telegram_id", "သင့် Telegram ID: {customer_id}", map[string]string{"customer_id": strconv.FormatInt(m.From.ID, 10)}), nil)
	case "/buy", "/plans":
		return b.showPlans(ctx, m.Chat.ID)
	case "/balance":
		return b.showBalance(ctx, m.Chat.ID, m.From.ID)
	case "/keys", "/mykeys":
		return b.showKeys(ctx, m.Chat.ID, m.From.ID)
	case "/history":
		return b.showHistory(ctx, m.Chat.ID, m.From.ID)
	case "/topup":
		return b.showPayments(ctx, m.Chat.ID)
	case "/renew":
		return b.showRenewals(ctx, m.Chat.ID, m.From.ID)
	case "/automation":
		return b.showCustomerAutomation(ctx, m.Chat.ID, m.From.ID)
	case "/automation_history":
		return b.showCustomerAutomationHistory(ctx, m.Chat.ID, m.From.ID)
	case "/automation_renew":
		return b.beginAutomationRenewal(ctx, m.Chat.ID, m.From.ID, m.Text)
	case "/admin":
		return b.showAdmin(ctx, m.Chat.ID, m.From.ID)
	case "/wallet_adjust":
		return b.beginWalletAdjustment(ctx, m.Chat.ID, m.From.ID, m.Text)
	case "/issue":
		return b.beginManualIssue(ctx, m.Chat.ID, m.From.ID, m.Text)
	case "/redeem":
		return b.handleRedeemCommand(ctx, m.Chat.ID, m.From.ID, m.Text)
	case "/pause":
		return b.pauseCustomerTelegram(ctx, m.Chat.ID, m.From.ID, m.Text, false)
	case "/unpause":
		return b.pauseCustomerTelegram(ctx, m.Chat.ID, m.From.ID, m.Text, true)
	case "/reply":
		return b.replySupportCommand(ctx, m.Chat.ID, m.From.ID, updateID, m.Text)
	case "/cancel":
		if err := b.clearFlow(ctx, m.From.ID); err != nil {
			return err
		}
		return b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "telegram_flow_cancelled", "လုပ်ဆောင်နေသောအဆင့်ကို ပယ်ဖျက်လိုက်ပါပြီ။", nil), nil)
	case "/broadcast":
		return b.handleBroadcastCommand(ctx, m.Chat.ID, m.From.ID, updateID, m.Text)
	case "/broadcast_status":
		return b.showBroadcastStatus(ctx, m.Chat.ID, m.From.ID)
	case "/broadcast_cancel":
		fields := strings.Fields(m.Text)
		if len(fields) != 2 {
			return b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "broadcast_cancel_usage", "အသုံးပြုပုံ: /broadcast_cancel <broadcast_id>", nil), nil)
		}
		return b.requestBroadcastCancel(ctx, m.Chat.ID, m.From.ID, fields[1])
	case "/maintenance":
		return b.requestMaintenance(ctx, m.Chat.ID, m.From.ID, m.Text)
	}
	if consumed, err := b.handleCustomerFlow(ctx, updateID, m); consumed || err != nil {
		return err
	}
	if m.Text != "" || m.Caption != "" || len(m.Photo) > 0 || m.Document != nil || m.Video != nil || m.Voice != nil {
		if code := strings.ToUpper(strings.TrimSpace(m.Text)); len(code) == 15 && strings.HasPrefix(code, "FREE-") {
			return b.redeemCode(ctx, m.From.ID, code, false)
		}
		if err := b.recordSupport(ctx, updateID, m); err != nil {
			return err
		}
		key := "support_text_ack"
		if len(m.Photo) > 0 || m.Document != nil || m.Video != nil || m.Voice != nil {
			key = "support_media_ack"
		}
		return b.api.sendText(ctx, m.Chat.ID, b.template(ctx, key, "အကူအညီတောင်းဆိုမှု လက်ခံရရှိပါသည်။ Admin မှ ပြန်ကြားပါမည်။", nil), nil)
	}
	return nil
}

func (b goTelegramBot) pauseCustomerTelegram(ctx context.Context, chat, actor int64, raw string, resume bool) error {
	if _, err := b.admin.authorizeTelegram(ctx, actor, "customers"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	fields := strings.Fields(raw)
	if (!resume && len(fields) != 3) || (resume && len(fields) != 2) {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_pause_usage", "အသုံးပြုပုံ: /pause <customer_telegram_id> <10|60|360|1440> သို့မဟုတ် /unpause <customer_telegram_id>", nil), nil)
	}
	customer, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || customer < 1 {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_pause_id_invalid", "Telegram ID ကို အပေါင်းကိန်းအဖြစ် ထည့်ပါ။", nil), nil)
	}
	var until string
	if resume {
		until = ""
	} else {
		minutes, err := strconv.Atoi(fields[2])
		if err != nil || (minutes != 10 && minutes != 60 && minutes != 360 && minutes != 1440) {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_pause_duration_invalid", "ခွင့်ပြုထားသောကြာချိန်မှာ 10၊ 60၊ 360 သို့မဟုတ် 1440 မိနစ်ဖြစ်သည်။", nil), nil)
		}
		until = b.now().Add(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339)
	}
	var notice string
	if resume {
		notice = b.template(ctx, "customer_access_resumed", "သင့်အကောင့်ကို ပြန်ဖွင့်ပေးလိုက်ပါပြီ။", nil)
	} else {
		notice = b.template(ctx, "customer_access_paused", "သင့်အကောင့်ကို ခေတ္တရပ်ထားပါသည်။ ပြန်ဖွင့်မည့်အချိန်: {until}", map[string]string{"until": until})
	}
	stamp := b.now().UTC().Format(time.RFC3339Nano)
	id := fmt.Sprintf("tg-pause:%d:%s", customer, hashText(stamp + notice)[:20])
	err = financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := b.admin.authorizeTelegram(ctx, actor, "customers"); err != nil {
			return errInvalid
		}
		if resume {
			if _, err := c.ExecContext(ctx, "UPDATE users SET blocked_until=NULL WHERE id=?", customer); err != nil {
				return err
			}
		} else {
			if _, err := c.ExecContext(ctx, `INSERT INTO users(id,name,created,blocked_until) VALUES(?,'Customer',?,?)
 ON CONFLICT(id) DO UPDATE SET blocked_until=excluded.blocked_until`, customer, stamp, until); err != nil {
				return err
			}
		}
		_, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at) VALUES(?,?, 'telegram_customer:account', ?,?,'')`, id, customer, notice, stamp)
		return err
	})
	if err != nil {
		return err
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "customer_access_saved", "Customer access ကို သိမ်းပြီး Telegram အသိပေးစာ ပို့ရန် စီစဉ်ထားပါသည်။", nil), nil)
}

func (b goTelegramBot) beginWalletAdjustment(ctx context.Context, chat, adminID int64, raw string) error {
	if _, err := b.admin.authorizeTelegram(ctx, adminID, "wallet"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_permission_missing", "Wallet ပြင်ဆင်ခွင့် မရှိပါ။", nil), nil)
	}
	fields := strings.Fields(raw)
	if len(fields) < 4 {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_usage", "အသုံးပြုပုံ: /wallet_adjust [customer Telegram ID] [MMK ပမာဏ +/-] [အကြောင်းရင်း]", nil), nil)
	}
	customer, e1 := strconv.ParseInt(fields[1], 10, 64)
	delta, e2 := strconv.ParseInt(fields[2], 10, 64)
	reason := strings.Join(fields[3:], " ")
	if e1 != nil || e2 != nil || customer <= 0 || delta == 0 || delta == math.MinInt64 || len(reason) > 512 {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_input_invalid", "Customer၊ ကိန်းပြည့် MMK ပမာဏ သို့မဟုတ် အကြောင်းရင်းကို စစ်ဆေးပါ။", nil), nil)
	}
	var balance int64
	if err := b.shop.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=?", customer).Scan(&balance); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_customer_missing", "ဖောက်သည်အကောင့် မတွေ့ပါ။ ဂဏန်း Telegram ID ရှိသူကိုသာ ပြင်ဆင်နိုင်ပါသည်။", nil), nil)
	}
	if delta < 0 && balance < -delta || delta > 0 && balance > math.MaxInt64-delta {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_balance_invalid", "ဤအပြောင်းအလဲကြောင့် Wallet လက်ကျန် မမှန်ကန်နိုင်ပါ။", nil), nil)
	}
	nonce, err := operationUUID()
	if err != nil {
		return err
	}
	nonce = hashText(nonce)[:16]
	flow := telegramTopupFlow{Token: nonce, CustomerID: customer, Delta: delta, Reason: reason}
	if err := b.saveFlow(ctx, adminID, "wallet-adjust-confirm", flow); err != nil {
		return err
	}
	verb := "ထည့်သွင်း"
	if delta < 0 {
		verb = "နှုတ်ယူ"
	}
	preview := b.template(ctx, "wallet_adjustment_preview", "Wallet {action} ကြိုတင်ကြည့်ရန်\nဖောက်သည်: {customer_id}\nပမာဏ: {amount} MMK\nအကြောင်းရင်း: {reason}\nလက်ကျန်: {before} → {after} MMK\nအတည်ပြုပါ။", map[string]string{"action": verb, "customer_id": strconv.FormatInt(customer, 10), "amount": moneyMagnitude(delta), "reason": reason, "before": moneyText(balance), "after": moneyText(balance + delta)})
	label := b.template(ctx, "button_confirm_adjustment", "Wallet ပြင်ဆင်မှုကို အတည်ပြုရန်", nil)
	return b.api.sendText(ctx, chat, preview, &telegramMarkup{Inline: [][]telegramButton{{{label, "admin-wallet-confirm:" + nonce}}}})
}

func (b goTelegramBot) confirmWalletAdjustment(ctx context.Context, chat, adminID int64, nonce string) error {
	if _, err := b.admin.authorizeTelegram(ctx, adminID, "wallet"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_permission_missing", "Wallet ပြင်ဆင်ခွင့် မရှိပါ။", nil), nil)
	}
	var flowName, raw string
	if err := b.shop.QueryRowContext(ctx, "SELECT flow,payload_json FROM go_telegram_flows WHERE telegram_id=?", adminID).Scan(&flowName, &raw); err != nil || flowName != "wallet-adjust-confirm" {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_preview_expired", "Wallet ပြင်ဆင်မှု preview သက်တမ်းကုန်ပါပြီ။ အသစ်ပြန်စပါ။", nil), nil)
	}
	var flow telegramTopupFlow
	if json.Unmarshal([]byte(raw), &flow) != nil || flow.Token != nonce || flow.CustomerID <= 0 || flow.Delta == 0 || flow.Reason == "" {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_preview_invalid", "Wallet ပြင်ဆင်မှု preview မမှန်ပါ။", nil), nil)
	}
	store := financeStore{shop: b.shop, security: b.admin, capacity: b.capacity}
	if err := store.adjustWallet(ctx, "", nonce, flow.CustomerID, flow.Delta, flow.Reason, b.now(), adminID); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "wallet_adjustment_failed", "Wallet ကို မပြင်ဆင်နိုင်ပါ။ လက်ကျန်ကိုစစ်ပြီး preview အသစ်ပြန်လုပ်ပါ။", nil), nil)
	}
	_ = b.clearFlow(ctx, adminID)
	return b.api.sendText(ctx, chat, b.template(ctx, "wallet_adjustment_saved", "Wallet ပြင်ဆင်မှုနှင့် စာရင်းမှတ်တမ်းကို သိမ်းပြီးပါပြီ။ Customer သို့ အသိပေးစာ ပို့ရန်စီစဉ်ထားပါသည်။", nil), nil)
}

func (b goTelegramBot) beginManualIssue(ctx context.Context, chat, adminID int64, raw string) error {
	if _, err := b.admin.authorizeTelegram(ctx, adminID, "keys"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_permission_missing", "Key ထုတ်ပေးခွင့် မရှိပါ။", nil), nil)
	}
	fields := strings.Fields(raw)
	if len(fields) < 4 {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_usage", "အသုံးပြုပုံ: /issue [telegram_id] [plan_id] [free|wallet] [customer name] သို့မဟုတ် custom quota/day/device/price ဖြည့်ပါ။", nil), nil)
	}
	customerID, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || customerID <= 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_id_invalid", "ကိန်းဂဏန်း Telegram ID ထည့်ပါ။", nil), nil)
	}
	var storedName, username string
	_ = b.shop.QueryRowContext(ctx, "SELECT coalesce(name,''),coalesce(username,'') FROM users WHERE id=?", customerID).Scan(&storedName, &username)
	var quote manualIssueQuote
	quote.UserID = customerID
	if fields[2] == "custom" {
		if len(fields) < 9 {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_custom_invalid", "Custom issuance အတွက် quota, days, devices, price, charge mode နှင့် customer name လိုအပ်ပါသည်။", nil), nil)
		}
		quote.QuotaGB = fields[3]
		quote.Days, err = strconv.ParseInt(fields[4], 10, 64)
		if err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_days_invalid", "သက်တမ်းရက်သည် အပေါင်းကိန်းပြည့် ဖြစ်ရပါမည်။", nil), nil)
		}
		quote.Devices, err = strconv.ParseInt(fields[5], 10, 64)
		if err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_devices_invalid", "စက်အရေအတွက် ကန့်သတ်ချက်သည် အပေါင်းကိန်းပြည့် ဖြစ်ရပါမည်။", nil), nil)
		}
		quote.Price, err = strconv.ParseInt(fields[6], 10, 64)
		if err != nil || quote.Price < 0 {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_price_invalid", "စျေးနှုန်းသည် သုည သို့မဟုတ် အပေါင်းကိန်းပြည့် MMK ဖြစ်ရပါမည်။", nil), nil)
		}
		quote.Plan = "Custom"
		quote.Name = strings.Join(fields[8:], " ")
		quote.Username = username
		quote.PlanID = 0
		quote.Amount = 0
		if fields[7] == "wallet" {
			quote.Amount = quote.Price
		} else if fields[7] != "free" {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_charge_invalid", "Charge mode ကို free သို့မဟုတ် wallet ရွေးပါ။", nil), nil)
		}
	} else {
		planID, parseErr := strconv.ParseInt(fields[2], 10, 64)
		if parseErr != nil || planID <= 0 || (fields[3] != "free" && fields[3] != "wallet") {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_plan_invalid", "Plan ID တရားဝင်ဖြစ်ပြီး charge mode ကို free သို့မဟုတ် wallet ရွေးပါ။", nil), nil)
		}
		if err := b.shop.QueryRowContext(ctx, "SELECT name,quota_gb,validity_days,price_mmk,device_limit FROM shop_plans WHERE id=? AND active=1", planID).Scan(&quote.Plan, &quote.QuotaGB, &quote.Days, &quote.Price, &quote.Devices); err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_plan_inactive", "ရွေးထားသော Plan မဖွင့်ထားပါ။", nil), nil)
		}
		quote.PlanID = planID
		quote.Amount = 0
		if fields[3] == "wallet" {
			quote.Amount = quote.Price
		}
		quote.Name = storedName
		quote.Username = username
		if len(fields) > 4 {
			quote.Name = strings.Join(fields[4:], " ")
		}
	}
	if strings.TrimSpace(quote.Name) == "" {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_customer_missing", "ဤ Telegram ID အတွက် Customer မှတ်တမ်းမရှိပါ။ Target ရွေးမီ အမည်ကို command ထဲထည့်ပါ။", nil), nil)
	}
	nonce, err := operationUUID()
	if err != nil {
		return err
	}
	nonce = hashText(nonce)[:16]
	quote.Nonce = nonce
	flow := telegramTopupFlow{Token: nonce, CustomerID: customerID, PlanID: quote.PlanID, Days: quote.Days, Devices: quote.Devices, Price: quote.Price, Amount: quote.Amount, Name: quote.Name, Username: quote.Username, PlanName: quote.Plan, QuotaGB: quote.QuotaGB}
	if err := b.saveFlow(ctx, adminID, "issue-target", flow); err != nil {
		return err
	}
	buttons := [][]telegramButton{}
	if b.capacity != nil {
		rows, err := b.shop.QueryContext(ctx, "SELECT id,display_name FROM server_groups WHERE status='active' ORDER BY priority,stable_id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			buttons = append(buttons, []telegramButton{{trimButton(name), fmt.Sprintf("admin-issue-group:%s:%d", nonce, id)}})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(buttons) == 0 {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_groups_empty", "လက်ရှိ ရွေးချယ်နိုင်သော Server Group မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_group_prompt", "Key ထုတ်ပေးရန် Server Group ကို ရွေးပါ။", nil), &telegramMarkup{Inline: buttons})
	}
	targets, err := b.eligibleTargets(ctx)
	if err != nil || len(targets) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_target_missing", "အသုံးပြုနိုင်သော Panel/Inbound မရှိပါ။ ငွေမဖြတ်ထားပါ။", nil), nil)
	}
	for _, target := range targets {
		count := b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		if target.clientCount != nil {
			count = strconv.Itoa(*target.clientCount)
		}
		label := b.template(ctx, "admin_target_button", "{panel} · {inbound} · ရှိပြီးသော Key {count}", map[string]string{"panel": trimButton(target.panelName), "inbound": trimButton(target.inboundName), "count": count})
		buttons = append(buttons, []telegramButton{{label, fmt.Sprintf("admin-issue-target:%s:%d:%d", nonce, target.panelID, target.inboundID)}})
	}
	preview := b.template(ctx, "issue_preview", "Key ထုတ်ပေးမှု ကြိုတင်ကြည့်ရန်\nCustomer: {name} · {customer_id}\nPlan: {plan} · {quota} GB · {days} ရက် · {devices} စက်\nကျသင့်ငွေ: {amount} MMK\nPanel နှင့် Inbound ရွေးပါ။", map[string]string{"name": quote.Name, "customer_id": strconv.FormatInt(customerID, 10), "plan": quote.Plan, "quota": quote.QuotaGB, "days": strconv.FormatInt(quote.Days, 10), "devices": strconv.FormatInt(quote.Devices, 10), "amount": moneyText(quote.Amount)})
	if quote.PlanID > 0 {
		if m, e := readUnlimitedTerms(ctx, b.shop, "shop_plans", quote.PlanID); e == nil && (m.UnlimitedData || m.UnlimitedValidity) {
			preview = fmt.Sprintf("%s · %d\n%s\n%s", quote.Name, customerID, b.unlimitedPlanText(quote.Plan, quote.QuotaGB, quote.Days, quote.Amount, quote.Devices, m), "Panel နှင့် Inbound ရွေးပါ။")
		}
	}
	return b.api.sendText(ctx, chat, preview, &telegramMarkup{Inline: buttons})
}

func (b goTelegramBot) prepareManualIssue(ctx context.Context, chat, adminID int64, nonce string, panelID, inboundID int64, groups ...int64) error {
	if _, err := b.admin.authorizeTelegram(ctx, adminID, "keys"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_permission_missing", "Key ထုတ်ပေးခွင့် မရှိပါ။", nil), nil)
	}
	var flowName, raw string
	if err := b.shop.QueryRowContext(ctx, "SELECT flow,payload_json FROM go_telegram_flows WHERE telegram_id=?", adminID).Scan(&flowName, &raw); err != nil || flowName != "issue-target" {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_preview_expired", "Key ထုတ်ပေးမှု preview သက်တမ်းကုန်ပါပြီ။ ပြန်စပါ။", nil), nil)
	}
	var flow telegramTopupFlow
	if json.Unmarshal([]byte(raw), &flow) != nil || flow.Token != nonce {
		return errInvalid
	}
	var selected *tgTarget
	var groupID int64
	var groupName string
	if len(groups) == 1 && b.capacity != nil && groups[0] > 0 {
		groupID = groups[0]
		if err := b.shop.QueryRowContext(ctx, "SELECT display_name FROM server_groups WHERE id=? AND status='active'", groupID).Scan(&groupName); err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_groups_empty", "လက်ရှိ ရွေးချယ်နိုင်သော Server Group မရှိပါ။", nil), nil)
		}
	} else {
		targets, err := b.eligibleTargets(ctx)
		if err != nil {
			return err
		}

		for i := range targets {
			if targets[i].panelID == panelID && targets[i].inboundID == inboundID {
				selected = &targets[i]
				break
			}
		}
		if selected == nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_target_stale", "ရွေးထားသော Panel သို့မဟုတ် Inbound မရရှိနိုင်တော့ပါ။", nil), nil)
		}
	}
	quote := manualIssueQuote{Nonce: nonce, UserID: flow.CustomerID, Name: flow.Name, Username: flow.Username, PlanID: flow.PlanID, Plan: flow.PlanName, QuotaGB: flow.QuotaGB, Days: flow.Days, Devices: flow.Devices, Price: flow.Price, Amount: flow.Amount, PanelID: panelID, Inbound: inboundID, GroupID: groupID}
	store := financeStore{shop: b.shop, security: b.admin, capacity: b.capacity}
	issueID, err := store.previewManualIssue(ctx, "", quote, b.now(), adminID)
	if err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_preview_failed", "Key ထုတ်ပေးမှု preview မဖန်တီးနိုင်ပါ။", nil), nil)
	}
	if flow.Amount > 0 {
		balance, err := walletBalance(ctx, b.shop, flow.CustomerID)
		if err != nil || balance < flow.Amount {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_insufficient_wallet", "Customer Wallet လက်ကျန်မလုံလောက်ပါ။ ငွေမဖြတ်ထားပါ။", nil), nil)
		}
	}
	flow.IssueID, flow.PanelID, flow.InboundID = issueID, panelID, inboundID
	if err := b.saveFlow(ctx, adminID, "issue-confirm", flow); err != nil {
		return err
	}
	var preview string
	if groupID > 0 {
		preview = b.template(ctx, "issue_group_confirm", "Key ထုတ်ပေးရန် အတည်ပြုပါ\nCustomer: {name} · {customer_id}\nPlan: {plan} · {quota} GB · {days} ရက် · {devices} စက်\nServer Group: {group}\nကျသင့်ငွေ: {amount} MMK\nFree အတွက် ငွေမဖြတ်ပါ။ အတည်ပြုပြီးမှ Wallet charge ကို reserve လုပ်ပါမည်။", map[string]string{"name": flow.Name, "customer_id": strconv.FormatInt(flow.CustomerID, 10), "plan": flow.PlanName, "quota": flow.QuotaGB, "days": strconv.FormatInt(flow.Days, 10), "devices": strconv.FormatInt(flow.Devices, 10), "group": groupName, "amount": moneyText(flow.Amount)})
	} else {
		preview = b.template(ctx, "issue_confirm", "Key ထုတ်ပေးရန် အတည်ပြုပါ\nCustomer: {name} · {customer_id}\nPlan: {plan} · {quota} GB · {days} ရက် · {devices} စက်\nPanel: {panel} · Inbound: {inbound}\nကျသင့်ငွေ: {amount} MMK\nFree အတွက် ငွေမဖြတ်ပါ။ အတည်ပြုပြီးမှ Wallet charge ကို reserve လုပ်ပါမည်။", map[string]string{"name": flow.Name, "customer_id": strconv.FormatInt(flow.CustomerID, 10), "plan": flow.PlanName, "quota": flow.QuotaGB, "days": strconv.FormatInt(flow.Days, 10), "devices": strconv.FormatInt(flow.Devices, 10), "panel": selected.panelName, "inbound": selected.inboundName, "amount": moneyText(flow.Amount)})
	}
	if flow.PlanID > 0 {
		if m, e := readUnlimitedTerms(ctx, b.shop, "shop_plans", flow.PlanID); e == nil && (m.UnlimitedData || m.UnlimitedValidity) {
			location := groupName
			if groupID == 0 {
				location = selected.panelName + " · " + selected.inboundName
			}
			preview = fmt.Sprintf("%s · %d\n%s\n%s", flow.Name, flow.CustomerID, b.unlimitedPlanText(flow.PlanName, flow.QuotaGB, flow.Days, flow.Amount, flow.Devices, m), location)
		}
	}
	label := b.template(ctx, "button_confirm_issue", "Key ထုတ်ပေးရန် အတည်ပြုရန်", nil)
	return b.api.sendText(ctx, chat, preview, &telegramMarkup{Inline: [][]telegramButton{{{label, fmt.Sprintf("admin-issue-confirm:%d", issueID)}}}})
}

func (b goTelegramBot) confirmManualIssue(ctx context.Context, chat, adminID, issueID int64, reconcile bool) error {
	actor, err := b.admin.authorizeTelegram(ctx, adminID, "keys")
	if err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_permission_missing", "Key ထုတ်ပေးခွင့် မရှိပါ။", nil), nil)
	}
	var orderID int64
	var status string
	if err := b.shop.QueryRowContext(ctx, "SELECT coalesce(order_id,0),status FROM manual_key_issues WHERE id=? AND actor_id=?", issueID, actor.ID).Scan(&orderID, &status); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_not_available", "ဤ Admin အကောင့်အတွက် Key ကိုယ်တိုင်ထုတ်ပေးခွင့် မရှိပါ။", nil), nil)
	}
	store := financeStore{shop: b.shop, security: b.admin, capacity: b.capacity}
	if !reconcile {
		_, orderID, _, err = store.reserveManualIssue(ctx, "", issueID, b.now(), adminID)
		if err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_reserve_failed", "Key ထုတ်ပေးမှုကို reserve မလုပ်နိုင်ပါ။ Key မထုတ်ပေးထားပါ။", nil), nil)
		}
	} else if orderID < 1 {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_reconcile_missing", "ဤ Key ထုတ်ပေးမှုအတွက် ပြန်လည်စစ်ဆေးရန် operation မရှိပါ။", nil), nil)
	}
	var panelID, inboundID int64
	_ = b.shop.QueryRowContext(ctx, "SELECT panel_id,inbound_id FROM go_provisioning_operations WHERE order_id=?", orderID).Scan(&panelID, &inboundID)
	if err := store.processProvision(ctx, "", orderID, panelID, inboundID, reconcile, xuiProvision{b.panels, b.cache}, b.now(), adminID); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_failed_safe", "Key ထုတ်ပေးမှုကို လုံခြုံစွာ မပြီးမြောက်ပါ။ Remote ရလဒ်မသေချာပါက ပြန်မကြိုးစားမီ စစ်ဆေးပါ။", nil), nil)
	}
	if err := store.syncManualIssue(ctx, orderID, b.now()); err != nil {
		return err
	}
	var operation string
	_ = b.shop.QueryRowContext(ctx, "SELECT state FROM go_provisioning_operations WHERE order_id=?", orderID).Scan(&operation)
	if operation == "unknown" {
		label := b.template(ctx, "button_reconcile_issue", "ရလဒ်ပြန်စစ်ရန်", nil)
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_remote_unknown", "Remote ရလဒ် မသေချာပါ။ Key ထပ်မဖန်တီးထားပါ။ ဤလုပ်ဆောင်မှုကို ပြန်လည်စစ်ဆေးပါ။", nil), &telegramMarkup{Inline: [][]telegramButton{{{label, fmt.Sprintf("admin-issue-reconcile:%d", issueID)}}}})
	}
	if operation == "completed" {
		var delivered sql.NullString
		_ = b.shop.QueryRowContext(ctx, `SELECT delivered_at FROM go_financial_notifications WHERE action_id=(SELECT 'finish:'||operation_id FROM go_provisioning_operations WHERE order_id=?)`, orderID).Scan(&delivered)
		if !delivered.Valid {
			return b.api.sendText(ctx, chat, b.template(ctx, "issue_delivery_pending", "Key ထုတ်ပေးပြီးပါပြီ · Telegram ပို့ရန် စောင့်နေပါသည်။ Customer က Bot တွင် Start နှိပ်ပြီးနောက် ပုဂ္ဂလိကစာ ပို့နိုင်ပါမည်။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "issue_delivery_sent", "Key ထုတ်ပေးပြီး Telegram သို့ ပို့ပြီးကြောင်း အတည်ပြုပြီးပါပြီ။", nil), nil)
	}
	_ = b.clearFlow(ctx, adminID)
	return b.api.sendText(ctx, chat, b.template(ctx, "issue_complete_unknown", "Key ထုတ်ပေးမှု ပြီးဆုံးပါပြီ။ နောက်ဆုံးအခြေအနေကို operation မှတ်တမ်းတွင် စစ်ပါ။", nil), nil)
}

func (b goTelegramBot) showPlans(ctx context.Context, chat int64) error {
	if b.capacity != nil {
		rows, err := b.shop.QueryContext(ctx, `SELECT id,display_name FROM server_groups WHERE status='active' ORDER BY priority,stable_id`)
		if err != nil {
			return errors.New("server group catalog unavailable")
		}
		defer rows.Close()
		buttons := [][]telegramButton{}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			buttons = append(buttons, []telegramButton{{trimButton(name), fmt.Sprintf("shop-group:%d", id)}})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(buttons) == 0 {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_groups_empty", "လက်ရှိ ရွေးချယ်နိုင်သော Server Group မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_group_prompt", "Server Group ကို ရွေးပါ။", nil), &telegramMarkup{Inline: buttons})
	}
	rows, err := b.shop.QueryContext(ctx, `SELECT id,name,quota_gb,validity_days,price_mmk,device_limit,unlimited_data,unlimited_validity FROM shop_plans WHERE active=1 ORDER BY id LIMIT 20`)
	if err != nil {
		return errors.New("plan catalog unavailable")
	}
	defer rows.Close()
	type planRow struct {
		id, days, price, devices int64
		name, quota              string
		unlimitedTerms
	}
	var plans []planRow
	for rows.Next() {
		var item planRow
		if err := rows.Scan(&item.id, &item.name, &item.quota, &item.days, &item.price, &item.devices, &item.UnlimitedData, &item.UnlimitedValidity); err != nil {
			return err
		}
		plans = append(plans, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	markup := &telegramMarkup{}
	lines := []string{}
	for _, item := range plans {
		if item.UnlimitedData || item.UnlimitedValidity {
			lines = append(lines, b.unlimitedPlanText(item.name, item.quota, item.days, item.price, item.devices, item.unlimitedTerms))
		} else {
			lines = append(lines, b.template(ctx, "customer_plan_row", "{name} · {quota} GB · {days} ရက် · {amount} MMK · စက် {devices} လုံး", map[string]string{"name": item.name, "quota": item.quota, "days": strconv.FormatInt(item.days, 10), "amount": moneyText(item.price), "devices": strconv.FormatInt(item.devices, 10)}))
		}
		markup.Inline = append(markup.Inline, []telegramButton{{b.template(ctx, "button_select", "ရွေးရန် · {name}", map[string]string{"name": trimButton(item.name)}), fmt.Sprintf("plan:%d", item.id)}})
	}
	if len(markup.Inline) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_plans_empty", "လက်ရှိတွင် အသုံးပြုနိုင်သော Plan မရှိပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "plans_list", "ရရှိနိုင်သော Plan များ\n\n{plans}", map[string]string{"plans": strings.Join(lines, "\n\n")}), markup)
}

func (b goTelegramBot) showGroupPlans(ctx context.Context, chat, group int64) error {
	rows, err := b.shop.QueryContext(ctx, `SELECT gp.id,gp.name,gp.quota_gb,gp.validity_days,gp.price_mmk,gp.device_limit,gp.unlimited_data,gp.unlimited_validity
		FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id
		WHERE gp.group_id=? AND gp.active=1 AND g.status='active' ORDER BY gp.code,gp.id LIMIT 50`, group)
	if err != nil {
		return errors.New("group plan catalog unavailable")
	}
	defer rows.Close()
	type planRow struct {
		id, days, price, devices int64
		name, quota              string
		unlimitedTerms
	}
	plans := []planRow{}
	for rows.Next() {
		var item planRow
		if err := rows.Scan(&item.id, &item.name, &item.quota, &item.days, &item.price, &item.devices, &item.UnlimitedData, &item.UnlimitedValidity); err != nil {
			return err
		}
		plans = append(plans, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	buttons, lines := [][]telegramButton{}, []string{}
	for _, item := range plans {
		values := map[string]string{"name": item.name, "quota": item.quota, "days": strconv.FormatInt(item.days, 10), "amount": moneyText(item.price), "devices": strconv.FormatInt(item.devices, 10)}
		if item.UnlimitedData || item.UnlimitedValidity {
			lines = append(lines, b.unlimitedPlanText(item.name, item.quota, item.days, item.price, item.devices, item.unlimitedTerms))
		} else {
			lines = append(lines, b.template(ctx, "customer_plan_row", "{name} · {quota} GB · {days} ရက် · {amount} MMK · စက် {devices} လုံး", values))
		}
		buttons = append(buttons, []telegramButton{{b.template(ctx, "button_select", "ရွေးရန် · {name}", map[string]string{"name": trimButton(item.name)}), fmt.Sprintf("group-plan:%d:%d", group, item.id)}})
	}
	if len(buttons) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_plans_empty", "လက်ရှိတွင် အသုံးပြုနိုင်သော Plan မရှိပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "plans_list", "ရရှိနိုင်သော Plan များ\n\n{plans}", map[string]string{"plans": strings.Join(lines, "\n\n")}), &telegramMarkup{Inline: buttons})
}
func (b goTelegramBot) showBalance(ctx context.Context, chat, user int64) error {
	var amount int64
	err := b.shop.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=?", user).Scan(&amount)
	if errors.Is(err, sql.ErrNoRows) {
		amount = 0
	} else if err != nil {
		return err
	}
	rows, err := b.shop.QueryContext(ctx, "SELECT delta,note FROM ledger WHERE user_id=? ORDER BY id DESC LIMIT 5", user)
	if err != nil {
		return err
	}
	defer rows.Close()
	type ledgerRow struct {
		delta int64
		note  string
	}
	var ledgerRows []ledgerRow
	for rows.Next() {
		var item ledgerRow
		if err := rows.Scan(&item.delta, &item.note); err != nil {
			return err
		}
		ledgerRows = append(ledgerRows, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	details := []string{}
	for _, item := range ledgerRows {
		action := b.template(ctx, "wallet_action_debit", "နှုတ်ယူ", nil)
		if item.delta > 0 {
			action = b.template(ctx, "wallet_action_credit", "ထည့်သွင်း", nil)
		}
		details = append(details, b.template(ctx, "wallet_ledger_row", "{action} · {amount} MMK · {note}", map[string]string{"action": action, "amount": moneyMagnitude(item.delta), "note": item.note}))
	}
	history := b.template(ctx, "wallet_history_empty", "မှတ်တမ်းမရှိသေးပါ။", nil)
	if len(details) > 0 {
		history = strings.Join(details, "\n")
	}
	text := b.template(ctx, "wallet_balance", "Wallet လက်ကျန်: {balance} MMK\n\n{details}", map[string]string{"balance": moneyText(amount) + " MMK", "details": history})
	return b.api.sendText(ctx, chat, text, nil)
}
func (b goTelegramBot) showKeys(ctx context.Context, chat, user int64) error {
	rows, err := b.shop.QueryContext(ctx, `SELECT 'order',o.id,o.plan,o.client_info,coalesce(u.name,''),coalesce(p.name,''),coalesce(o.quota_gb,''),o.validity_days,o.panel_id,coalesce(o.inbound_id,0)
 FROM orders o LEFT JOIN users u ON u.id=o.user_id LEFT JOIN panels p ON p.id=o.panel_id WHERE o.user_id=? AND o.status='completed' AND o.deleted_at IS NULL AND o.client_info IS NOT NULL
 UNION ALL SELECT 'free',f.id,f.plan,f.client_info,coalesce(u.name,''),coalesce(p.name,''),'',coalesce(f.duration_days,0),f.panel_id,coalesce(f.inbound_id,0)
 FROM free_keys f LEFT JOIN users u ON u.id=f.user_id LEFT JOIN panels p ON p.id=f.panel_id WHERE f.user_id=? AND f.deleted_at IS NULL AND f.client_info IS NOT NULL ORDER BY 2 DESC LIMIT 20`, user, user)
	if err != nil {
		return errors.New("customer keys unavailable")
	}
	defer rows.Close()
	type storedKey struct {
		kind, plan, raw, customerName, panelName, storedQuota string
		id, storedDays, panelID, inboundID                    int64
	}
	var stored []storedKey
	for rows.Next() {
		var item storedKey
		if err := rows.Scan(&item.kind, &item.id, &item.plan, &item.raw, &item.customerName, &item.panelName, &item.storedQuota, &item.storedDays, &item.panelID, &item.inboundID); err != nil {
			return err
		}
		stored = append(stored, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var lines []string
	for _, item := range stored {
		plan, raw := item.plan, item.raw
		customerName, panelName, id := item.customerName, item.panelName, item.id
		panelID, inboundID := item.panelID, item.inboundID
		var info issuedClient
		if json.Unmarshal([]byte(raw), &info) != nil {
			continue
		}
		if customerName == "" {
			customerName = b.template(ctx, "customer_name_unavailable", "မရရှိပါ", nil)
		}
		if panelName == "" {
			panelName = b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		}
		unavailable := b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
		quota, expiry, remainingDays := unavailable, unavailable, unavailable
		usage := unavailable
		if panelID > 0 && inboundID > 0 {
			if current, ok := b.currentKeyUsage(ctx, panelID, inboundID, info); ok {
				quota, expiry = customerUsageText(ctx, b, current.Quota), customerUsageText(ctx, b, current.Expiry)
				remainingDays = customerUsageText(ctx, b, current.Days)
				usage = customerUsageText(ctx, b, current.Usage)
			}
		}
		subscription, config := unavailable, unavailable
		if info.SubscriptionURL != "" {
			subscription = info.SubscriptionURL
		}
		if info.URI != "" {
			config = info.URI
		}
		entry := b.template(ctx, "customer_key_row", "{plan} · #{key_id}\n👤 Customer: {customer}\n📡 Panel: {panel}\n📊 အသုံးပြုပြီး: {used}\n📦 ကျန်ဒေတာ / quota: {quota}\n⏳ ကျန်ရက်: {days} · သက်တမ်းကုန်ဆုံး: {expiry}\nSubscription: {subscription}\nConfig Key: {config}", map[string]string{"plan": plan, "key_id": strconv.FormatInt(id, 10), "customer": customerName, "panel": panelName, "used": usage, "quota": quota, "days": remainingDays, "expiry": expiry, "subscription": subscription, "config": config})
		lines = append(lines, entry)
	}
	if len(lines) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_keys_empty", "ထုတ်ပေးပြီးသော Key မရှိသေးပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "customer_keys_list", "သင့် Key များ\n\n{entries}", map[string]string{"entries": strings.Join(lines, "\n\n")}), nil)
}

type keyUsageDisplay struct{ Usage, Quota, Expiry, Days string }

func formatGBBytes(bytes int64) string {
	if bytes == 0 {
		return "0 GB"
	}
	value := float64(bytes) / (1024 * 1024 * 1024)
	if value < 0.01 {
		return "<0.01 GB"
	}
	return fmt.Sprintf("%.2f GB", value)
}

func (b goTelegramBot) currentKeyUsage(ctx context.Context, panelID, inboundID int64, saved issuedClient) (keyUsageDisplay, bool) {
	result := keyUsageDisplay{Usage: "Unavailable", Quota: "Unavailable", Expiry: "Unavailable"}
	if b.cache == nil || b.panels.db == nil || saved.ID == "" || saved.Email == "" || saved.SubID == "" {
		return result, false
	}
	client, err := b.cache.get(ctx, b.panels, panelID)
	if err != nil {
		return result, false
	}
	readCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	current, err := client.readClient(readCtx, saved.Email)
	if err != nil || !keyMatchesPanelClient(current, panelID, inboundID, saved) {
		return result, false
	}
	return keyUsageFromSnapshot(current, b.now()), true
}

func keyMatchesPanelClient(current xuiClientSnapshot, panelID, inboundID int64, saved issuedClient) bool {
	if panelID < 1 || inboundID < 1 || saved.ID == "" || current.ID != saved.ID || current.Email != saved.Email || current.SubID != saved.SubID {
		return false
	}
	for _, id := range current.InboundIDs {
		if id == inboundID {
			return true
		}
	}
	return false
}

func keyUsageFromSnapshot(current xuiClientSnapshot, now time.Time) keyUsageDisplay {
	result := keyUsageDisplay{Usage: "Unavailable", Quota: "Unavailable", Expiry: "Unavailable", Days: "Unavailable"}
	used := trafficSum(&current.Up, &current.Down)
	if used == nil {
		return result
	}
	result.Usage = formatGBBytes(*used)
	if current.Quota == 0 {
		result.Quota = "Unlimited"
	} else {
		remaining := current.Quota - *used
		if remaining < 0 {
			remaining = 0
		}
		result.Quota = fmt.Sprintf("%s / %s", formatGBBytes(remaining), formatGBBytes(current.Quota))
	}
	if current.Expiry == 0 {
		result.Expiry = "Unlimited"
		result.Days = "Unlimited"
	} else {
		result.Expiry = time.UnixMilli(current.Expiry).UTC().Format("2006-01-02 15:04 UTC")
		left := current.Expiry - now.UnixMilli()
		remaining := int64(0)
		if left > 0 {
			remaining = (left + int64(24*time.Hour/time.Millisecond) - 1) / int64(24*time.Hour/time.Millisecond)
		}
		result.Days = strconv.FormatInt(remaining, 10)
	}
	return result
}
func (b goTelegramBot) showHistory(ctx context.Context, chat, user int64) error {
	rows, err := b.shop.QueryContext(ctx, "SELECT id,plan,amount,status,created FROM orders WHERE user_id=? ORDER BY id DESC LIMIT 10", user)
	if err != nil {
		return err
	}
	defer rows.Close()
	type historyRow struct {
		id, amount   int64
		plan, status string
	}
	var historyRows []historyRow
	for rows.Next() {
		var item historyRow
		var created string
		if err := rows.Scan(&item.id, &item.plan, &item.amount, &item.status, &created); err != nil {
			return err
		}
		historyRows = append(historyRows, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	lines := []string{}
	for _, item := range historyRows {
		lines = append(lines, b.template(ctx, "customer_history_row", "#{order_id} · {plan} · {amount} MMK · {status}", map[string]string{"order_id": strconv.FormatInt(item.id, 10), "plan": item.plan, "amount": moneyText(item.amount), "status": b.orderStatusLabel(ctx, item.status)}))
	}
	if len(lines) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_history_empty", "Order မရှိသေးပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "customer_history_list", "နောက်ဆုံး Order မှတ်တမ်း\n{entries}", map[string]string{"entries": strings.Join(lines, "\n")}), nil)
}
func (b goTelegramBot) showPayments(ctx context.Context, chat int64) error {
	rows, err := b.shop.QueryContext(ctx, "SELECT id,name FROM kbzpay_accounts WHERE active=1 ORDER BY id LIMIT 20")
	if err != nil {
		return errors.New("payment settings unavailable")
	}
	defer rows.Close()
	type paymentRow struct {
		id   int64
		name string
	}
	var accounts []paymentRow
	for rows.Next() {
		var item paymentRow
		if err := rows.Scan(&item.id, &item.name); err != nil {
			return err
		}
		accounts = append(accounts, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var buttons [][]telegramButton
	for _, item := range accounts {
		buttons = append(buttons, []telegramButton{{b.template(ctx, "button_pay_account", "ငွေပေးချေမှုအကောင့် · {name}", map[string]string{"name": trimButton(item.name)}), fmt.Sprintf("pay:%d", item.id)}})
	}
	if len(buttons) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "payment_unconfigured", "ငွေဖြည့်ရန် KBZPay အကောင့် မဖွင့်ရသေးပါ။ ငွေမလွှဲပါနှင့်။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "payment_account_prompt", "KBZPay အကောင့်ကို ရွေးပါ။ ငွေလွှဲပြီးနောက် receipt ဓာတ်ပုံကို ဤ Bot Chat ထဲပို့ပါ။", nil), &telegramMarkup{Inline: buttons})
}
func (b goTelegramBot) showRenewals(ctx context.Context, chat, user int64) error {
	rows, err := b.shop.QueryContext(ctx, `SELECT 'order',id,plan FROM orders WHERE user_id=? AND status='completed' AND deleted_at IS NULL AND client_info IS NOT NULL
 UNION ALL SELECT 'free',id,plan FROM free_keys WHERE user_id=? AND deleted_at IS NULL AND client_info IS NOT NULL ORDER BY 2 DESC LIMIT 20`, user, user)
	if err != nil {
		return errors.New("renewal list unavailable")
	}
	defer rows.Close()
	type renewalKey struct {
		kind, plan string
		id         int64
	}
	var keys []renewalKey
	for rows.Next() {
		var item renewalKey
		if err := rows.Scan(&item.kind, &item.id, &item.plan); err != nil {
			return err
		}
		keys = append(keys, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var lines []string
	markup := &telegramMarkup{}
	for _, item := range keys {
		lines = append(lines, b.template(ctx, "customer_renewal_key_row", "{plan} · #{key_id}", map[string]string{"plan": item.plan, "key_id": strconv.FormatInt(item.id, 10)}))
		markup.Inline = append(markup.Inline, []telegramButton{{b.template(ctx, "button_renew_plan", "သက်တမ်းတိုး · {plan}", map[string]string{"plan": trimButton(item.plan)}), fmt.Sprintf("renew-key:%s:%d", item.kind, item.id)}})
	}
	if len(lines) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_keys_empty", "သက်တမ်းတိုးနိုင်သော Key မရှိသေးပါ။", nil), nil)
	}
	text := b.template(ctx, "customer_renewal_key_prompt", "သက်တမ်းတိုးရန် Key ကို ရွေးပါ။ Data နှင့် expiry treatment ကို Admin က အတည်ပြုချိန်တွင် ရွေးချယ်ပါမည်။\n{entries}", map[string]string{"entries": strings.Join(lines, "\n")})
	return b.api.sendText(ctx, chat, text, markup)
}
func (b goTelegramBot) showAdmin(ctx context.Context, chat, user int64) error {
	actor, err := b.admin.telegramActor(ctx, user)
	if err != nil || !actor.allows("admin") {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	rows := [][]telegramButton{}
	if actor.allows("keys") {
		rows = append(rows, []telegramButton{{b.template(ctx, "button_admin_orders", "ဆိုင်းငံ့အော်ဒါများ", nil), "admin-orders"}, {b.template(ctx, "button_admin_manual_key", "ကိုယ်တိုင် Key ထုတ်ရန်", nil), "admin-issue-help"}})
		rows = append(rows, []telegramButton{{b.template(ctx, "button_admin_redeem", "Redeem Code များ", nil), "admin-redeem-codes"}, {b.template(ctx, "button_admin_free_history", "Free Key မှတ်တမ်း", nil), "admin-free-keys"}})
	}
	if actor.allows("wallet") {
		rows = append(rows, []telegramButton{{b.template(ctx, "button_admin_wallet", "Wallet ပြင်ဆင်ရန်", nil), "admin-wallet-help"}})
	}
	if actor.allows("customers") {
		rows = append(rows, []telegramButton{{b.template(ctx, "button_admin_pause", "Customer ခေတ္တပိတ်ရန်", nil), "admin-customer-help"}})
	}
	if actor.allows("support") {
		rows = append(rows, []telegramButton{{b.template(ctx, "button_admin_support", "Support Reply", nil), "admin-support-help"}})
	}
	if actor.allows("broadcast") {
		rows = append(rows, []telegramButton{{b.template(ctx, "button_admin_broadcast", "Broadcast / Maintenance", nil), "admin-broadcast-help"}})
	}
	rows = append(rows, []telegramButton{{b.template(ctx, "button_admin_web", "Admin Web App", nil), "admin-web"}})
	return b.api.sendText(ctx, chat, b.template(ctx, "admin_operations_header", "Admin လုပ်ဆောင်ချက်များ · အတည်ပြုချိန်တွင် ခွင့်ပြုချက်ကို ထပ်စစ်ပါမည်။", nil), &telegramMarkup{Inline: rows})
}

func (b goTelegramBot) showAdminOrders(ctx context.Context, chat, telegramID int64) error {
	if _, err := b.admin.authorizeTelegram(ctx, telegramID, "keys"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	rows, err := b.shop.QueryContext(ctx, `SELECT o.id,coalesce(u.name,''),o.plan,o.amount,o.status,coalesce(p.state,'legacy')
 FROM orders o LEFT JOIN users u ON u.id=o.user_id LEFT JOIN go_provisioning_operations p ON p.order_id=o.id
 WHERE o.status IN ('awaiting_admin','reconciliation_required','provisioning') OR p.state IN ('reserved','unknown','working')
 ORDER BY o.id DESC LIMIT 20`)
	if err != nil {
		return errors.New("order queue unavailable")
	}
	defer rows.Close()
	type orderRow struct {
		id, amount                        int64
		customer, plan, status, operation string
	}
	var orders []orderRow
	for rows.Next() {
		var item orderRow
		if err := rows.Scan(&item.id, &item.customer, &item.plan, &item.amount, &item.status, &item.operation); err != nil {
			return err
		}
		orders = append(orders, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	buttons := [][]telegramButton{}
	for _, item := range orders {
		label := b.template(ctx, "admin_order_row", "#{order_id} · {customer} · {amount} MMK · {status}", map[string]string{"order_id": strconv.FormatInt(item.id, 10), "customer": trimButton(item.customer), "amount": moneyText(item.amount), "status": b.orderStatusLabel(ctx, item.status)})
		buttons = append(buttons, []telegramButton{{label, fmt.Sprintf("admin-order:%d", item.id)}})
	}
	if len(buttons) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "admin_orders_empty", "ဆိုင်းငံ့ Order မရှိသေးပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "admin_orders_prompt", "စစ်ဆေးရန် Order တစ်ခုကို ရွေးပါ။", nil), &telegramMarkup{Inline: buttons})
}

func (b goTelegramBot) showAdminOrder(ctx context.Context, chat, telegramID, orderID int64) error {
	if _, err := b.admin.authorizeTelegram(ctx, telegramID, "keys"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	var customerID, amount, panelID, inboundID int64
	var customer, plan, quota, status, opState, panelName, inboundName string
	err := b.shop.QueryRowContext(ctx, `SELECT o.user_id,coalesce(u.name,''),o.plan,coalesce(o.quota_gb,''),o.amount,o.status,
 coalesce(p.state,'legacy'),coalesce(p.panel_id,0),coalesce(p.inbound_id,0),coalesce(n.name,''),''
 FROM orders o LEFT JOIN users u ON u.id=o.user_id LEFT JOIN go_provisioning_operations p ON p.order_id=o.id
 LEFT JOIN panels n ON n.id=p.panel_id WHERE o.id=?`, orderID).Scan(&customerID, &customer, &plan, &quota, &amount, &status, &opState, &panelID, &inboundID, &panelName, &inboundName)
	if err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "admin_order_missing", "Order ကို ရှာမတွေ့ပါ။", nil), nil)
	}
	if panelID > 0 && inboundID > 0 {
		var inbounds []panelInbound
		if client, err := b.cache.get(ctx, b.panels, panelID); err == nil {
			readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			inbounds, _ = client.inbounds(readCtx)
			cancel()
		}
		for _, in := range inbounds {
			if in.ID == inboundID {
				inboundName = in.Name
			}
		}
	}
	text := b.template(ctx, "admin_order_details", "Order #{order_id}\nCustomer: {customer} · {customer_id}\nPlan: {plan} · {quota} GB\nAmount: {amount} MMK\nStatus: {status} · {operation}", map[string]string{"order_id": strconv.FormatInt(orderID, 10), "customer": customer, "customer_id": strconv.FormatInt(customerID, 10), "plan": plan, "quota": quota, "amount": moneyText(amount), "status": b.orderStatusLabel(ctx, status), "operation": b.operationStatusLabel(ctx, opState)})
	buttons := [][]telegramButton{}
	switch opState {
	case "reserved":
		if panelID > 0 && inboundID > 0 {
			text += b.template(ctx, "admin_order_panel_inbound", "\nPanel: {panel} · Inbound: {inbound} (#{inbound_id})", map[string]string{"panel": panelName, "inbound": inboundName, "inbound_id": strconv.FormatInt(inboundID, 10)})
			buttons = append(buttons, []telegramButton{{b.template(ctx, "button_order_confirm", "အတည်ပြုပြီး Key ထုတ်ရန်", nil), fmt.Sprintf("admin-order-confirm:%d:%d:%d", orderID, panelID, inboundID)}})
		}
		buttons = append(buttons, []telegramButton{{b.template(ctx, "button_order_reject", "ငြင်းပယ်ပြီး Wallet ပြန်အမ်းရန်", nil), fmt.Sprintf("admin-order-reject:%d", orderID)}})
	case "unknown":
		text += b.template(ctx, "admin_order_remote_unknown", "\nRemote ရလဒ် မသေချာပါ။ ထပ်မကြိုးစားမီ ပြန်လည်စစ်ဆေးပါ။", nil)
		buttons = append(buttons, []telegramButton{{b.template(ctx, "button_order_reconcile", "Remote ရလဒ် ပြန်စစ်ရန်", nil), fmt.Sprintf("admin-order-reconcile:%d", orderID)}})
	case "legacy":
		text += b.template(ctx, "admin_order_legacy_warning", "\nဤအဟောင်း Order တွင် Go provisioning မှတ်တမ်းမရှိပါ။ Admin Web App မှ စစ်ဆေးပါ။", nil)
	default:
		text += b.template(ctx, "admin_order_state_locked", "\nဤအခြေအနေတွင် Order ကို ပြောင်းလဲ၍မရပါ။", nil)
	}
	buttons = append(buttons, []telegramButton{{b.template(ctx, "button_order_targets", "Panel / Inbound ရွေးရန်", nil), fmt.Sprintf("admin-order-targets:%d", orderID)}})
	return b.api.sendText(ctx, chat, text, &telegramMarkup{Inline: buttons})
}

func (b goTelegramBot) confirmAdminOrder(ctx context.Context, chat, telegramID, orderID, panelID, inboundID int64, reconcile bool) error {
	if _, err := b.admin.authorizeTelegram(ctx, telegramID, "keys"); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
	}
	provider := xuiProvision{b.panels, b.cache}
	if err := (financeStore{shop: b.shop, security: b.admin, capacity: b.capacity}).processProvision(ctx, "", orderID, panelID, inboundID, reconcile, provider, b.now(), telegramID); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "admin_order_provision_incomplete", "Provisioning မပြီးသေးပါ။ Remote ရလဒ် မသေချာပါက ထပ်မကြိုးစားမီ Reconcile ဖြင့် ပြန်စစ်ပါ။", nil), nil)
	}
	if err := (financeStore{shop: b.shop, security: b.admin, capacity: b.capacity}).syncManualIssue(ctx, orderID, b.now()); err != nil {
		return err
	}
	var state string
	_ = b.shop.QueryRowContext(ctx, "SELECT state FROM go_provisioning_operations WHERE order_id=?", orderID).Scan(&state)
	if state == "completed" {
		return b.api.sendText(ctx, chat, b.template(ctx, "admin_order_completed", "Order ပြီးဆုံးပါပြီ။ Customer ထံ Key ပို့ရန် စီစဉ်ထားပါသည်။", nil), nil)
	}
	if state == "refunded" {
		return b.api.sendText(ctx, chat, b.template(ctx, "admin_order_refunded", "Provisioning မအောင်မြင်ကြောင်း အတည်ပြုပြီးပါပြီ။ Wallet ပြန်အမ်းမှုကို စီစဉ်ထားပါသည်။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "admin_order_uncertain", "Remote ရလဒ် မသေချာသေးပါ။ ငွေကို နေရာချထားဆဲဖြစ်သောကြောင့် ထပ်မကြိုးစားမီ Reconcile ဖြင့် ပြန်စစ်ပါ။", nil), nil)
}

func (b goTelegramBot) recordSupport(ctx context.Context, updateID int64, m telegramMessage) error {
	kind, body := "text", m.Text
	if body == "" {
		body = m.Caption
	}
	var file *telegramFile
	switch {
	case len(m.Photo) > 0:
		kind = "photo"
		item := m.Photo[len(m.Photo)-1]
		file = &item
	case m.Document != nil:
		kind = "document"
		file = m.Document
	case m.Video != nil:
		kind = "video"
		file = m.Video
	case m.Voice != nil:
		kind = "voice"
		file = m.Voice
	}
	if m.From == nil || m.ID <= 0 || len(body) > 4000 {
		return errInvalid
	}
	var fileID, name any
	var size any
	if file != nil {
		if file.ID == "" || len(file.ID) > 512 || file.Size > 50<<20 {
			return errInvalid
		}
		fileID = file.ID
		if len(file.Name) > 255 {
			return errInvalid
		}
		if file.Name != "" {
			name = file.Name
		}
		if file.Size > 0 {
			size = file.Size
		}
	}
	stamp := b.now().UTC().Format(time.RFC3339Nano)
	inserted := false
	var insertedID int64
	err := financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "INSERT INTO support_conversations(customer_id,created_at) VALUES(?,?) ON CONFLICT(customer_id) DO NOTHING", m.From.ID, stamp); err != nil {
			return err
		}
		result, err := c.ExecContext(ctx, `INSERT INTO support_messages(customer_id,direction,kind,body,telegram_file_id,file_name,file_size,telegram_message_id,created_at,delivery)
 VALUES(?,'incoming',?,?,?,?,?,?,?,'received') ON CONFLICT(customer_id,telegram_message_id) DO NOTHING`, m.From.ID, kind, body, fileID, name, size, m.ID, stamp)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 1 {
			inserted = true
			insertedID, _ = result.LastInsertId()
			_, err = c.ExecContext(ctx, "UPDATE support_conversations SET last_message_id=?,last_incoming_id=? WHERE customer_id=?", insertedID, insertedID, m.From.ID)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if inserted {
		body := b.template(ctx, "support_received_notice", "Customer {customer_id} မှ Support မက်ဆေ့ချ်အသစ် လက်ခံရရှိသည် · #{message_id} · {kind}", map[string]string{"message_id": strconv.FormatInt(insertedID, 10), "customer_id": strconv.FormatInt(m.From.ID, 10), "kind": telegramMediaLabel(ctx, b, kind)})
		_ = b.notifyAdmins(ctx, "support", body)
	}
	return nil
}

func (b goTelegramBot) handleCallback(ctx context.Context, updateID int64, q telegramCallback) error {
	// Telegram update offsets are advanced only after this returns. Apply the
	// idempotent durable action before acknowledging the callback to the client.
	err := b.handleCallbackAction(ctx, updateID, q)
	if ackErr := b.api.answerCallback(ctx, q.ID, ""); ackErr != nil {
		return ackErr
	}
	return err
}

func (b goTelegramBot) handleCallbackAction(ctx context.Context, updateID int64, q telegramCallback) error {
	if q.Message == nil || q.Message.Chat.Type != "private" {
		return nil
	}
	if q.Message.Chat.ID != q.From.ID {
		return nil
	}
	blocked, err := b.customerGate(ctx, q.Message.Chat.ID, q.From.ID, false)
	if err != nil || blocked {
		return err
	}
	switch q.Data {
	case "home":
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "customer_home", "ပင်မစာမျက်နှာ", nil), b.keyboard(ctx, q.From.ID))
	case "buy":
		return b.showPlans(ctx, q.Message.Chat.ID)
	case "balance":
		return b.showBalance(ctx, q.Message.Chat.ID, q.From.ID)
	case "keys":
		return b.showKeys(ctx, q.Message.Chat.ID, q.From.ID)
	case "history":
		return b.showHistory(ctx, q.Message.Chat.ID, q.From.ID)
	case "topup":
		return b.showPayments(ctx, q.Message.Chat.ID)
	case "renew":
		return b.showRenewals(ctx, q.Message.Chat.ID, q.From.ID)
	case "automation":
		return b.showCustomerAutomation(ctx, q.Message.Chat.ID, q.From.ID)
	case "admin":
		return b.showAdmin(ctx, q.Message.Chat.ID, q.From.ID)
	case "admin-orders":
		return b.showAdminOrders(ctx, q.Message.Chat.ID, q.From.ID)
	case "admin-wallet-help":
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "wallet"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_wallet_help", "Wallet ပြင်ဆင်မှုကို ကြိုတင်ကြည့်ရန်:\n/wallet_adjust <customer_telegram_id> <signed_integer_mmk> <reason>\nဥပမာ: /wallet_adjust 123456789 1000 Bonus", nil), nil)
	case "admin-customer-help":
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "customers"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_customer_help", "Customer ခေတ္တရပ်ရန်: /pause <customer_telegram_id> <10|60|360|1440>\nပြန်ဖွင့်ရန်: /unpause <customer_telegram_id>", nil), nil)
	case "admin-support-help":
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "support"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_support_help", "Customer စကားပြောမှုကို ပြန်ဖြေရန်: /reply <customer_telegram_id> <message text>\nSupport စကားပြောမှု ရှိပြီးသား Customer ကိုသာ ပြန်ဖြေနိုင်ပါသည်။", nil), nil)
	case "admin-broadcast-help":
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "broadcast"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_broadcast_help", "/broadcast all <text> သို့မဟုတ် /broadcast <id,id,...> <text>\nMedia ပို့ရန် /broadcast <audience> ပြီးနောက် media ပို့ပါ။ Preview နှင့် အတည်ပြုမှု လိုအပ်သည်။\n/broadcast_status\n/broadcast_cancel <broadcast_id>\n/maintenance on|off", nil), nil)
	case "admin-issue-help":
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "keys"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_issue_help", "/issue <telegram_id> <plan_id> <free|wallet> ကိုသုံးပါ။ Custom plan အတွက် /issue <telegram_id> custom <quota_gb> <days> <devices> <price_mmk> <free|wallet> <customer name> ကိုသုံးပါ။ မသိမ်းထားသော Customer အတွက် အမည်ထည့်ရန်လိုသည်။ ပို့ပြီးနောက် Panel နှင့် Inbound ရွေးပါ။", nil), nil)
	case "admin-redeem-codes":
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "keys"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.showRedeemCodes(ctx, q.Message.Chat.ID)
	case "admin-free-keys":
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "keys"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.showFreeKeyHistory(ctx, q.Message.Chat.ID)
	case "admin-web":
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "admin"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_web_notice", "Admin လုပ်ဆောင်ချက်များကို ကာကွယ်ထားသော Admin Web App မှ ဆက်လက်အသုံးပြုနိုင်ပါသည်။", nil), nil)
	}
	parts := strings.Split(q.Data, ":")
	if len(parts) == 2 && parts[0] == "broadcast-confirm" {
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "broadcast"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		var flowName, raw string
		if err := b.shop.QueryRowContext(ctx, "SELECT flow,payload_json FROM go_telegram_flows WHERE telegram_id=?", q.From.ID).Scan(&flowName, &raw); err != nil || flowName != "broadcast-confirm" {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "broadcast_preview_expired", "Preview သက်တမ်းကုန်သွားပါပြီ။ ပြန်စတင်ပါ။", nil), nil)
		}
		var flow telegramTopupFlow
		if json.Unmarshal([]byte(raw), &flow) != nil || flow.Token != parts[1] {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "broadcast_preview_invalid", "Broadcast preview မမှန်ပါ။", nil), nil)
		}
		if err := b.createBroadcast(ctx, q.From.ID, flow, b.now()); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "broadcast_queue_failed", "Broadcast ကို စီစဉ်၍မရပါ။ Audience နှင့် ခွင့်ပြုချက်ကို စစ်ဆေးပါ။", nil), nil)
		}
		_ = b.clearFlow(ctx, q.From.ID)
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "broadcast_started", "Broadcast ကို ပို့ရန်စီစဉ်ပြီးပါပြီ။ /broadcast_status ဖြင့် အခြေအနေကြည့်ပါ။", nil), nil)
	}
	if len(parts) == 2 && parts[0] == "ac" {
		return b.confirmCustomerAutomation(ctx, q.Message.Chat.ID, q.From.ID, parts[1])
	}
	if len(parts) == 2 && parts[0] == "ar" {
		return b.revokeCustomerAutomationTelegram(ctx, q.Message.Chat.ID, q.From.ID, parts[1])
	}
	if len(parts) == 2 && parts[0] == "broadcast-cancel" {
		var flowName, raw string
		if err := b.shop.QueryRowContext(ctx, "SELECT flow,payload_json FROM go_telegram_flows WHERE telegram_id=?", q.From.ID).Scan(&flowName, &raw); err == nil && flowName == "broadcast-confirm" {
			var flow telegramTopupFlow
			if json.Unmarshal([]byte(raw), &flow) == nil && flow.Token == parts[1] {
				_ = b.clearFlow(ctx, q.From.ID)
			}
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "broadcast_preview_cancelled", "Broadcast preview ကို ပယ်ဖျက်လိုက်ပါပြီ။", nil), nil)
	}
	if len(parts) == 2 && parts[0] == "broadcast-stop" {
		if len(parts[1]) != 36 {
			return errInvalid
		}
		if err := b.cancelBroadcast(ctx, q.From.ID, parts[1]); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "broadcast_cancel_failed", "ဆိုင်းငံ့နေသော Broadcast ကို ပယ်ဖျက်၍မရပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "broadcast_cancelled", "ဆိုင်းငံ့လက်ခံသူများကို ပယ်ဖျက်ပြီးပါပြီ။ ပို့ပြီးသောစာများကို ပြန်ရုပ်သိမ်း၍မရပါ။", nil), nil)
	}
	if len(parts) == 2 && parts[0] == "maintenance-confirm" {
		if parts[1] != "on" && parts[1] != "off" {
			return errInvalid
		}
		enabled := parts[1] == "on"
		if err := b.setMaintenance(ctx, q.From.ID, enabled); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "maintenance_update_failed", "Maintenance သတ်မှတ်ချက်ကို မပြောင်းနိုင်ပါ။", nil), nil)
		}
		flow := telegramTopupFlow{Token: hashText(fmt.Sprintf("maintenance:%d:%d:%t", q.From.ID, updateID, enabled))[:24], Audience: "all", MediaKind: "text"}
		if enabled {
			flow.Name = "ဝန်ဆောင်မှု ပြုပြင်ထိန်းသိမ်းနေပါသည်။ ခဏအကြာ ပြန်ကြိုးစားပါ။"
		} else {
			flow.Name = "ဝန်ဆောင်မှု ပြန်လည်အသုံးပြုနိုင်ပါပြီ။"
		}
		if err := b.createBroadcast(ctx, q.From.ID, flow, b.now()); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "maintenance_notice_failed", "Maintenance ကို ပြောင်းပြီးပါပြီ၊ သို့သော် Customer အသိပေးစာကို စီစဉ်၍မရပါ။ /broadcast_status နှင့် သတ်မှတ်ချက်များကို စစ်ဆေးပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "maintenance_saved", "Maintenance သတ်မှတ်ချက်ကို သိမ်းပြီး Customer အသိပေးစာကို စီစဉ်ထားပါသည်။", nil), nil)
	}
	if len(parts) == 4 && (parts[0] == "redeem-group" || parts[0] == "redeem-group-confirm") {
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "keys"); err != nil {
			return errInvalid
		}
		plan := parts[1]
		days, dErr := strconv.Atoi(parts[2])
		group, gErr := strconv.ParseInt(parts[3], 10, 64)
		if dErr != nil || gErr != nil || days < 1 || days > 3650 || group < 1 || (plan != "jp" && plan != "sg") || b.capacity == nil {
			return errInvalid
		}
		if parts[0] == "redeem-group" {
			var name string
			if err := b.shop.QueryRowContext(ctx, "SELECT display_name FROM server_groups WHERE id=? AND status='active'", group).Scan(&name); err != nil {
				return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "customer_groups_empty", "လက်ရှိ ရွေးချယ်နိုင်သော Server Group မရှိပါ။", nil), nil)
			}
			preview := b.template(ctx, "redeem_batch_confirm", "အတည်ပြုရန်: {plan} · {days} ရက် · Code ၅ ခု · {panel} / {inbound}", map[string]string{"plan": strings.ToUpper(plan), "days": strconv.Itoa(days), "panel": name, "inbound": b.template(ctx, "customer_group_prompt", "Server Group ကို ရွေးပါ။", nil)})
			label := b.template(ctx, "redeem_batch_button", "Code ၅ ခု ဖန်တီးရန်", nil)
			return b.api.sendText(ctx, q.Message.Chat.ID, preview, &telegramMarkup{Inline: [][]telegramButton{{{label, fmt.Sprintf("redeem-group-confirm:%s:%d:%d", plan, days, group)}}}})
		}
		codes, err := b.createRedeemBatchTarget(ctx, q.From.ID, plan, days, 0, 0, group)
		if err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "redeem_batch_create_failed", "Redeem batch မဖန်တီးနိုင်ပါ။ Permission သို့မဟုတ် target ကိုစစ်ပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "redeem_created_list", "ဖန်တီးပြီးသော Redeem Code များ (တစ်ခုလျှင် တစ်ကြိမ်သာ):\n{codes}", map[string]string{"codes": strings.Join(codes, "\n")}), nil)
	}
	if len(parts) == 5 && parts[0] == "redeem-target" {
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "keys"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		plan := parts[1]
		days, e1 := strconv.Atoi(parts[2])
		panel, e2 := strconv.ParseInt(parts[3], 10, 64)
		inbound, e3 := strconv.ParseInt(parts[4], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || (plan != "jp" && plan != "sg") || days < 1 || days > 3650 || panel < 1 || inbound < 1 {
			return errInvalid
		}
		targets, err := b.eligibleTargets(ctx)
		if err != nil {
			return err
		}
		for _, target := range targets {
			if target.panelID == panel && target.inboundID == inbound {
				preview := b.template(ctx, "redeem_batch_confirm", "အတည်ပြုရန်: {plan} · {days} ရက် · Code ၅ ခု · {panel} / {inbound}", map[string]string{"plan": strings.ToUpper(plan), "days": strconv.Itoa(days), "panel": target.panelName, "inbound": target.inboundName})
				label := b.template(ctx, "redeem_batch_button", "Code ၅ ခု ဖန်တီးရန်", nil)
				return b.api.sendText(ctx, q.Message.Chat.ID, preview, &telegramMarkup{Inline: [][]telegramButton{{{label, fmt.Sprintf("redeem-confirm:%s:%d:%d:%d", plan, days, panel, inbound)}}}})
			}
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "redeem_target_stale", "ရွေးထားသော Panel နှင့် Inbound ကို အသုံးမပြုနိုင်တော့ပါ။", nil), nil)
	}
	if len(parts) == 5 && parts[0] == "redeem-confirm" {
		plan := parts[1]
		days, e1 := strconv.Atoi(parts[2])
		panel, e2 := strconv.ParseInt(parts[3], 10, 64)
		inbound, e3 := strconv.ParseInt(parts[4], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || panel < 1 || inbound < 1 {
			return errInvalid
		}
		codes, err := b.createRedeemBatch(ctx, q.From.ID, plan, days, panel, inbound)
		if err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "redeem_batch_create_failed", "Redeem batch မဖန်တီးနိုင်ပါ။ Permission သို့မဟုတ် target ကိုစစ်ပါ။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "redeem_created_list", "ဖန်တီးပြီးသော Redeem Code များ (တစ်ခုလျှင် တစ်ကြိမ်သာ):\n{codes}", map[string]string{"codes": strings.Join(codes, "\n")}), nil)
	}
	if len(parts) == 3 && parts[0] == "redeem-toggle" {
		active, err := strconv.Atoi(parts[2])
		if err != nil || active < 0 || active > 1 {
			return errInvalid
		}
		if err := b.setRedeemCodeActive(ctx, q.From.ID, parts[1], active == 1); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "redeem_toggle_failed", "အသုံးပြုပြီးသော Code ကို ပိတ်/ဖွင့်၍မရပါ။", nil), nil)
		}
		return b.showRedeemCodes(ctx, q.Message.Chat.ID)
	}
	if len(parts) == 2 && parts[0] == "admin-order" {
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id < 1 {
			return errInvalid
		}
		return b.showAdminOrder(ctx, q.Message.Chat.ID, q.From.ID, id)
	}
	if len(parts) == 2 && parts[0] == "admin-wallet-confirm" {
		return b.confirmWalletAdjustment(ctx, q.Message.Chat.ID, q.From.ID, parts[1])
	}
	if len(parts) == 3 && parts[0] == "admin-issue-group" {
		group, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || group < 1 || b.capacity == nil {
			return errInvalid
		}
		return b.prepareManualIssue(ctx, q.Message.Chat.ID, q.From.ID, parts[1], 0, 0, group)
	}
	if len(parts) == 4 && parts[0] == "admin-issue-target" {
		panel, e1 := strconv.ParseInt(parts[2], 10, 64)
		inbound, e2 := strconv.ParseInt(parts[3], 10, 64)
		if e1 != nil || e2 != nil || panel < 1 || inbound < 1 {
			return errInvalid
		}
		return b.prepareManualIssue(ctx, q.Message.Chat.ID, q.From.ID, parts[1], panel, inbound)
	}
	if len(parts) == 2 && parts[0] == "admin-issue-confirm" {
		issueID, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || issueID < 1 {
			return errInvalid
		}
		return b.confirmManualIssue(ctx, q.Message.Chat.ID, q.From.ID, issueID, false)
	}
	if len(parts) == 2 && parts[0] == "admin-issue-reconcile" {
		issueID, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || issueID < 1 {
			return errInvalid
		}
		return b.confirmManualIssue(ctx, q.Message.Chat.ID, q.From.ID, issueID, true)
	}
	if len(parts) == 2 && parts[0] == "admin-order-targets" {
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id < 1 {
			return errInvalid
		}
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "keys"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		targets, err := b.eligibleTargets(ctx)
		if err != nil || len(targets) == 0 {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_order_target_missing", "အသုံးပြုနိုင်သော Panel နှင့် Inbound မရှိသေးပါ။", nil), nil)
		}
		buttons := [][]telegramButton{}
		for _, target := range targets {
			count := b.template(ctx, "customer_value_unavailable", "မရရှိပါ", nil)
			if target.clientCount != nil {
				count = strconv.Itoa(*target.clientCount)
			}
			label := b.template(ctx, "admin_target_button", "{panel} · {inbound} · ရှိပြီးသော Key {count}", map[string]string{"panel": trimButton(target.panelName), "inbound": trimButton(target.inboundName), "count": count})
			buttons = append(buttons, []telegramButton{{label, fmt.Sprintf("admin-order-target:%d:%d:%d", id, target.panelID, target.inboundID)}})
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_order_target_prompt", "ရရှိနိုင်သော Target ကို ရွေးပါ။ အရေအတွက်သည် ရှိပြီးသား Client များဖြစ်သည်။", nil), &telegramMarkup{Inline: buttons})
	}
	if len(parts) == 4 && parts[0] == "admin-order-target" {
		order, e1 := strconv.ParseInt(parts[1], 10, 64)
		panel, e2 := strconv.ParseInt(parts[2], 10, 64)
		inbound, e3 := strconv.ParseInt(parts[3], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || order < 1 || panel < 1 || inbound < 1 {
			return errInvalid
		}
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "keys"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		targets, err := b.eligibleTargets(ctx)
		if err != nil {
			return err
		}
		for _, target := range targets {
			if target.panelID == panel && target.inboundID == inbound {
				prompt := b.template(ctx, "admin_order_target_confirm", "Order #{order_id} ကို {panel} · {inbound} တွင် ထုတ်ပေးရန် အတည်ပြုပါသလား?", map[string]string{"order_id": strconv.FormatInt(order, 10), "panel": target.panelName, "inbound": target.inboundName})
				label := b.template(ctx, "button_order_confirm", "အတည်ပြုပြီး Key ထုတ်ရန်", nil)
				return b.api.sendText(ctx, q.Message.Chat.ID, prompt, &telegramMarkup{Inline: [][]telegramButton{{{label, fmt.Sprintf("admin-order-confirm:%d:%d:%d", order, panel, inbound)}}}})
			}
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_order_target_stale", "ရွေးထားသော Panel သို့မဟုတ် Inbound ကို အသုံးမပြုနိုင်တော့ပါ။", nil), nil)
	}
	if len(parts) == 4 && parts[0] == "admin-order-confirm" {
		order, e1 := strconv.ParseInt(parts[1], 10, 64)
		panel, e2 := strconv.ParseInt(parts[2], 10, 64)
		inbound, e3 := strconv.ParseInt(parts[3], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || order < 1 || panel < 1 || inbound < 1 {
			return errInvalid
		}
		return b.confirmAdminOrder(ctx, q.Message.Chat.ID, q.From.ID, order, panel, inbound, false)
	}
	if len(parts) == 2 && parts[0] == "admin-order-reconcile" {
		order, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || order < 1 {
			return errInvalid
		}
		return b.confirmAdminOrder(ctx, q.Message.Chat.ID, q.From.ID, order, 0, 0, true)
	}
	if len(parts) == 2 && parts[0] == "admin-order-reject" {
		order, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || order < 1 {
			return errInvalid
		}
		if _, err := b.admin.authorizeTelegram(ctx, q.From.ID, "keys"); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "telegram_permission_denied", "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။", nil), nil)
		}
		prompt := b.template(ctx, "admin_order_reject_confirm", "Order #{order_id} ကို ငြင်းပယ်ပြီး ကြိုတင်နုတ်ယူထားသော ငွေကို ပြန်အမ်းမည်လား?", map[string]string{"order_id": strconv.FormatInt(order, 10)})
		label := b.template(ctx, "button_order_reject_confirm", "ငြင်းပယ်မှုကို အတည်ပြုရန်", nil)
		return b.api.sendText(ctx, q.Message.Chat.ID, prompt, &telegramMarkup{Inline: [][]telegramButton{{{label, fmt.Sprintf("admin-order-reject-confirm:%d", order)}}}})
	}
	if len(parts) == 2 && parts[0] == "admin-order-reject-confirm" {
		order, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || order < 1 {
			return errInvalid
		}
		if err := (financeStore{shop: b.shop, security: b.admin, capacity: b.capacity}).cancelReservedOrder(ctx, "", order, b.now(), q.From.ID); err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_order_reject_failed", "Order ကို ငြင်းပယ်၍မရပါ။ လုံခြုံစွာ ကြိုတင်နုတ်ယူထားသော Order ကိုသာ ပြန်အမ်းနိုင်ပါသည်။", nil), nil)
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "admin_order_rejected", "Order ကို ငြင်းပယ်ပြီး Customer ပြန်အမ်းငွေကို စီစဉ်ထားပါသည်။", nil), nil)
	}
	if len(parts) == 2 && parts[0] == "plan" {
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id < 1 {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "customer_plan_select_again", "Plan ကို ပြန်ရွေးပါ။", nil), nil)
		}
		var name, gb string
		var days, price, devices int64
		err = b.shop.QueryRowContext(ctx, "SELECT name,quota_gb,validity_days,price_mmk,device_limit FROM shop_plans WHERE id=? AND active=1", id).Scan(&name, &gb, &days, &price, &devices)
		if err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "customer_plan_unavailable", "ဤ Plan ကို အသုံးပြု၍မရတော့ပါ။", nil), nil)
		}
		text := b.template(ctx, "customer_plan_confirm", "ရွေးထားသော Plan\n{name} · {quota} GB · {days} ရက် · {amount} MMK · စက် {devices} လုံး\n\nOrder တင်ရန် ဆက်လုပ်ပါ။", map[string]string{"name": name, "quota": gb, "days": strconv.FormatInt(days, 10), "amount": moneyText(price), "devices": strconv.FormatInt(devices, 10)})
		if m, e := readUnlimitedTerms(ctx, b.shop, "shop_plans", id); e == nil && (m.UnlimitedData || m.UnlimitedValidity) {
			text = b.unlimitedPlanText(name, gb, days, price, devices, m) + "\n\nOrder တင်ရန် ဆက်လုပ်ပါ။"
		}
		label := b.template(ctx, "button_customer_continue", "ဆက်လုပ်ရန်", nil)
		return b.api.sendText(ctx, q.Message.Chat.ID, text, &telegramMarkup{Inline: [][]telegramButton{{{label, fmt.Sprintf("confirm:%d", id)}}}})
	}
	if len(parts) == 2 && parts[0] == "shop-group" {
		group, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || group < 1 || b.capacity == nil {
			return errInvalid
		}
		return b.showGroupPlans(ctx, q.Message.Chat.ID, group)
	}
	if len(parts) == 3 && parts[0] == "group-plan" {
		group, groupErr := strconv.ParseInt(parts[1], 10, 64)
		plan, planErr := strconv.ParseInt(parts[2], 10, 64)
		if groupErr != nil || planErr != nil || group < 1 || plan < 1 || b.capacity == nil {
			return errInvalid
		}
		var name, quota string
		var days, price, devices int64
		err := b.shop.QueryRowContext(ctx, `SELECT gp.name,gp.quota_gb,gp.validity_days,gp.price_mmk,gp.device_limit
			FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id
			WHERE gp.id=? AND gp.group_id=? AND gp.active=1 AND g.status='active'`, plan, group).Scan(&name, &quota, &days, &price, &devices)
		if err != nil {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "customer_plan_unavailable", "ဤ Plan ကို အသုံးပြု၍မရတော့ပါ။", nil), nil)
		}
		text := b.template(ctx, "customer_plan_confirm", "ရွေးထားသော Plan\n{name} · {quota} GB · {days} ရက် · {amount} MMK · စက် {devices} လုံး\n\nOrder တင်ရန် ဆက်လုပ်ပါ။", map[string]string{"name": name, "quota": quota, "days": strconv.FormatInt(days, 10), "amount": moneyText(price), "devices": strconv.FormatInt(devices, 10)})
		if m, e := readUnlimitedTerms(ctx, b.shop, "group_plans", plan); e == nil && (m.UnlimitedData || m.UnlimitedValidity) {
			text = b.unlimitedPlanText(name, quota, days, price, devices, m) + "\n\nOrder တင်ရန် ဆက်လုပ်ပါ။"
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, text, &telegramMarkup{Inline: [][]telegramButton{{{b.template(ctx, "button_customer_continue", "ဆက်လုပ်ရန်", nil), fmt.Sprintf("group-confirm:%d:%d:%d", group, plan, price)}}}})
	}
	if len(parts) == 4 && parts[0] == "group-confirm" {
		group, groupErr := strconv.ParseInt(parts[1], 10, 64)
		plan, planErr := strconv.ParseInt(parts[2], 10, 64)
		price, priceErr := strconv.ParseInt(parts[3], 10, 64)
		if groupErr != nil || planErr != nil || priceErr != nil || group < 1 || plan < 1 || price < 1 || b.capacity == nil || q.Message.ID < 1 {
			return errInvalid
		}
		return b.placeGroupPlanOrder(ctx, q.Message.Chat.ID, q.From.ID, int64(q.Message.ID), group, plan, price)
	}
	if len(parts) == 2 && parts[0] == "pay" {
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id <= 0 {
			return errInvalid
		}
		return b.beginTopup(ctx, updateID, q.Message.Chat.ID, q.From.ID, id)
	}
	if len(parts) == 3 && parts[0] == "topup" {
		if parts[1] != "approve" && parts[1] != "reject" {
			return errInvalid
		}
		id, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || id <= 0 {
			return errInvalid
		}
		return b.resolveTopupTelegram(ctx, q.Message.Chat.ID, q.From.ID, id, parts[1] == "approve")
	}
	if len(parts) == 2 && parts[0] == "confirm" {
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id < 1 {
			return errInvalid
		}
		if b.capacity != nil {
			return b.showCheckoutGroups(ctx, q.Message.Chat.ID, id)
		}
		targets, err := b.eligibleTargets(ctx)
		if err != nil || len(targets) == 0 {
			return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "customer_targets_empty", "လက်ရှိ ရွေးချယ်နိုင်သော Server သို့မဟုတ် Inbound မရှိပါ။ Admin သတ်မှတ်ချက်ကို စစ်ဆေးပါ။", nil), nil)
		}
		if len(targets) == 1 {
			return b.placeOrder(ctx, q.Message.Chat.ID, q.From.ID, updateID, id, targets[0])
		}
		buttons := [][]telegramButton{}
		for _, target := range targets {
			label := b.template(ctx, "customer_target_button", "{panel} · {inbound} · #{inbound_id}", map[string]string{"panel": trimButton(target.panelName), "inbound": trimButton(target.inboundName), "inbound_id": strconv.FormatInt(target.inboundID, 10)})
			buttons = append(buttons, []telegramButton{{label, fmt.Sprintf("target:%d:%d:%d", id, target.panelID, target.inboundID)}})
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "customer_target_prompt", "Server နှင့် Inbound ကို ရွေးပါ။", nil), &telegramMarkup{Inline: buttons})
	}
	if len(parts) == 3 && parts[0] == "checkout-group" {
		plan, pErr := strconv.ParseInt(parts[1], 10, 64)
		group, gErr := strconv.ParseInt(parts[2], 10, 64)
		if pErr != nil || gErr != nil || plan < 1 || group < 1 || q.Message.ID < 1 || b.capacity == nil {
			return errInvalid
		}
		return b.placeOrder(ctx, q.Message.Chat.ID, q.From.ID, int64(q.Message.ID), plan, tgTarget{}, group)
	}
	if len(parts) == 4 && parts[0] == "target" {
		plan, _ := strconv.ParseInt(parts[1], 10, 64)
		if b.capacity != nil {
			return b.showCheckoutGroups(ctx, q.Message.Chat.ID, plan)
		}
		panel, _ := strconv.ParseInt(parts[2], 10, 64)
		inbound, _ := strconv.ParseInt(parts[3], 10, 64)
		targets, err := b.eligibleTargets(ctx)
		if err != nil {
			return err
		}
		for _, target := range targets {
			if target.panelID == panel && target.inboundID == inbound {
				return b.placeOrder(ctx, q.Message.Chat.ID, q.From.ID, updateID, plan, target)
			}
		}
		return b.api.sendText(ctx, q.Message.Chat.ID, b.template(ctx, "customer_target_stale", "ရွေးထားသော Inbound ကို အသုံးမပြုနိုင်တော့ပါ။ Plan ကို ပြန်ရွေးပါ။", nil), nil)
	}
	if len(parts) == 3 && parts[0] == "renew-key" {
		key, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || key < 1 {
			return errInvalid
		}
		return b.showRenewalPlans(ctx, q.Message.Chat.ID, q.From.ID, parts[1], key)
	}
	if len(parts) == 4 && parts[0] == "renew-plan" {
		key, err1 := strconv.ParseInt(parts[2], 10, 64)
		plan, err2 := strconv.ParseInt(parts[3], 10, 64)
		if err1 != nil || err2 != nil || key < 1 || plan < 1 {
			return errInvalid
		}
		return b.requestRenewal(ctx, q.Message.Chat.ID, q.From.ID, parts[1], key, plan)
	}
	if len(parts) == 5 && parts[0] == "renew-group-plan" {
		key, err1 := strconv.ParseInt(parts[2], 10, 64)
		plan, err2 := strconv.ParseInt(parts[3], 10, 64)
		price, err3 := strconv.ParseInt(parts[4], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || key < 1 || plan < 1 || price < 1 || (parts[1] != "order" && parts[1] != "free") {
			return errInvalid
		}
		return b.requestGroupPlanRenewal(ctx, q.Message.Chat.ID, q.From.ID, parts[1], key, plan, price)
	}
	return nil
}

func (b goTelegramBot) showRenewalPlans(ctx context.Context, chat, user int64, kind string, keyID int64) error {
	if kind != "order" && kind != "free" {
		return errInvalid
	}
	query := `SELECT coalesce(o.server_group_id,a.group_id,0) FROM orders o LEFT JOIN panel_group_assignments a ON a.panel_id=o.panel_id WHERE o.id=? AND o.user_id=? AND o.status='completed' AND o.deleted_at IS NULL AND o.client_info IS NOT NULL AND o.panel_id IS NOT NULL AND o.inbound_id IS NOT NULL`
	if kind == "free" {
		query = `SELECT coalesce(g.group_id,a.group_id,0) FROM free_keys f LEFT JOIN free_key_allocation_groups g ON g.free_key_id=f.id LEFT JOIN panel_group_assignments a ON a.panel_id=f.panel_id WHERE f.id=? AND f.user_id=? AND f.deleted_at IS NULL AND f.client_info IS NOT NULL AND f.panel_id IS NOT NULL AND f.inbound_id IS NOT NULL`
	}
	var group int64
	if err := b.shop.QueryRowContext(ctx, query, keyID, user).Scan(&group); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_key_unavailable", "ဤ Key သည် သင့်အကောင့်နှင့် မသက်ဆိုင်ပါ သို့မဟုတ် အသုံးပြု၍မရပါ။", nil), nil)
	}
	if b.capacity != nil {
		if group < 1 {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_plans_empty", "အသုံးပြုနိုင်သော Renewal Plan မရှိသေးပါ။", nil), nil)
		}
		rows, err := b.shop.QueryContext(ctx, `SELECT id,name,quota_gb,validity_days,price_mmk,unlimited_data,unlimited_validity FROM group_plans WHERE group_id=? AND active=1 ORDER BY code,id LIMIT 50`, group)
		if err != nil {
			return err
		}
		defer rows.Close()
		buttons := [][]telegramButton{}
		for rows.Next() {
			var id, days, price int64
			var name, quota string
			var modes unlimitedTerms
			if err := rows.Scan(&id, &name, &quota, &days, &price, &modes.UnlimitedData, &modes.UnlimitedValidity); err != nil {
				return err
			}
			label := b.template(ctx, "customer_renewal_plan_button", "{plan} · {quota} GB · {days} ရက် · {amount} MMK", map[string]string{"plan": trimButton(name), "quota": quota, "days": strconv.FormatInt(days, 10), "amount": moneyText(price)})
			if modes.UnlimitedData || modes.UnlimitedValidity {
				label = b.unlimitedPlanText(trimButton(name), quota, days, price, 0, modes)
			}
			buttons = append(buttons, []telegramButton{{label, fmt.Sprintf("renew-group-plan:%s:%d:%d:%d", kind, keyID, id, price)}})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(buttons) == 0 {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_plans_empty", "အသုံးပြုနိုင်သော Renewal Plan မရှိသေးပါ။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_plan_prompt", "Renewal Plan ကို ရွေးပါ။ Data နှင့် သက်တမ်း သတ်မှတ်ပုံကို Admin အတည်ပြုချိန်တွင် ရွေးချယ်ပါမည်။", nil), &telegramMarkup{Inline: buttons})
	}
	rows, err := b.shop.QueryContext(ctx, "SELECT id,name,quota_gb,validity_days,price_mmk FROM shop_plans WHERE active=1 ORDER BY id LIMIT 20")
	if err != nil {
		return err
	}
	type renewalPlan struct {
		id, days, price int64
		name, quota     string
	}
	plans := []renewalPlan{}
	defer rows.Close()
	buttons := [][]telegramButton{}
	for rows.Next() {
		var item renewalPlan
		if err := rows.Scan(&item.id, &item.name, &item.quota, &item.days, &item.price); err != nil {
			return err
		}
		plans = append(plans, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range plans {
		label := b.template(ctx, "customer_renewal_plan_button", "{plan} · {quota} GB · {days} ရက် · {amount} MMK", map[string]string{"plan": trimButton(item.name), "quota": item.quota, "days": strconv.FormatInt(item.days, 10), "amount": moneyText(item.price)})
		if m, e := readUnlimitedTerms(ctx, b.shop, "shop_plans", item.id); e == nil && (m.UnlimitedData || m.UnlimitedValidity) {
			label = b.unlimitedPlanText(trimButton(item.name), item.quota, item.days, item.price, 0, m)
		}
		buttons = append(buttons, []telegramButton{{label, fmt.Sprintf("renew-plan:%s:%d:%d", kind, keyID, item.id)}})
	}
	if len(buttons) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_plans_empty", "အသုံးပြုနိုင်သော Renewal Plan မရှိသေးပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_plan_prompt", "Renewal Plan ကို ရွေးပါ။ Data နှင့် သက်တမ်း သတ်မှတ်ပုံကို Admin အတည်ပြုချိန်တွင် ရွေးချယ်ပါမည်။", nil), &telegramMarkup{Inline: buttons})
}

func (b goTelegramBot) requestRenewal(ctx context.Context, chat, user int64, kind string, keyID, planID int64) error {
	var renewalID int64
	created := false
	err := financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		var panel, inbound int64
		var raw string
		var keyName string
		query := `SELECT panel_id,inbound_id,client_info,plan FROM orders WHERE id=? AND user_id=? AND status='completed' AND deleted_at IS NULL AND client_info IS NOT NULL AND panel_id IS NOT NULL AND inbound_id IS NOT NULL`
		if kind == "free" {
			query = `SELECT panel_id,inbound_id,client_info,plan FROM free_keys WHERE id=? AND user_id=? AND deleted_at IS NULL AND client_info IS NOT NULL AND panel_id IS NOT NULL AND inbound_id IS NOT NULL`
		}
		if kind != "order" && kind != "free" {
			return errInvalid
		}
		if err := c.QueryRowContext(ctx, query, keyID, user).Scan(&panel, &inbound, &raw, &keyName); err != nil {
			return err
		}
		var info map[string]any
		if json.Unmarshal([]byte(raw), &info) != nil {
			return errInvalid
		}
		email, _ := info["email"].(string)
		if email == "" {
			return errInvalid
		}
		var name, gb string
		var days, price int64
		if err := c.QueryRowContext(ctx, "SELECT name,quota_gb,validity_days,price_mmk FROM shop_plans WHERE id=? AND active=1", planID).Scan(&name, &gb, &days, &price); err != nil {
			return err
		}
		modes, err := readUnlimitedTerms(ctx, c, "shop_plans", planID)
		if err != nil {
			return err
		}
		_, _, err = termValues(gb, days, modes)
		if err != nil {
			return err
		}
		bytes, err := quotaFromGB(gb)
		if err != nil {
			return errInvalid
		}
		if err := c.QueryRowContext(ctx, `SELECT id FROM key_renewals WHERE status IN ('pending','reserved','recovery') AND ((key_kind=? AND key_id=?) OR (panel_id=? AND client_email=? COLLATE NOCASE))`, map[string]string{"order": "o", "free": "f"}[kind], keyID, panel, email).Scan(&renewalID); err == nil {
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		stamp := b.now().UTC().Format(time.RFC3339Nano)
		if err := guardKeyRenewal(ctx, c, kind, keyID, b.now()); err != nil {
			return err
		}
		result, err := c.ExecContext(ctx, `INSERT INTO key_renewals(key_kind,key_id,user_id,panel_id,inbound_id,client_email,plan_id,plan_name,purchased_bytes,duration_days,price_mmk,status,created_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,'pending',?)`, map[string]string{"order": "o", "free": "f"}[kind], keyID, user, panel, inbound, email, planID, name, bytes, days, price, stamp)
		if err != nil {
			return err
		}
		renewalID, err = result.LastInsertId()
		if err != nil {
			return err
		}
		if err = setUnlimitedTerms(ctx, c, "key_renewals", renewalID, modes); err != nil {
			return err
		}
		created = true
		_, err = c.ExecContext(ctx, "INSERT INTO key_renewal_events(renewal_id,action,created_at) VALUES(?,'requested',?)", renewalID, stamp)
		_ = keyName
		return err
	})
	if err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_failed", "သက်တမ်းတိုးတောင်းဆိုမှုကို မသိမ်းနိုင်ပါ။ ဤ Key အတွက် ဆိုင်းငံ့တောင်းဆိုမှု ရှိမရှိ စစ်ဆေးပြီး ပြန်ကြိုးစားပါ။", nil), nil)
	}
	if created {
		_ = b.notifyAdmins(ctx, "renewals", b.template(ctx, "admin_renewal_notice", "Renewal တောင်းဆိုမှု #{renewal_id} · Customer {customer_id} · Key {kind} #{key_id}", map[string]string{"renewal_id": strconv.FormatInt(renewalID, 10), "customer_id": strconv.FormatInt(user, 10), "kind": kind, "key_id": strconv.FormatInt(keyID, 10)}))
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_success", "Renewal တောင်းဆိုမှု #{renewal_id} ပေးပို့ပြီးပါပြီ။ Data quota နှင့် သက်တမ်းတွက်ချက်ပုံကို Admin ရွေးချယ်အတည်ပြုပါမည်။", map[string]string{"renewal_id": strconv.FormatInt(renewalID, 10)}), nil)
}

func (b goTelegramBot) requestGroupPlanRenewal(ctx context.Context, chat, user int64, kind string, keyID, groupPlanID, quotedMMK int64) error {
	renewalID, created, err := requestGroupPlanRenewalRecord(ctx, b.shop, user, kind, keyID, groupPlanID, quotedMMK, b.now())
	if err != nil {
		if errors.Is(err, errConflict) {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_plan_changed", "Plan ပြောင်းလဲသွားပါပြီ။ ပြန်ရွေးချယ်ပါ။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_failed", "သက်တမ်းတိုးတောင်းဆိုမှုကို မသိမ်းနိုင်ပါ။ ဤ Key အတွက် ဆိုင်းငံ့တောင်းဆိုမှု ရှိမရှိ စစ်ဆေးပြီး ပြန်ကြိုးစားပါ။", nil), nil)
	}
	if created {
		_ = b.notifyAdmins(ctx, "renewals", b.template(ctx, "admin_renewal_notice", "Renewal တောင်းဆိုမှု #{renewal_id} · Customer {customer_id} · Key {kind} #{key_id}", map[string]string{"renewal_id": strconv.FormatInt(renewalID, 10), "customer_id": strconv.FormatInt(user, 10), "kind": kind, "key_id": strconv.FormatInt(keyID, 10)}))
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "customer_renewal_success", "Renewal တောင်းဆိုမှု #{renewal_id} ပေးပို့ပြီးပါပြီ။ Data quota နှင့် သက်တမ်းတွက်ချက်ပုံကို Admin ရွေးချယ်အတည်ပြုပါမည်။", map[string]string{"renewal_id": strconv.FormatInt(renewalID, 10)}), nil)
}

type telegramTopupFlow struct {
	AccountID               int64  `json:"account_id"`
	Revision                string `json:"revision"`
	Token                   string `json:"token"`
	Amount                  int64  `json:"amount"`
	CustomerID              int64  `json:"customer_id,omitempty"`
	PlanID                  int64  `json:"plan_id,omitempty"`
	IssueID                 int64  `json:"issue_id,omitempty"`
	PanelID                 int64  `json:"panel_id,omitempty"`
	InboundID               int64  `json:"inbound_id,omitempty"`
	Days                    int64  `json:"days,omitempty"`
	Devices                 int64  `json:"devices,omitempty"`
	Price                   int64  `json:"price_mmk,omitempty"`
	Delta                   int64  `json:"delta_mmk,omitempty"`
	Name                    string `json:"name,omitempty"`
	Username                string `json:"username,omitempty"`
	PlanName                string `json:"plan_name,omitempty"`
	QuotaGB                 string `json:"quota_gb,omitempty"`
	Reason                  string `json:"reason,omitempty"`
	ChargeMode              string `json:"charge_mode,omitempty"`
	Audience                string `json:"audience,omitempty"`
	MediaKind               string `json:"media_kind,omitempty"`
	FileID                  string `json:"file_id,omitempty"`
	FileName                string `json:"file_name,omitempty"`
	FileSize                int64  `json:"file_size,omitempty"`
	AutomationKind          string `json:"automation_kind,omitempty"`
	AutomationKeyKind       string `json:"automation_key_kind,omitempty"`
	AutomationKeyID         int64  `json:"automation_key_id,omitempty"`
	AutomationGroupID       int64  `json:"automation_group_id,omitempty"`
	AutomationGroupPlanID   int64  `json:"automation_group_plan_id,omitempty"`
	AutomationTrigger       string `json:"automation_trigger,omitempty"`
	AutomationTriggerValue  int64  `json:"automation_trigger_value,omitempty"`
	AutomationFrequency     int64  `json:"automation_frequency_minutes,omitempty"`
	AutomationDataPolicy    string `json:"automation_data_policy,omitempty"`
	AutomationTimePolicy    string `json:"automation_time_policy,omitempty"`
	AutomationMaxExecutions int64  `json:"automation_max_executions,omitempty"`
	AutomationSpendingLimit int64  `json:"automation_spending_limit_mmk,omitempty"`
}

func (b goTelegramBot) saveFlow(ctx context.Context, user int64, flow string, payload telegramTopupFlow) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = b.shop.ExecContext(ctx, `INSERT INTO go_telegram_flows(telegram_id,flow,payload_json,updated_at) VALUES(?,?,?,?) ON CONFLICT(telegram_id) DO UPDATE SET flow=excluded.flow,payload_json=excluded.payload_json,updated_at=excluded.updated_at`, user, flow, string(raw), b.now().UTC().Format(time.RFC3339Nano))
	return err
}
func (b goTelegramBot) clearFlow(ctx context.Context, user int64) error {
	_, err := b.shop.ExecContext(ctx, "DELETE FROM go_telegram_flows WHERE telegram_id=?", user)
	return err
}
func (b goTelegramBot) beginTopup(ctx context.Context, updateID, chat, user, accountID int64) error {
	var name, number, instructions string
	var qr []byte
	if err := b.shop.QueryRowContext(ctx, "SELECT name,account_number,instructions,coalesce(qr_png,X'') FROM kbzpay_accounts WHERE id=? AND active=1", accountID).Scan(&name, &number, &instructions, &qr); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "topup_account_unavailable", "ဤငွေပေးချေမှုအကောင့်ကို အသုံးပြု၍မရတော့ပါ။", nil), nil)
	}
	var revision string // The same stable digest is rechecked when the receipt arrives.
	revision = paymentRevisionGo(accountID, name, number, instructions, qr)
	flow := telegramTopupFlow{AccountID: accountID, Revision: revision, Token: fmt.Sprintf("telegram-topup:%d:%d", user, updateID)}
	if err := b.saveFlow(ctx, user, "amount", flow); err != nil {
		return err
	}
	if len(qr) > 0 {
		caption := b.template(ctx, "payment_qr_caption", "{account_name} · KBZPay QR", map[string]string{"account_name": name})
		if err := b.api.sendPhotoBytes(ctx, chat, qr, caption); err != nil {
			return err
		}
	}
	text := b.template(ctx, "payment_account_details_prompt", "{account_name}\nအကောင့်: {account_number}\n{instructions}\n\nဖြည့်မည့် MMK ပမာဏကို ပို့ပါ။ အနည်းဆုံး {minimum} MMK ဖြစ်ရပါမည်။", map[string]string{"account_name": name, "account_number": number, "instructions": instructions, "minimum": moneyText(1000)})
	return b.api.sendText(ctx, chat, text, nil)
}
func paymentRevisionGo(id int64, name, number, instructions string, qr []byte) string {
	digest := sha256.Sum256(qr)
	encoded, _ := json.Marshal([]any{id, name, number, instructions, hex.EncodeToString(digest[:])})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
func (b goTelegramBot) handleCustomerFlow(ctx context.Context, updateID int64, m telegramMessage) (bool, error) {
	var name string
	var raw string
	err := b.shop.QueryRowContext(ctx, "SELECT flow,payload_json FROM go_telegram_flows WHERE telegram_id=?", m.From.ID).Scan(&name, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	var flow telegramTopupFlow
	if json.Unmarshal([]byte(raw), &flow) != nil {
		return true, b.clearFlow(ctx, m.From.ID)
	}
	if name == "support-reply" {
		kind, body, fileID, fileName, fileSize := supportMediaFromMessage(m)
		if kind == "" {
			return true, b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "support_reply_media_invalid", "Reply အဖြစ် စာသား သို့မဟုတ် photo/document/video/voice ပို့ပါ။", nil), nil)
		}
		err := b.saveAndSendSupportReply(ctx, m.From.ID, updateID, flow.CustomerID, kind, body, fileID, fileName, fileSize)
		if err == nil {
			_ = b.clearFlow(ctx, m.From.ID)
		}
		return true, err
	}
	if name == "broadcast-compose" {
		if _, err := b.admin.authorizeTelegram(ctx, m.From.ID, "broadcast"); err != nil {
			_ = b.clearFlow(ctx, m.From.ID)
			return true, b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "broadcast_permission_revoked", "Broadcast လုပ်ပိုင်ခွင့် မရှိတော့ပါ။", nil), nil)
		}
		kind, body, fileID, fileName, fileSize := supportMediaFromMessage(m)
		if kind == "" {
			return true, b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "broadcast_content_prompt", "Broadcast စာသား သို့မဟုတ် ပံ့ပိုးထားသော media ပို့ပါ။", nil), nil)
		}
		flow.MediaKind, flow.Name, flow.FileID, flow.FileName, flow.FileSize = kind, body, fileID, fileName, fileSize
		return true, b.previewBroadcast(ctx, m.Chat.ID, m.From.ID, flow)
	}
	if name == "amount" {
		amountText := strings.ReplaceAll(strings.TrimSpace(m.Text), ",", "")
		amount, parseErr := strconv.ParseInt(amountText, 10, 64)
		if parseErr != nil || amount < 1000 || amount > math.MaxInt64/2 {
			return true, b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "topup_amount_invalid", "မှန်ကန်သော MMK ပမာဏ ထည့်ပါ။ အနည်းဆုံး 1,000 MMK ဖြစ်ရပါမည်။", nil), nil)
		}
		flow.Amount = amount
		var accountName, accountNumber, instructions string
		if err := b.shop.QueryRowContext(ctx, "SELECT name,account_number,instructions FROM kbzpay_accounts WHERE id=? AND active=1", flow.AccountID).Scan(&accountName, &accountNumber, &instructions); err != nil {
			return true, b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "topup_account_refresh", "ငွေပေးချေမှုအကောင့်ကို အသုံးပြု၍မရတော့ပါ။ ပြန်ရွေးချယ်ပါ။", nil), nil)
		}
		if err := b.saveFlow(ctx, m.From.ID, "proof", flow); err != nil {
			return true, err
		}
		instructionsText := b.template(ctx, "payment_instructions", "KBZPay · {account_name}\nအကောင့်: {account_number}\nပမာဏ: {amount} MMK\n{instructions}\n\nငွေလွှဲပြီးနောက် Screenshot ကို ဒီ Chat ထဲသို့ ဓာတ်ပုံပို့ပါ။", map[string]string{"account_name": accountName, "account_number": accountNumber, "amount": moneyText(amount), "instructions": instructions})
		return true, b.api.sendText(ctx, m.Chat.ID, instructionsText, nil)
	}
	if name == "proof" {
		if len(m.Photo) == 0 {
			return true, b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "topup_proof_prompt", "ငွေလွှဲအထောက်အထားအဖြစ် ဓာတ်ပုံပို့ပါ။", nil), nil)
		}
		file := m.Photo[len(m.Photo)-1]
		topup, account, err := b.createTopup(ctx, m.From.ID, flow, file.ID)
		if err != nil {
			return true, b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "topup_account_changed", "ငွေပေးချေမှုအကောင့် ပြောင်းလဲသွားပါပြီ။ အကောင့်ကို ပြန်ရွေးပြီး ဆက်လုပ်ပါ။", nil), nil)
		}
		approveLabel := b.template(ctx, "button_topup_approve", "အတည်ပြုရန်", nil)
		rejectLabel := b.template(ctx, "button_topup_reject", "ပယ်ချရန်", nil)
		markup := &telegramMarkup{Inline: [][]telegramButton{{{approveLabel, fmt.Sprintf("topup:approve:%d", topup)}, {rejectLabel, fmt.Sprintf("topup:reject:%d", topup)}}}}
		notifyText := b.template(ctx, "admin_topup_notice", "KBZPay ငွေဖြည့်တောင်းဆိုမှု #{topup_id} · Customer {customer_id} · {amount} MMK · {account}", map[string]string{"topup_id": strconv.FormatInt(topup, 10), "customer_id": strconv.FormatInt(m.From.ID, 10), "amount": moneyText(flow.Amount), "account": account})
		if err := b.notifyTopupAdmins(ctx, file.ID, notifyText, markup); err != nil {
			return true, err
		}
		_ = b.clearFlow(ctx, m.From.ID)
		return true, b.api.sendText(ctx, m.Chat.ID, b.template(ctx, "topup_received", "ငွေဖြည့်တောင်းဆိုမှု #{topup_id} လက်ခံရရှိပါသည်။ Admin အတည်ပြုပြီးနောက် Wallet ထဲသို့ ထည့်ပေးပါမည်။", map[string]string{"topup_id": strconv.FormatInt(topup, 10)}), nil)
	}
	return false, nil
}
func (b goTelegramBot) createTopup(ctx context.Context, user int64, flow telegramTopupFlow, fileID string) (int64, string, error) {
	var topup int64
	var accountName string
	err := financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		var name, number, instructions string
		var qr []byte
		if err := c.QueryRowContext(ctx, "SELECT name,account_number,instructions,coalesce(qr_png,X'') FROM kbzpay_accounts WHERE id=? AND active=1", flow.AccountID).Scan(&name, &number, &instructions, &qr); err != nil {
			return err
		}
		if paymentRevisionGo(flow.AccountID, name, number, instructions, qr) != flow.Revision {
			return errConflict
		}
		result, err := c.ExecContext(ctx, `INSERT INTO topups(user_id,amount,proof_file,created,payment_account_id,payment_account_name,payment_account_number,checkout_token) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(checkout_token) DO NOTHING`, user, flow.Amount, fileID, b.now().UTC().Format(time.RFC3339Nano), flow.AccountID, name, number, flow.Token)
		if err != nil {
			return err
		}
		topup, _ = result.LastInsertId()
		if topup == 0 {
			if err := c.QueryRowContext(ctx, "SELECT id FROM topups WHERE checkout_token=?", flow.Token).Scan(&topup); err != nil {
				return err
			}
		}
		accountName = name
		return nil
	})
	return topup, accountName, err
}
func (b goTelegramBot) notifyTopupAdmins(ctx context.Context, fileID, caption string, markup *telegramMarkup) error {
	rows, err := b.admin.db.QueryContext(ctx, "SELECT telegram_id FROM admin_accounts WHERE active=1 AND telegram_id IS NOT NULL ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if _, err := b.admin.authorizeTelegram(ctx, id, "payments"); err == nil {
			if err := b.queueAdminNotification(ctx, id, "payments", caption); err != nil {
				return err
			}
			_ = b.api.sendPhotoFile(ctx, id, fileID, caption, markup)
		}
	}
	return rows.Err()
}
func (b goTelegramBot) resolveTopupTelegram(ctx context.Context, chat, telegramID, topupID int64, approve bool) error {
	actor, err := b.admin.authorizeTelegram(ctx, telegramID, "payments")
	if err != nil {
		return nil
	}
	decision := "rejected"
	if approve {
		decision = "approved"
	}
	var customer, amount int64
	err = financeTransaction(ctx, b.shop, func(c *sql.Conn) error {
		var status string
		if err := c.QueryRowContext(ctx, "SELECT user_id,amount,status FROM topups WHERE id=?", topupID).Scan(&customer, &amount, &status); err != nil {
			return err
		}
		if status == decision {
			return nil
		}
		if status != "pending" || amount <= 0 {
			return errConflict
		}
		stamp := b.now().UTC().Format(time.RFC3339Nano)
		var ledger any
		if approve {
			entry, err := changeWallet(ctx, c, customer, amount, telegramID, "KBZPay top-up approved", stamp)
			if err != nil {
				return err
			}
			ledger = entry
		}
		res, err := c.ExecContext(ctx, "UPDATE topups SET status=? WHERE id=? AND status='pending'", decision, topupID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return errConflict
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO go_financial_actions VALUES(?,?,?,?,?,?,?,?)", fmt.Sprintf("topup:%d", topupID), "topup", topupID, actor.ID, amount, decision, stamp, ledger); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, "INSERT INTO go_financial_notifications(action_id,customer_id,kind,created_at) VALUES(?,?,?,?)", fmt.Sprintf("topup:%d", topupID), customer, decision, stamp)
		return err
	})
	if err != nil {
		return err
	}
	return nil
}

type tgTarget struct {
	panelID, inboundID     int64
	panelName, inboundName string
	clientCount            *int
}

func (b goTelegramBot) eligibleTargets(ctx context.Context) ([]tgTarget, error) {
	rows, err := b.shop.QueryContext(ctx, "SELECT id,name,enabled FROM panels WHERE enabled=1 ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	targets := []tgTarget{}
	for rows.Next() {
		var id int64
		var name string
		var enabled bool
		if err := rows.Scan(&id, &name, &enabled); err != nil {
			return nil, err
		}
		client, err := b.cache.get(ctx, b.panels, id)
		if err != nil || client.access.Mode != "bearer" {
			continue
		}
		readCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		inbounds, err := client.inbounds(readCtx)
		cancel()
		if err != nil {
			continue
		}
		for _, in := range inbounds {
			if !in.Enabled || (in.Protocol != "vless" && in.Protocol != "vmess") {
				continue
			}
			var detail protocolPanel
			readCtx, cancel = context.WithTimeout(ctx, 4*time.Second)
			err = client.getInbound(readCtx, in.ID, &detail)
			cancel()
			if err != nil || (detail.NodeID != nil && *detail.NodeID != 0) {
				continue
			}
			targets = append(targets, tgTarget{panelID: id, inboundID: in.ID, panelName: name, inboundName: in.Name, clientCount: in.TotalClients})
		}
	}
	return targets, rows.Err()
}
func (b goTelegramBot) showCheckoutGroups(ctx context.Context, chat, plan int64) error {
	rows, err := b.shop.QueryContext(ctx, "SELECT id,display_name FROM server_groups WHERE status='active' ORDER BY priority,stable_id")
	if err != nil {
		return err
	}
	defer rows.Close()
	var buttons [][]telegramButton
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		buttons = append(buttons, []telegramButton{{trimButton(name), fmt.Sprintf("checkout-group:%d:%d", plan, id)}})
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

func (b goTelegramBot) placeOrder(ctx context.Context, chat, user int64, updateID, plan int64, target tgTarget, groups ...int64) error {
	var price int64
	if err := b.shop.QueryRowContext(ctx, "SELECT price_mmk FROM shop_plans WHERE id=? AND active=1", plan).Scan(&price); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_plan_changed", "Plan ပြောင်းလဲသွားပါပြီ။ ပြန်ရွေးချယ်ပါ။", nil), nil)
	}
	key := fmt.Sprintf("telegram:%d:%d", user, updateID)
	store := financeStore{shop: b.shop, security: b.admin, capacity: b.capacity}
	var order int64
	var err error
	if len(groups) > 0 {
		key = fmt.Sprintf("telegram-group:%d:%d:%d", user, chat, updateID)
		order, err = store.checkoutGroup(ctx, user, plan, price, groups[0], key, b.now())
		if err == nil {
			err = b.shop.QueryRowContext(ctx, `SELECT p.name,o.inbound_id FROM go_provisioning_operations o
				JOIN panels p ON p.id=o.panel_id WHERE o.order_id=?`, order).Scan(&target.panelName, &target.inboundID)
		}
	} else {
		order, err = store.checkoutTargeted(ctx, user, plan, price, key, target.panelID, target.inboundID, b.now())
	}
	if err != nil {
		if errors.Is(err, errFunds) {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_wallet_insufficient", "Wallet လက်ကျန်မလုံလောက်ပါ။ ငွေဖြည့်ပြီး ပြန်ကြိုးစားပါ။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_order_failed", "Order ကို ယခုမတင်နိုင်ပါ။ Wallet ထပ်မံကောက်ခံခြင်းမရှိစေရန် Admin ကို ဆက်သွယ်ပါ။", nil), nil)
	}
	return b.sendOrderPlaced(ctx, chat, user, order, target)
}

func (b goTelegramBot) placeGroupPlanOrder(ctx context.Context, chat, user, updateID, group, groupPlan, quotedMMK int64) error {
	key := fmt.Sprintf("telegram-group-plan:%d:%d:%d", user, chat, updateID)
	store := financeStore{shop: b.shop, security: b.admin, capacity: b.capacity}
	order, err := store.checkoutGroupPlan(ctx, user, groupPlan, group, quotedMMK, key, b.now())
	if err != nil {
		if errors.Is(err, errFunds) {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_wallet_insufficient", "Wallet လက်ကျန်မလုံလောက်ပါ။ ငွေဖြည့်ပြီး ပြန်ကြိုးစားပါ။", nil), nil)
		}
		if errors.Is(err, errConflict) || errors.Is(err, sql.ErrNoRows) {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_plan_changed", "Plan ပြောင်းလဲသွားပါပြီ။ ပြန်ရွေးချယ်ပါ။", nil), nil)
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_order_failed", "Order ကို ယခုမတင်နိုင်ပါ။ Wallet ထပ်မံကောက်ခံခြင်းမရှိစေရန် Admin ကို ဆက်သွယ်ပါ။", nil), nil)
	}
	var target tgTarget
	if err := b.shop.QueryRowContext(ctx, `SELECT p.name,o.inbound_id FROM go_provisioning_operations o JOIN panels p ON p.id=o.panel_id WHERE o.order_id=?`, order).Scan(&target.panelName, &target.inboundID); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "customer_order_failed", "Order ကို ယခုမတင်နိုင်ပါ။ Wallet ထပ်မံကောက်ခံခြင်းမရှိစေရန် Admin ကို ဆက်သွယ်ပါ။", nil), nil)
	}
	return b.sendOrderPlaced(ctx, chat, user, order, target)
}

func (b goTelegramBot) sendOrderPlaced(ctx context.Context, chat, user, order int64, target tgTarget) error {
	adminNotice := b.template(ctx, "admin_order_notice", "Order အသစ် #{order_id} · Customer {customer_id} · {panel} / Inbound {inbound_id} · Admin Web App တွင် Provision ပြုလုပ်ပါ။", map[string]string{"order_id": strconv.FormatInt(order, 10), "customer_id": strconv.FormatInt(user, 10), "panel": target.panelName, "inbound_id": strconv.FormatInt(target.inboundID, 10)})
	if err := b.notifyAdmins(ctx, "keys", adminNotice); err != nil {
		return err
	}
	var name, quota string
	var days, devices, amount, balance int64
	if err := b.shop.QueryRowContext(ctx, "SELECT plan,quota_gb,validity_days,device_limit,amount FROM orders WHERE id=? AND user_id=?", order, user).Scan(&name, &quota, &days, &devices, &amount); err != nil {
		return err
	}
	_ = b.shop.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=?", user).Scan(&balance)
	terms := b.template(ctx, "customer_order_plan_summary", "{name} · {quota} GB · {days} ရက် · {devices} စက်", map[string]string{"name": name, "quota": quota, "days": strconv.FormatInt(days, 10), "devices": strconv.FormatInt(devices, 10)})
	text := b.template(ctx, "order_placed", "အော်ဒါ #{order_id} လက်ခံရရှိပါသည်။\n{plan}\n{payment}\nWallet လက်ကျန်: {balance}\nAdmin အတည်ပြုပြီးနောက် Key ပို့ပေးပါမည်။", map[string]string{"order_id": strconv.FormatInt(order, 10), "plan": terms, "payment": moneyText(amount) + " MMK", "balance": moneyText(balance) + " MMK"})
	return b.api.sendText(ctx, chat, text, b.keyboard(ctx, user))
}
func (b goTelegramBot) notifyAdmins(ctx context.Context, permission, text string) error {
	if b.admin.db == nil {
		return errors.New("admin account database unavailable")
	}
	rows, err := b.admin.db.QueryContext(ctx, "SELECT telegram_id FROM admin_accounts WHERE active=1 AND telegram_id IS NOT NULL ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if _, err := b.admin.authorizeTelegram(ctx, id, permission); err == nil {
			if err := b.queueAdminNotification(ctx, id, permission, text); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

func (b goTelegramBot) queueAdminNotification(ctx context.Context, recipient int64, permission, text string) error {
	if recipient <= 0 || len(text) == 0 || len(text) > 4000 {
		return errInvalid
	}
	id := fmt.Sprintf("tgadmin:%s:%d:%s", permission, recipient, hashText(text)[:32])
	_, err := b.shop.ExecContext(ctx, `INSERT OR IGNORE INTO go_notification_outbox(id,recipient_telegram_id,kind,body,created_at,next_attempt_at)
 VALUES(?,?,?,?,?,'')`, id, recipient, "telegram_admin:"+permission, text, b.now().UTC().Format(time.RFC3339Nano))
	return err
}

func moneyText(value int64) string {
	raw := strconv.FormatInt(value, 10)
	for i := len(raw) - 3; i > 0; i -= 3 {
		raw = raw[:i] + "," + raw[i:]
	}
	return raw
}

func moneyMagnitude(value int64) string {
	if value == math.MinInt64 {
		return "9,223,372,036,854,775,808"
	}
	if value < 0 {
		return moneyText(-value)
	}
	return moneyText(value)
}
func trimButton(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 42 {
		value = value[:42]
	}
	return value
}
func telegramPaymentRevision(id int64, name, number, instructions string, qr []byte) string {
	digest := sha256.Sum256(qr)
	value := fmt.Sprintf("%d\x00%s\x00%s\x00%s\x00%x", id, name, number, instructions, digest)
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (b goTelegramBot) unlimitedPlanText(name, quota string, days, price, devices int64, m unlimitedTerms) string {
	data := quota + " GB"
	validity := strconv.FormatInt(days, 10) + " ရက်"
	if m.UnlimitedData {
		data = "အကန့်အသတ်မရှိ (Data)"
	}
	if m.UnlimitedValidity {
		validity = "အကန့်အသတ်မရှိ (သက်တမ်း)"
	}
	text := fmt.Sprintf("%s · %s · %s · %s MMK", name, data, validity, moneyText(price))
	if devices > 0 {
		text += fmt.Sprintf(" · စက် %d လုံး", devices)
	}
	return text
}
