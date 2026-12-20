package main

import (
	"context"
	"database/sql"
	"errors"
)

const telegramShopDDL = `CREATE TABLE IF NOT EXISTS go_telegram_runtime (
    id INTEGER PRIMARY KEY CHECK(id=1), update_offset INTEGER NOT NULL DEFAULT 0 CHECK(update_offset>=0));
INSERT INTO go_telegram_runtime(id,update_offset) VALUES(1,0) ON CONFLICT(id) DO NOTHING;
CREATE TABLE IF NOT EXISTS go_telegram_flows (
    telegram_id INTEGER PRIMARY KEY CHECK(telegram_id>0), flow TEXT NOT NULL,
    payload_json TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS support_conversations (
    customer_id INTEGER PRIMARY KEY CHECK(customer_id>0), created_at TEXT NOT NULL,
    last_message_id INTEGER NOT NULL DEFAULT 0, last_incoming_id INTEGER NOT NULL DEFAULT 0,
    read_through_id INTEGER NOT NULL DEFAULT 0, claimed_by INTEGER, claimed_username TEXT);
CREATE TABLE IF NOT EXISTS support_messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    customer_id INTEGER NOT NULL REFERENCES support_conversations(customer_id),
    direction TEXT NOT NULL CHECK(direction IN ('incoming','outgoing')),
    kind TEXT NOT NULL CHECK(kind IN ('text','photo','document','video','voice')),
    body TEXT NOT NULL, telegram_file_id TEXT, file_name TEXT, file_size INTEGER,
    telegram_message_id INTEGER, created_at TEXT NOT NULL,
    delivery TEXT NOT NULL CHECK(delivery IN ('received','sending','sent','failed','unconfirmed')),
    reply_nonce TEXT UNIQUE, actor_id INTEGER, actor_username TEXT, actor_role TEXT, seen_incoming_id INTEGER,
    UNIQUE(customer_id,telegram_message_id));
CREATE INDEX IF NOT EXISTS support_messages_by_customer ON support_messages(customer_id,id);
CREATE UNIQUE INDEX IF NOT EXISTS support_one_pending_send ON support_messages(customer_id) WHERE delivery='sending';
CREATE TABLE IF NOT EXISTS support_events (
    id INTEGER PRIMARY KEY, customer_id INTEGER NOT NULL REFERENCES support_conversations(customer_id),
    message_id INTEGER REFERENCES support_messages(id), action TEXT NOT NULL,
    actor_id INTEGER NOT NULL, actor_username TEXT NOT NULL, actor_role TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS support_events_by_customer ON support_events(customer_id,id);`

const telegramManualIssueDDL = `CREATE TABLE IF NOT EXISTS manual_key_issues (
    id INTEGER PRIMARY KEY, nonce TEXT NOT NULL UNIQUE, actor_id INTEGER NOT NULL,
    quote TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'draft'
        CHECK(status IN ('draft','reserved','uncertain','issued','cancelled')),
    order_id INTEGER UNIQUE, delivered_at TEXT, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS manual_key_issue_audit (
    id INTEGER PRIMARY KEY, issue_id INTEGER NOT NULL REFERENCES manual_key_issues(id),
    actor_id INTEGER NOT NULL, actor_role TEXT NOT NULL, actor_username TEXT NOT NULL,
    action TEXT NOT NULL, created_at TEXT NOT NULL);`

const telegramFreeKeyDDL = `CREATE TABLE IF NOT EXISTS go_free_key_operations (
    operation_id TEXT PRIMARY KEY, code TEXT NOT NULL UNIQUE,
    free_key_id INTEGER NOT NULL UNIQUE REFERENCES free_keys(id),
    customer_id INTEGER NOT NULL, client_id TEXT NOT NULL UNIQUE,
    client_email TEXT NOT NULL, subscription_id TEXT NOT NULL,
    panel_id INTEGER NOT NULL, inbound_id INTEGER NOT NULL, expiry_ms INTEGER NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('reserved','working','unknown','completed','failed')),
    updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS go_redeem_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT, code TEXT NOT NULL,
    free_key_id INTEGER NOT NULL, customer_id INTEGER NOT NULL,
    action TEXT NOT NULL CHECK(action IN ('created','claimed','completed','reconciled','rejected','activated','deactivated','configured')),
    created_at TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS go_redeem_events_customer ON go_redeem_events(customer_id,id);
ALTER TABLE redeem_codes ADD COLUMN is_active INTEGER NOT NULL DEFAULT 1 CHECK(is_active IN (0,1));
ALTER TABLE redeem_codes ADD COLUMN expires_at TEXT;
ALTER TABLE redeem_codes ADD COLUMN usage_limit INTEGER NOT NULL DEFAULT 1 CHECK(usage_limit>=1);
ALTER TABLE redeem_codes ADD COLUMN use_count INTEGER NOT NULL DEFAULT 0 CHECK(use_count>=0);
CREATE INDEX IF NOT EXISTS redeem_codes_active ON redeem_codes(is_active,expires_at);`

const telegramOperationsDDL = `CREATE TABLE IF NOT EXISTS go_telegram_broadcasts (
    id TEXT PRIMARY KEY, actor_account_id INTEGER NOT NULL, actor_telegram_id INTEGER NOT NULL,
    audience TEXT NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('text','photo','document','video','voice')),
    body TEXT NOT NULL, file_id TEXT, status TEXT NOT NULL CHECK(status IN ('queued','sending','completed','partial','cancelled')),
    created_at TEXT NOT NULL, confirmed_at TEXT NOT NULL, completed_at TEXT);
CREATE TABLE IF NOT EXISTS go_telegram_broadcast_recipients (
    broadcast_id TEXT NOT NULL REFERENCES go_telegram_broadcasts(id) ON DELETE CASCADE,
    customer_id INTEGER NOT NULL, state TEXT NOT NULL CHECK(state IN ('pending','sending','sent','failed','unconfirmed','cancelled')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK(attempts>=0), next_attempt_at TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL, PRIMARY KEY(broadcast_id,customer_id));
CREATE INDEX IF NOT EXISTS go_broadcast_pending ON go_telegram_broadcast_recipients(state,next_attempt_at,broadcast_id,customer_id);
CREATE TABLE IF NOT EXISTS go_telegram_reminder_state (
    key_kind TEXT NOT NULL CHECK(key_kind IN ('o','f')), key_id INTEGER NOT NULL,
    event TEXT NOT NULL CHECK(event IN ('expiry','expired','low_quota')),
    last_notice_at TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', PRIMARY KEY(key_kind,key_id,event));`

func migrateTelegram(ctx context.Context, shop *sql.DB) error {
	if err := migrateTelegramVersion(ctx, shop, 8); err != nil {
		return err
	}
	if err := migrateTelegramVersion(ctx, shop, 9); err != nil {
		return err
	}
	if err := migrateTelegramVersion(ctx, shop, 10); err != nil {
		return err
	}
	return seedTelegramTemplateDefaults(ctx, shop)
}

func seedTelegramTemplateDefaults(ctx context.Context, shop *sql.DB) error {
	defaults := map[string]string{
		"button_buy": "🛍 အစီအစဉ်များ", "button_balance": "💰 လက်ကျန်", "button_topup": "💳 ငွေဖြည့်ရန်",
		"button_my_keys": "🔑 My Keys", "button_order_history": "📜 မှတ်တမ်း", "button_renew": "🔄 သက်တမ်းတိုး",
		"button_support": "💬 အကူအညီ", "button_admin": "⚙️ Admin", "button_open_shop": "🛍 Open Shop",
		"button_select": "ရွေးရန် · {name}", "button_pay_account": "ငွေပေးချေမှုအကောင့် · {name}",
		"button_renew_plan": "သက်တမ်းတိုး · {plan}", "button_confirm": "အတည်ပြုရန်", "button_cancel": "မလုပ်တော့ပါ",
		"button_confirm_send": "အတည်ပြုပြီး ပို့ရန်", "button_confirm_adjustment": "အပြောင်းအလဲကို အတည်ပြုရန်",
		"button_confirm_issue": "Key ထုတ်ပေးရန် အတည်ပြုရန်", "button_reconcile_issue": "ရလဒ်ပြန်စစ်ရန်",
		"button_admin_orders": "ဆိုင်းငံ့အော်ဒါများ", "button_admin_manual_key": "ကိုယ်တိုင် Key ထုတ်ရန်",
		"button_admin_redeem": "Redeem Code များ", "button_admin_free_history": "Free Key မှတ်တမ်း",
		"button_admin_wallet": "Wallet ပြင်ဆင်ရန်", "button_admin_pause": "Customer ခေတ္တပိတ်ရန်",
		"button_admin_support": "Support Reply", "button_admin_broadcast": "Broadcast / Maintenance",
		"button_admin_web":              "Admin Web App",
		"telegram_permission_denied":    "ဤလုပ်ဆောင်ချက်အတွက် ခွင့်ပြုချက်မရှိပါ။",
		"broadcast_usage":               "အသုံးပြုပုံ: /broadcast all [စာသား] သို့မဟုတ် /broadcast [customer ID များ] [စာသား]",
		"broadcast_audience_invalid":    "Audience ကို all သို့မဟုတ် customer Telegram ID 100 ခုအထိ comma ဖြင့်ထည့်ပါ။",
		"broadcast_content_prompt":      "Broadcast စာသား သို့မဟုတ် ဓာတ်ပုံ၊ document၊ video၊ voice ပို့ပါ။ Preview ပြပြီးမှ အတည်ပြုနိုင်ပါသည်။",
		"broadcast_no_recipients":       "ရွေးထားသော audience တွင် ပို့နိုင်သော customer မရှိပါ။",
		"broadcast_content_invalid":     "Broadcast စာသား သို့မဟုတ် media caption မမှန်ပါ။",
		"broadcast_status_empty":        "Broadcast မရှိသေးပါ။",
		"broadcast_status_header":       "နောက်ဆုံး Broadcast 10 ခု",
		"broadcast_status_row":          "{id} · {status} · ပို့ပြီး {sent}/{total} · မအောင်မြင်/မသေချာ {failed} · ကျန် {pending}",
		"broadcast_cancel_prompt":       "ဆိုင်းငံ့နေသော လက်ခံသူများကိုသာ ပယ်ဖျက်မည်။ ပို့နေသောစာကို ပြန်ရုပ်သိမ်း၍မရပါ။ အတည်ပြုပါ။",
		"broadcast_cancel_button":       "ဆိုင်းငံ့စာများ ပယ်ဖျက်ရန်",
		"maintenance_usage":             "အသုံးပြုပုံ: /maintenance on သို့မဟုတ် /maintenance off",
		"maintenance_confirm":           "Maintenance ကို {state} ပြောင်းမည်။ Customer Telegram နှင့် Mini App API အသစ်များ ခေတ္တပိတ်မည်။ အတည်ပြုပါ။",
		"redeem_unusable_contact_admin": "ဤ Redeem Code ကို အသုံးမပြုနိုင်ပါ။ Admin ထံ ဆက်သွယ်ပါ။",
		"redeem_unusable":               "ဤ Redeem Code ကို အသုံးမပြုနိုင်ပါ။",
		"redeem_already_used":           "ဤ Redeem Code ကို အသုံးပြုပြီးပါပြီ။ Key ကို /keys မှ ကြည့်နိုင်ပါသည်။",
		"free_key_pending":              "သင့် Free Key ကို ထုတ်ပေးနေဆဲဖြစ်ပါသည်။ ခဏအကြာ /keys ကိုစစ်ပါ။",
		"free_key_not_found_panel":      "Panel တွင် Key မတွေ့သေးပါ။ Admin ကို ဆက်သွယ်ပါ။",
		"redeem_config_usage":           "Code တစ်ခုကို တစ်ကြိမ်သာ အသုံးပြုနိုင်သည်။ သက်တမ်းကုန်ရက်ကို RFC3339 UTC သို့မဟုတ် none ဖြင့်ထည့်ပါ။",
		"redeem_config_saved":           "Redeem code သတ်မှတ်ချက်ကို သိမ်းပြီးပါပြီ။",
		"redeem_usage":                  "Code: /redeem [code]. Admin batch: /redeem GENERATED [jp|sg] [days]. Manage: /redeem MANAGE.",
		"redeem_region_invalid":         "JP သို့မဟုတ် SG ကိုရွေးပြီး ရက်ကို 1 မှ 3650 အတွင်း ထည့်ပါ။",
		"redeem_target_missing":         "အသုံးပြုနိုင်သော Panel သို့မဟုတ် Inbound မရှိပါ။",
		"redeem_batch_preview":          "Free Key batch ကြိုတင်ကြည့်ရန်\nPlan: {plan}\nသက်တမ်း: {days} ရက်\nCode: 5 ခု\nCode တစ်ခုလျှင်: 1 ကြိမ်\nသက်တမ်းကုန်ရက်: မသတ်မှတ်\nPanel နှင့် Inbound ကိုရွေးပါ။",
		"redeem_batch_button":           "Code ၅ ခု ဖန်တီးရန်",
		"redeem_target_button":          "{panel} · {inbound}",
		"redeem_batch_confirm":          "အတည်ပြုရန်: {plan} · {days} ရက် · Code ၅ ခု · {panel} / {inbound}",
		"redeem_created_list":           "ဖန်တီးပြီးသော Redeem Code များ (တစ်ခုလျှင် တစ်ကြိမ်သာ):\n{codes}",
		"redeem_toggle_button_enable":   "ဖွင့်ရန်", "redeem_toggle_button_disable": "ပိတ်ရန်",
		"redeem_toggle_failed":         "အသုံးပြုပြီးသော Code ကို ပိတ်/ဖွင့်၍မရပါ။",
		"redeem_batch_create_failed":   "Redeem batch မဖန်တီးနိုင်ပါ။ Permission သို့မဟုတ် target ကိုစစ်ပါ။",
		"redeem_history_empty":         "Redeem မှတ်တမ်း မရှိသေးပါ။",
		"support_reply_usage":          "အသုံးပြုပုံ: /reply [customer Telegram ID] [စာသား]",
		"support_customer_id_invalid":  "Customer Telegram ID မမှန်ပါ။",
		"support_permission_missing":   "Support ခွင့်ပြုချက် မရှိပါ။",
		"support_reply_prompt":         "စာသား သို့မဟုတ် photo/document/video/voice ပို့ပါ။ ပယ်ဖျက်ရန် /cancel ပို့ပါ။",
		"support_update_duplicate":     "ဤ Telegram update ကို လုပ်ဆောင်ပြီး သို့မဟုတ် စောင့်ဆိုင်းနေပါသည်။ ထပ်မပို့ပါ။",
		"support_conversation_missing": "Support conversation မရရှိနိုင်ပါ။",
		"support_reply_unconfirmed":    "Telegram ပို့မှုအခြေအနေ မသေချာပါ။ ထပ်မပို့ထားပါ။ Support history ကိုစစ်ပါ။",
		"support_reply_sent":           "Support reply ပို့ပြီး မှတ်တမ်းထဲသိမ်းထားပါပြီ။",
		"broadcast_preview":            "Broadcast ကြိုတင်ကြည့်ရန်\nလက်ခံသူ: {recipients}\nအမျိုးအစား: {kind}\n\n{body}",
		"button_broadcast_confirm":     "အတည်ပြုပြီး ပို့ရန်", "button_broadcast_cancel": "မလုပ်တော့ပါ",
		"button_broadcast_stop": "ဆိုင်းငံ့စာများ ပယ်ဖျက်ရန်", "button_redeem_create": "Code ၅ ခု ဖန်တီးရန်",
		"redeem_code_row":      "{code} · {plan} · {days} ရက် · {used}/{limit} ကြိမ် · {status} · {expiry} · {customer}",
		"redeem_status_active": "ဖွင့်ထားသည်", "redeem_status_disabled": "ပိတ်ထားသည်",
		"redeem_expiry_unset": "မသတ်မှတ်", "redeem_customer_unused": "မသုံးရသေး",
		"redeem_codes_list":  "Redeem Code များ · မကြာသေးမီ 20 ခု\n{entries}\nBatch: /redeem GENERATED [jp|sg] [days] · Policy: /redeem CONFIG [code] 1 [RFC3339-or-none]",
		"redeem_codes_empty": "ကုဒ်မရှိသေးပါ။", "free_key_history_list": "Free Key မှတ်တမ်း · မကြာသေးမီ 20 ခု\n{entries}",
		"free_key_history_row":       "#{key_id} · {plan} · {days} ရက် · {state} · {code}",
		"free_key_history_unclaimed": "မရွေးရသေး", "free_key_history_disabled": "ပိတ်ထားသည်", "free_key_history_no_code": "မရှိပါ",
		"free_key_history_customer":  "Customer {customer_id} · {name}",
		"free_key_history_empty":     "Free Key မရှိသေးပါ။",
		"free_key_delivery":          "🎁 Free key ကို ထုတ်ပေးပြီးပါပြီ။ အသုံးပြုပေးသည့်အတွက် ကျေးဇူးတင်ပါသည်။",
		"free_key_receipt":           "{message}\n\n👤 Customer: {customer}\n📡 Panel: {panel}\n📊 Data quota: Unlimited · {days} ရက်\n⏳ သက်တမ်းကုန်မည့်ရက်: {expiry}\nSubscription: {subscription}\nConfig Key: {config}",
		"go_key_delivery":            "🎉 {plan_name} အတွက် Key ထုတ်ပေးပြီးပါပြီ။\n\n👤 Customer: {customer_name}\n📡 Panel: {panel_name}\n📊 Data quota: {quota} GB · {days} ရက်\n⏳ သက်တမ်းကုန်မည့်ရက်: {expiry}\nSubscription: {subscription}\nConfig Key: {config}",
		"go_purchase_summary":        "✅ ဝယ်ယူမှု အောင်မြင်ပါပြီ။\n🌐 {group}\n📦 {plan}\n📊 {quota}\n⏳ {days}\n📱 {devices} စက်\n💳 {amount} MMK",
		"button_copy_key":            "Copy key",
		"button_copy_sub":            "Copy SUB",
		"go_renewal_receipt":         "Key သက်တမ်းတိုးပြီးပါပြီ။ {plan} အစီအစဉ်အတွက် မူလ Key ကို ဆက်သုံးနိုင်ပါသည်။\nRenewal #{renewal_id}\n\n👤 Customer: {customer}\n📡 Panel: {panel}\n📊 Data quota: {quota}\n⏳ သက်တမ်းကုန်မည့်ရက်: {expiry}\nSubscription: {subscription}\nConfig Key: {config}",
		"customer_spam_admin_notice": "Customer {customer_id} အကောင့်ကို မက်ဆေ့ချ်များလွန်းသဖြင့် ခေတ္တရပ်ထားသည် · {until}",
		"support_received_notice":    "Customer {customer_id} မှ Support မက်ဆေ့ချ်အသစ် လက်ခံရရှိသည် · #{message_id} · {kind}",
		"wallet_action_debit":        "နှုတ်ယူ", "wallet_action_credit": "ထည့်သွင်း",
		"wallet_history_empty":             "မှတ်တမ်းမရှိသေးပါ။",
		"free_key_admin_notice":            "Redeem Code {code} ကို customer {customer_name} (Telegram ID {customer_id}) အသုံးပြုပြီး Free Key ထုတ်ပေးပြီးပါပြီ။",
		"reminder_expired":                 "သင့် {plan} Key သက်တမ်းကုန်ပါပြီ။ Renewal တောင်းဆိုရန် /renew ကိုရွေးပါ။",
		"reminder_expiry":                  "သင့် {plan} Key သည် {hours} နာရီအတွင်း သက်တမ်းကုန်မည်။ Expiry: {expiry}",
		"reminder_low_quota":               "သင့် {plan} Key တွင် Data {remaining} GB သာ ကျန်ပါသည်။",
		"reminder_free_admin":              "Free key #{key_id} ({plan}) customer {customer_id}: {body}",
		"wallet_adjusted_receipt":          "Wallet ကို Admin မှ {action} {amount} MMK ပြင်ဆင်ထားပါသည်။ လက်ကျန် {balance} MMK.",
		"order_cancelled_receipt":          "အော်ဒါကို မဆောင်ရွက်တော့ပါ။ Wallet သို့ ပြန်အမ်းငွေ ထည့်ပြီးပါပြီ။",
		"order_refunded_receipt":           "Provision မအောင်မြင်သဖြင့် ငွေကို Wallet သို့ ပြန်ထည့်ပေးပြီးပါပြီ။",
		"renewal_refunded_receipt":         "Key သက်တမ်းတိုးမှု မအောင်မြင်သဖြင့် ငွေကို Wallet သို့ ပြန်အမ်းပေးပြီးပါပြီ။",
		"wallet_permission_missing":        "Wallet ပြင်ဆင်ခွင့် မရှိပါ။",
		"wallet_usage":                     "အသုံးပြုပုံ: /wallet_adjust [customer Telegram ID] [MMK ပမာဏ +/-] [အကြောင်းရင်း]",
		"wallet_input_invalid":             "Customer၊ ကိန်းပြည့် MMK ပမာဏ သို့မဟုတ် အကြောင်းရင်းကို စစ်ဆေးပါ။",
		"wallet_customer_missing":          "ဖောက်သည်အကောင့် မတွေ့ပါ။ ဂဏန်း Telegram ID ရှိသူကိုသာ ပြင်ဆင်နိုင်ပါသည်။",
		"wallet_balance_invalid":           "ဤအပြောင်းအလဲကြောင့် Wallet လက်ကျန် မမှန်ကန်နိုင်ပါ။",
		"wallet_adjustment_preview":        "Wallet {action} ကြိုတင်ကြည့်ရန်\nဖောက်သည်: {customer_id}\nပမာဏ: {amount} MMK\nအကြောင်းရင်း: {reason}\nလက်ကျန်: {before} → {after} MMK\nအတည်ပြုပါ။",
		"wallet_preview_expired":           "Wallet ပြင်ဆင်မှု preview သက်တမ်းကုန်ပါပြီ။ အသစ်ပြန်စပါ။",
		"wallet_preview_invalid":           "Wallet ပြင်ဆင်မှု preview မမှန်ပါ။",
		"wallet_adjustment_failed":         "Wallet ကို မပြင်ဆင်နိုင်ပါ။ လက်ကျန်ကိုစစ်ပြီး preview အသစ်ပြန်လုပ်ပါ။",
		"wallet_adjustment_saved":          "Wallet ပြင်ဆင်မှုနှင့် စာရင်းမှတ်တမ်းကို သိမ်းပြီးပါပြီ။ Customer သို့ အသိပေးစာ ပို့ရန်စီစဉ်ထားပါသည်။",
		"issue_permission_missing":         "Key ထုတ်ပေးခွင့် မရှိပါ။",
		"issue_usage":                      "အသုံးပြုပုံ: /issue [telegram_id] [plan_id] [free|wallet] [customer name] သို့မဟုတ် custom quota/day/device/price ဖြည့်ပါ။",
		"issue_id_invalid":                 "ကိန်းဂဏန်း Telegram ID ထည့်ပါ။",
		"issue_custom_invalid":             "Custom issuance အတွက် quota, days, devices, price, charge mode နှင့် customer name လိုအပ်ပါသည်။",
		"issue_days_invalid":               "သက်တမ်းရက်သည် အပေါင်းကိန်းပြည့် ဖြစ်ရပါမည်။",
		"issue_devices_invalid":            "စက်အရေအတွက် ကန့်သတ်ချက်သည် အပေါင်းကိန်းပြည့် ဖြစ်ရပါမည်။",
		"issue_price_invalid":              "စျေးနှုန်းသည် သုည သို့မဟုတ် အပေါင်းကိန်းပြည့် MMK ဖြစ်ရပါမည်။",
		"issue_charge_invalid":             "Charge mode ကို free သို့မဟုတ် wallet ရွေးပါ။",
		"issue_plan_invalid":               "Plan ID တရားဝင် бөгөөд charge mode ကို free သို့မဟုတ် wallet ရွေးပါ။",
		"issue_plan_inactive":              "ရွေးထားသော Plan မဖွင့်ထားပါ။",
		"issue_customer_missing":           "ဤ Telegram ID အတွက် Customer မှတ်တမ်းမရှိပါ။ Target ရွေးမီ အမည်ကို command ထဲထည့်ပါ။",
		"issue_target_missing":             "အသုံးပြုနိုင်သော Panel/Inbound မရှိပါ။ ငွေမဖြတ်ထားပါ။",
		"issue_preview":                    "Key ထုတ်ပေးမှု ကြိုတင်ကြည့်ရန်\nCustomer: {name} · {customer_id}\nPlan: {plan} · {quota} GB · {days} ရက် · {devices} စက်\nကျသင့်ငွေ: {amount} MMK\nPanel နှင့် Inbound ရွေးပါ။",
		"issue_preview_expired":            "Key ထုတ်ပေးမှု preview သက်တမ်းကုန်ပါပြီ။ ပြန်စပါ။",
		"issue_target_stale":               "ရွေးထားသော Panel သို့မဟုတ် Inbound မရရှိနိုင်တော့ပါ။",
		"issue_preview_failed":             "Key ထုတ်ပေးမှု preview မဖန်တီးနိုင်ပါ။",
		"issue_insufficient_wallet":        "Customer Wallet လက်ကျန်မလုံလောက်ပါ။ ငွေမဖြတ်ထားပါ။",
		"issue_group_prompt":               "Key ထုတ်ပေးရန် Server Group ကို ရွေးပါ။",
		"issue_group_confirm":              "Key ထုတ်ပေးရန် အတည်ပြုပါ\nCustomer: {name} · {customer_id}\nPlan: {plan} · {quota} GB · {days} ရက် · {devices} စက်\nServer Group: {group}\nကျသင့်ငွေ: {amount} MMK\nFree အတွက် ငွေမဖြတ်ပါ။ အတည်ပြုပြီးမှ Wallet charge ကို reserve လုပ်ပါမည်။",
		"issue_confirm":                    "Key ထုတ်ပေးရန် အတည်ပြုပါ\nCustomer: {name} · {customer_id}\nPlan: {plan} · {quota} GB · {days} ရက် · {devices} စက်\nPanel: {panel} · Inbound: {inbound}\nကျသင့်ငွေ: {amount} MMK\nFree အတွက် ငွေမဖြတ်ပါ။ အတည်ပြုပြီးမှ Wallet charge ကို reserve လုပ်ပါမည်။",
		"issue_not_available":              "ဤ Admin အကောင့်အတွက် Key ကိုယ်တိုင်ထုတ်ပေးခွင့် မရှိပါ။",
		"issue_reserve_failed":             "Key ထုတ်ပေးမှုကို reserve မလုပ်နိုင်ပါ။ Key မထုတ်ပေးထားပါ။",
		"issue_reconcile_missing":          "ဤ Key ထုတ်ပေးမှုအတွက် ပြန်လည်စစ်ဆေးရန် operation မရှိပါ။",
		"issue_failed_safe":                "Key ထုတ်ပေးမှုကို လုံခြုံစွာ မပြီးမြောက်ပါ။ Remote ရလဒ်မသေချာပါက ပြန်မကြိုးစားမီ စစ်ဆေးပါ။",
		"issue_remote_unknown":             "Remote ရလဒ် မသေချာပါ။ Key ထပ်မဖန်တီးထားပါ။ ဤလုပ်ဆောင်မှုကို ပြန်လည်စစ်ဆေးပါ။",
		"issue_delivery_pending":           "Key ထုတ်ပေးပြီးပါပြီ · Telegram ပို့ရန် စောင့်နေပါသည်။ Customer က Bot တွင် Start နှိပ်ပြီးနောက် ပုဂ္ဂလိကစာ ပို့နိုင်ပါမည်။",
		"issue_delivery_sent":              "Key ထုတ်ပေးပြီး Telegram သို့ ပို့ပြီးကြောင်း အတည်ပြုပြီးပါပြီ။",
		"issue_complete_unknown":           "Key ထုတ်ပေးမှု ပြီးဆုံးပါပြီ။ နောက်ဆုံးအခြေအနေကို operation မှတ်တမ်းတွင် စစ်ပါ။",
		"button_order_confirm":             "အတည်ပြုပြီး Key ထုတ်ရန်",
		"button_order_reject":              "ငြင်းပယ်ပြီး Wallet ပြန်အမ်းရန်",
		"button_order_reconcile":           "Remote ရလဒ် ပြန်စစ်ရန်",
		"button_order_targets":             "Panel / Inbound ရွေးရန်",
		"button_order_reject_confirm":      "ငြင်းပယ်မှုကို အတည်ပြုရန်",
		"admin_operations_header":          "Admin လုပ်ဆောင်ချက်များ · အတည်ပြုချိန်တွင် ခွင့်ပြုချက်ကို ထပ်စစ်ပါမည်။",
		"admin_orders_empty":               "ဆိုင်းငံ့ Order မရှိသေးပါ။",
		"admin_orders_prompt":              "စစ်ဆေးရန် Order တစ်ခုကို ရွေးပါ။",
		"admin_order_missing":              "Order ကို ရှာမတွေ့ပါ။",
		"admin_order_details":              "Order #{order_id}\nCustomer: {customer} · {customer_id}\nPlan: {plan} · {quota} GB\nAmount: {amount} MMK\nStatus: {status} · {operation}",
		"admin_order_panel_inbound":        "\nPanel: {panel} · Inbound: {inbound} (#{inbound_id})",
		"admin_order_remote_unknown":       "\nRemote ရလဒ် မသေချာပါ။ ထပ်မကြိုးစားမီ ပြန်လည်စစ်ဆေးပါ။",
		"admin_order_legacy_warning":       "\nဤအဟောင်း Order တွင် Go provisioning မှတ်တမ်းမရှိပါ။ Admin Web App မှ စစ်ဆေးပါ။",
		"admin_order_state_locked":         "\nဤအခြေအနေတွင် Order ကို ပြောင်းလဲ၍မရပါ။",
		"admin_order_provision_incomplete": "Provisioning မပြီးသေးပါ။ Remote ရလဒ် မသေချာပါက ထပ်မကြိုးစားမီ Reconcile ဖြင့် ပြန်စစ်ပါ။",
		"admin_order_completed":            "Order ပြီးဆုံးပါပြီ။ Customer ထံ Key ပို့ရန် စီစဉ်ထားပါသည်။",
		"admin_order_refunded":             "Provisioning မအောင်မြင်ကြောင်း အတည်ပြုပြီးပါပြီ။ Wallet ပြန်အမ်းမှုကို စီစဉ်ထားပါသည်။",
		"admin_order_uncertain":            "Remote ရလဒ် မသေချာသေးပါ။ ငွေကို နေရာချထားဆဲဖြစ်သောကြောင့် ထပ်မကြိုးစားမီ Reconcile ဖြင့် ပြန်စစ်ပါ။",
		"admin_order_target_missing":       "အသုံးပြုနိုင်သော Panel နှင့် Inbound မရှိသေးပါ။",
		"admin_order_target_prompt":        "ရရှိနိုင်သော Target ကို ရွေးပါ။ အရေအတွက်သည် ရှိပြီးသား Client များဖြစ်သည်။",
		"admin_order_target_confirm":       "Order #{order_id} ကို {panel} · {inbound} တွင် ထုတ်ပေးရန် အတည်ပြုပါသလား?",
		"admin_order_target_stale":         "ရွေးထားသော Panel သို့မဟုတ် Inbound ကို အသုံးမပြုနိုင်တော့ပါ။",
		"admin_order_reject_confirm":       "Order #{order_id} ကို ငြင်းပယ်ပြီး ကြိုတင်နုတ်ယူထားသော ငွေကို ပြန်အမ်းမည်လား?",
		"admin_order_reject_failed":        "Order ကို ငြင်းပယ်၍မရပါ။ လုံခြုံစွာ ကြိုတင်နုတ်ယူထားသော Order ကိုသာ ပြန်အမ်းနိုင်ပါသည်။",
		"admin_order_rejected":             "Order ကို ငြင်းပယ်ပြီး Customer ပြန်အမ်းငွေကို စီစဉ်ထားပါသည်။",
	}
	extraDefaults := map[string]string{
		"telegram_flow_cancelled":         "လုပ်ဆောင်နေသောအဆင့်ကို ပယ်ဖျက်လိုက်ပါပြီ။",
		"broadcast_cancel_usage":          "အသုံးပြုပုံ: /broadcast_cancel <broadcast_id>",
		"customer_pause_usage":            "အသုံးပြုပုံ: /pause <customer_telegram_id> <10|60|360|1440> သို့မဟုတ် /unpause <customer_telegram_id>",
		"customer_pause_id_invalid":       "Telegram ID ကို အပေါင်းကိန်းအဖြစ် ထည့်ပါ။",
		"customer_pause_duration_invalid": "ခွင့်ပြုထားသောကြာချိန်မှာ 10၊ 60၊ 360 သို့မဟုတ် 1440 မိနစ်ဖြစ်သည်။",
		"customer_access_resumed":         "သင့်အကောင့်ကို ပြန်ဖွင့်ပေးလိုက်ပါပြီ။",
		"customer_access_paused":          "သင့်အကောင့်ကို ခေတ္တရပ်ထားပါသည်။ ပြန်ဖွင့်မည့်အချိန်: {until}",
		"customer_access_saved":           "Customer access ကို သိမ်းပြီး Telegram အသိပေးစာ ပို့ရန် စီစဉ်ထားပါသည်။",
		"customer_plans_empty":            "လက်ရှိတွင် အသုံးပြုနိုင်သော Plan မရှိပါ။",
		"customer_plan_row":               "{name} · {quota} GB · {days} ရက် · {amount} MMK · စက် {devices} လုံး",
		"customer_keys_empty":             "ထုတ်ပေးပြီးသော Key မရှိသေးပါ။",
		"customer_keys_list":              "သင့် Key များ\n\n{entries}",
		"customer_key_row":                "{plan} · #{key_id}\n👤 Customer: {customer}\n📡 Panel: {panel}\n📊 အသုံးပြုပြီး: {used}\n📦 ကျန်ဒေတာ / quota: {quota}\n⏳ ကျန်ရက်: {days} · သက်တမ်းကုန်ဆုံး: {expiry}\nSubscription: {subscription}\nConfig Key: {config}",
		"customer_history_row":            "#{order_id} · {plan} · {amount} MMK · {status}",
		"customer_history_empty":          "Order မရှိသေးပါ။",
		"customer_history_list":           "နောက်ဆုံး Order မှတ်တမ်း\n{entries}",
		"wallet_ledger_row":               "{action} · {amount} MMK · {note}",
		"payment_account_prompt":          "KBZPay အကောင့်ကို ရွေးပါ။ ငွေလွှဲပြီးနောက် receipt ဓာတ်ပုံကို ဤ Bot Chat ထဲပို့ပါ။",
		"customer_renewal_key_row":        "{plan} · #{key_id}",
		"customer_renewal_keys_empty":     "သက်တမ်းတိုးနိုင်သော Key မရှိသေးပါ။",
		"customer_renewal_key_prompt":     "သက်တမ်းတိုးရန် Key ကို ရွေးပါ။ Data နှင့် expiry treatment ကို Admin က အတည်ပြုချိန်တွင် ရွေးချယ်ပါမည်။\n{entries}",
		"admin_wallet_help":               "Wallet ပြင်ဆင်မှုကို ကြိုတင်ကြည့်ရန်:\n/wallet_adjust <customer_telegram_id> <signed_integer_mmk> <reason>\nဥပမာ: /wallet_adjust 123456789 1000 Bonus",
		"admin_customer_help":             "Customer ခေတ္တရပ်ရန်: /pause <customer_telegram_id> <10|60|360|1440>\nပြန်ဖွင့်ရန်: /unpause <customer_telegram_id>",
		"admin_support_help":              "Customer စကားပြောမှုကို ပြန်ဖြေရန်: /reply <customer_telegram_id> <message text>\nSupport စကားပြောမှု ရှိပြီးသား Customer ကိုသာ ပြန်ဖြေနိုင်ပါသည်။",
		"admin_broadcast_help":            "/broadcast all <text> သို့မဟုတ် /broadcast <id,id,...> <text>\nMedia ပို့ရန် /broadcast <audience> ပြီးနောက် media ပို့ပါ။ Preview နှင့် အတည်ပြုမှု လိုအပ်သည်။\n/broadcast_status\n/broadcast_cancel <broadcast_id>\n/maintenance on|off",
		"admin_issue_help":                "/issue <telegram_id> <plan_id> <free|wallet> ကိုသုံးပါ။ Custom plan အတွက် /issue <telegram_id> custom <quota_gb> <days> <devices> <price_mmk> <free|wallet> <customer name> ကိုသုံးပါ။ မသိမ်းထားသော Customer အတွက် အမည်ထည့်ရန်လိုသည်။ ပို့ပြီးနောက် Panel နှင့် Inbound ရွေးပါ။",
		"admin_web_notice":                "Admin လုပ်ဆောင်ချက်များကို ကာကွယ်ထားသော Admin Web App မှ ဆက်လက်အသုံးပြုနိုင်ပါသည်။",
		"broadcast_preview_expired":       "Preview သက်တမ်းကုန်သွားပါပြီ။ ပြန်စတင်ပါ။",
		"broadcast_preview_invalid":       "Broadcast preview မမှန်ပါ။",
		"broadcast_queue_failed":          "Broadcast ကို စီစဉ်၍မရပါ။ Audience နှင့် ခွင့်ပြုချက်ကို စစ်ဆေးပါ။",
		"broadcast_started":               "Broadcast ကို ပို့ရန်စီစဉ်ပြီးပါပြီ။ /broadcast_status ဖြင့် အခြေအနေကြည့်ပါ။",
		"broadcast_preview_cancelled":     "Broadcast preview ကို ပယ်ဖျက်လိုက်ပါပြီ။",
		"broadcast_cancel_failed":         "ဆိုင်းငံ့နေသော Broadcast ကို ပယ်ဖျက်၍မရပါ။",
		"broadcast_cancelled":             "ဆိုင်းငံ့လက်ခံသူများကို ပယ်ဖျက်ပြီးပါပြီ။ ပို့ပြီးသောစာများကို ပြန်ရုပ်သိမ်း၍မရပါ။",
		"maintenance_update_failed":       "Maintenance သတ်မှတ်ချက်ကို မပြောင်းနိုင်ပါ။",
		"maintenance_notice_failed":       "Maintenance ကို ပြောင်းပြီးပါပြီ၊ သို့သော် Customer အသိပေးစာကို စီစဉ်၍မရပါ။ /broadcast_status နှင့် သတ်မှတ်ချက်များကို စစ်ဆေးပါ။",
		"maintenance_saved":               "Maintenance သတ်မှတ်ချက်ကို သိမ်းပြီး Customer အသိပေးစာကို စီစဉ်ထားပါသည်။",
		"customer_plan_select_again":      "Plan ကို ပြန်ရွေးပါ။",
		"customer_plan_unavailable":       "ဤ Plan ကို အသုံးပြု၍မရတော့ပါ။",
		"customer_plan_confirm":           "ရွေးထားသော Plan\n{name} · {quota} GB · {days} ရက် · {amount} MMK · စက် {devices} လုံး\n\nOrder တင်ရန် ဆက်လုပ်ပါ။",
		"button_customer_continue":        "ဆက်လုပ်ရန်",
		"customer_targets_empty":          "လက်ရှိ ရွေးချယ်နိုင်သော Server သို့မဟုတ် Inbound မရှိပါ။ Admin သတ်မှတ်ချက်ကို စစ်ဆေးပါ။",
		"customer_groups_empty":           "လက်ရှိ ရွေးချယ်နိုင်သော Server Group မရှိပါ။",
		"customer_group_prompt":           "Server Group ကို ရွေးပါ။",
		"customer_target_prompt":          "Server နှင့် Inbound ကို ရွေးပါ။",
		"customer_target_stale":           "ရွေးထားသော Inbound ကို အသုံးမပြုနိုင်တော့ပါ။ Plan ကို ပြန်ရွေးပါ။",
		"customer_target_button":          "{panel} · {inbound} · #{inbound_id}",
		"admin_target_button":             "{panel} · {inbound} · ရှိပြီးသော Key {count}",
		"admin_order_row":                 "#{order_id} · {customer} · {amount} MMK · {status}",
		"customer_key_unavailable":        "ဤ Key သည် သင့်အကောင့်နှင့် မသက်ဆိုင်ပါ သို့မဟုတ် အသုံးပြု၍မရပါ။",
		"customer_renewal_plans_empty":    "အသုံးပြုနိုင်သော Renewal Plan မရှိသေးပါ။",
		"customer_renewal_plan_button":    "{plan} · {quota} GB · {days} ရက် · {amount} MMK",
		"customer_renewal_plan_prompt":    "Renewal Plan ကို ရွေးပါ။ Data နှင့် သက်တမ်း သတ်မှတ်ပုံကို Admin အတည်ပြုချိန်တွင် ရွေးချယ်ပါမည်။",
		"customer_renewal_failed":         "သက်တမ်းတိုးတောင်းဆိုမှုကို မသိမ်းနိုင်ပါ။ ဤ Key အတွက် ဆိုင်းငံ့တောင်းဆိုမှု ရှိမရှိ စစ်ဆေးပြီး ပြန်ကြိုးစားပါ။",
		"admin_renewal_notice":            "Renewal တောင်းဆိုမှု #{renewal_id} · Customer {customer_id} · Key {kind} #{key_id}",
		"topup_account_unavailable":       "ဤငွေပေးချေမှုအကောင့်ကို အသုံးပြု၍မရတော့ပါ။",
		"support_reply_media_invalid":     "Reply အဖြစ် စာသား သို့မဟုတ် photo/document/video/voice ပို့ပါ။",
		"broadcast_permission_revoked":    "Broadcast လုပ်ပိုင်ခွင့် မရှိတော့ပါ။",
		"broadcast_content_prompt":        "Broadcast စာသား သို့မဟုတ် ပံ့ပိုးထားသော media ပို့ပါ။",
		"topup_amount_invalid":            "မှန်ကန်သော MMK ပမာဏ ထည့်ပါ။ အနည်းဆုံး 1,000 MMK ဖြစ်ရပါမည်။",
		"topup_account_refresh":           "ငွေပေးချေမှုအကောင့်ကို အသုံးပြု၍မရတော့ပါ။ ပြန်ရွေးချယ်ပါ။",
		"topup_proof_prompt":              "ငွေလွှဲအထောက်အထားအဖြစ် ဓာတ်ပုံပို့ပါ။",
		"topup_account_changed":           "ငွေပေးချေမှုအကောင့် ပြောင်းလဲသွားပါပြီ။ အကောင့်ကို ပြန်ရွေးပြီး ဆက်လုပ်ပါ။",
		"button_topup_approve":            "အတည်ပြုရန်",
		"button_topup_reject":             "ပယ်ချရန်",
		"admin_topup_notice":              "KBZPay ငွေဖြည့်တောင်းဆိုမှု #{topup_id} · Customer {customer_id} · {amount} MMK · {account}",
		"payment_qr_caption":              "{account_name} · KBZPay QR",
		"automation_suspended":            "အလိုအလျောက်လုပ်ဆောင်မှုကို ခေတ္တရပ်ထားသည်။ အကြောင်းရင်း: {reason}",

		"automation_renewal_success":     "Key သက်တမ်း အလိုအလျောက်တိုးပြီးပါပြီ။ Renewal #{renewal_id}",
		"automation_renewal_failed":      "အလိုအလျောက်သက်တမ်းတိုးမှု မပြီးမြောက်ပါ။ {reason}",
		"automation_action_required":     "အလိုအလျောက်လုပ်ဆောင်မှုအတွက် သင်၏အတည်ပြုချက်လိုအပ်ပါသည်။ {reason}",
		"button_automation":              "🤖 အလိုအလျောက်စီမံရန်",
		"automation_help":                "အလိုအလျောက်သက်တမ်းတိုးရန်: {renewal_command}",
		"automation_customer_summary":    "{kind} အတည်ပြုရန်\n{plan} · Group {group}\nဈေးနှုန်း: {price} MMK · ကာလ: {frequency}\nTrigger: {trigger}\nData: {data_policy} · သက်တမ်း: {time_policy}\nအများဆုံးသုံးစွဲငွေ: {spending_limit} MMK · အများဆုံးအကြိမ်: {max_executions}\nအတည်ပြုပါက သင့် Key အတွက် အလိုအလျောက်သက်တမ်းတိုးခွင့်ကို မှတ်တမ်းတင်မည်။",
		"automation_customer_created":    "အလိုအလျောက်ခွင့်ပြုချက် သိမ်းပြီးပါပြီ။ ID: {mandate_id} · အခြေအနေ: {state}",
		"automation_customer_list":       "အလိုအလျောက်စီမံမှုများ:\n{entries}",
		"automation_history_empty":       "အလိုအလျောက် ငွေကြေးလုပ်ဆောင်မှုမှတ်တမ်း မရှိသေးပါ။",
		"automation_history_header":      "သင့်အလိုအလျောက် ငွေကြေးလုပ်ဆောင်မှုများ (နောက်ဆုံး ၂၀ ခု):\n{entries}",
		"automation_history_row":         "{time} · {kind} · {state} · {amount} MMK · Order #{order_id} · Renewal #{renewal_id}",
		"automation_customer_row":        "{kind} · Plan #{plan_id} · {terms} · {price} MMK\nကာလ {frequency} · Trigger: {trigger} · အများဆုံး {max_executions} ကြိမ် / {spending_limit} MMK\n{state} · နောက်တစ်ကြိမ် {next}",
		"automation_customer_empty":      "အလိုအလျောက်သက်တမ်းတိုးမှု မသတ်မှတ်ရသေးပါ။\n{help}",
		"automation_revoke_button":       "ပိတ်ရန်",
		"automation_confirm_button":      "သဘောတူပြီး အတည်ပြုမည်",
		"automation_terms_changed":       "Plan သို့မဟုတ် ဈေးနှုန်း ပြောင်းလဲသွားပါပြီ။ ပြန်စစ်ပြီး ထပ်မံသဘောတူပါ။",
		"automation_confirm_expired":     "အတည်ပြုချက် သက်တမ်းကုန်သွားပါပြီ။ /automation ဖြင့် ပြန်စတင်ပါ။",
		"automation_plan_unavailable":    "ရွေးချယ်ထားသော Plan ကို အသုံးပြု၍မရပါ။",
		"automation_unavailable":         "အလိုအလျောက်စီမံမှုကို ယခုမကြည့်နိုင်ပါ။ ခဏအကြာ ပြန်ကြိုးစားပါ။",
		"automation_revoke_failed":       "ဤအလိုအလျောက်ခွင့်ပြုချက်ကို ပိတ်၍မရပါ။",
		"automation_revoked":             "အလိုအလျောက်လုပ်ဆောင်မှုကို ပိတ်လိုက်ပါပြီ။ စတင်ပြီးသားလုပ်ဆောင်မှုကိုသာ လုံခြုံစွာ ပြန်လည်စစ်ဆေးပါမည်။",
		"automation_kind_purchase":       "ယခင်အလိုအလျောက်ဝယ်ယူမှု (ရပ်ဆိုင်းထားသည်)",
		"automation_kind_renewal":        "အလိုအလျောက်သက်တမ်းတိုးမှု",
		"automation_state_active":        "ဖွင့်ထားသည်",
		"automation_state_suspended":     "ခေတ္တရပ်ထားသည်",
		"automation_state_disabled":      "ပိတ်ထားသည်",
		"automation_state_revoked":       "ရုပ်သိမ်းထားသည်",
		"automation_frequency_days":      "{days} ရက်တစ်ကြိမ်",
		"automation_trigger_schedule":    "သတ်မှတ်ကာလရောက်တိုင်း",
		"automation_trigger_expiry":      "သက်တမ်းမကုန်မီ {value} ရက်",
		"automation_trigger_quota":       "ကျန်ဒေတာ {value}% သို့ရောက်သည့်အခါ",
		"automation_trigger_either":      "သက်တမ်းမကုန်မီ {value} ရက် သို့မဟုတ် ကျန်ဒေတာ {value}%",
		"automation_policy_add":          "Plan quota ထပ်ပေါင်းမည်",
		"automation_policy_extend":       "လက်ရှိအနာဂတ် expiry မှ သက်တမ်းတိုးမည်",
		"automation_policy_replace":      "ကျန်ဒေတာကို Plan quota ဖြင့် အစားထိုးမည်",
		"automation_policy_replace_time": "ယခုမှစ၍ Plan သက်တမ်းအသစ်သတ်မှတ်မည်",
		"customer_plan_changed":          "Plan ပြောင်းလဲသွားပါပြီ။ ပြန်ရွေးချယ်ပါ။",
		"customer_wallet_insufficient":   "Wallet လက်ကျန်မလုံလောက်ပါ။ ငွေဖြည့်ပြီး ပြန်ကြိုးစားပါ။",
		"customer_order_failed":          "Order ကို ယခုမတင်နိုင်ပါ။ Wallet ထပ်မံကောက်ခံခြင်းမရှိစေရန် Admin ကို ဆက်သွယ်ပါ။",
		"admin_order_notice":             "Order အသစ် #{order_id} · Customer {customer_id} · {panel} / Inbound {inbound_id} · Admin Web App တွင် Provision ပြုလုပ်ပါ။",
		"customer_home":                  "ပင်မစာမျက်နှာ",
		"customer_renewal_success":       "Renewal တောင်းဆိုမှု #{renewal_id} ပေးပို့ပြီးပါပြီ။ Data quota နှင့် သက်တမ်းတွက်ချက်ပုံကို Admin ရွေးချယ်အတည်ပြုပါမည်။",
		"customer_order_plan_summary":    "{name} · {quota} GB · {days} ရက် · {devices} စက်",
		"payment_account_details_prompt": "{account_name}\nအကောင့်: {account_number}\n{instructions}\n\nဖြည့်မည့် MMK ပမာဏကို ပို့ပါ။ အနည်းဆုံး {minimum} MMK ဖြစ်ရပါမည်။",
		"telegram_media_text":            "စာသား", "telegram_media_photo": "ဓာတ်ပုံ", "telegram_media_document": "ဖိုင်",
		"telegram_media_video": "ဗီဒီယို", "telegram_media_voice": "အသံ", "telegram_media_unknown": "မသတ်မှတ်ထားပါ",
		"maintenance_state_enabled": "ဖွင့်ရန်", "maintenance_state_disabled": "ပိတ်ရန်",
		"redeem_target_stale":        "ရွေးထားသော Panel နှင့် Inbound ကို အသုံးပြု၍မရတော့ပါ။",
		"customer_gate_maintenance":  "ဝန်ဆောင်မှု ပြုပြင်ထိန်းသိမ်းနေပါသည်။ ခဏအကြာ ပြန်ကြိုးစားပါ။",
		"customer_gate_paused":       "သင့်အကောင့်ကို ခေတ္တရပ်ထားသည်။ ပြန်ဖွင့်မည့်အချိန်: {until}",
		"customer_gate_rate_limited": "မက်ဆေ့ချ်များလွန်းသဖြင့် ၁ မိနစ် ခေတ္တရပ်ထားပါသည်။",
		"customer_value_unavailable": "မရရှိပါ", "customer_name_unavailable": "မရရှိပါ", "customer_value_unlimited": "အကန့်အသတ်မရှိ",
		"order_status_pending": "စောင့်ဆိုင်းနေသည်", "order_status_provisioning": "Key ပြင်ဆင်နေသည်",
		"order_status_completed": "ပြီးဆုံးသည်", "order_status_rejected": "ပယ်ချထားသည်",
		"order_status_cancelled": "ပယ်ဖျက်ထားသည်", "order_status_refunded": "ငွေပြန်အမ်းပြီး",
		"order_status_failed": "မအောင်မြင်ပါ", "order_status_review": "စစ်ဆေးရန်လိုသည်",
		"order_status_unknown":    "အခြေအနေ မရရှိပါ။",
		"operation_status_legacy": "အဟောင်းမှတ်တမ်း", "operation_status_reserved": "စောင့်ဆိုင်းနေသည်",
		"operation_status_working": "ဆောင်ရွက်နေသည်", "operation_status_unknown": "အခြေအနေ မသေချာပါ",
		"operation_status_issued": "ပြီးဆုံးသည်", "operation_status_failed": "မအောင်မြင်ပါ",
		"operation_status_review": "ပြန်လည်စစ်ဆေးရန်လိုသည်",
		"broadcast_state_queued":  "စောင့်ဆိုင်းနေသည်", "broadcast_state_sending": "ပို့နေသည်",
		"broadcast_state_completed": "ပြီးဆုံးသည်", "broadcast_state_partial": "တစ်စိတ်တစ်ပိုင်းသာ ပြီးဆုံးသည်",
		"broadcast_state_cancelled": "ပယ်ဖျက်ထားသည်", "broadcast_state_unknown": "အခြေအနေ မရရှိပါ။",
	}
	for key, body := range extraDefaults {
		defaults[key] = body
	}
	for key, body := range allocationModeTemplates {
		defaults[key] = body
	}
	defaults["retention_expiry"] = retentionExpiryTemplate
	for key, body := range defaults {
		if _, err := shop.ExecContext(ctx, "INSERT OR IGNORE INTO bot_message_templates(template_key,body) VALUES(?,?)", key, body); err != nil {
			return err
		}
	}
	return nil
}

func migrateTelegramVersion(ctx context.Context, shop *sql.DB, target int) error {
	if err := migratePanelMonitoring(ctx, shop); err != nil {
		return err
	}
	if target != 8 && target != 9 && target != 10 {
		return errors.New("unsupported Telegram shop schema target")
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version >= target {
			return nil
		}
		if target == 8 {
			if version.version != 7 {
				return errors.New("Telegram migration requires shop schema 7")
			}
			if _, err := c.ExecContext(ctx, telegramShopDDL+telegramManualIssueDDL+" PRAGMA user_version=8"); err != nil {
				return err
			}
		} else if target == 9 {
			if version.version != 8 {
				return errors.New("free-key migration requires shop schema 8")
			}
			if _, err := c.ExecContext(ctx, telegramFreeKeyDDL+" PRAGMA user_version=9"); err != nil {
				return err
			}
		} else {
			if version.version != 9 {
				return errors.New("Telegram operations migration requires shop schema 9")
			}
			if _, err := c.ExecContext(ctx, telegramOperationsDDL+" PRAGMA user_version=10"); err != nil {
				return err
			}
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}
