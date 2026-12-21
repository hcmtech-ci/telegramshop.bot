package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

func (b goTelegramBot) showCustomerAutomation(ctx context.Context, chat, customer int64) error {
	items, err := customerAutomationList(ctx, b.shop, customer)
	if err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_unavailable", "အလိုအလျောက်စီမံမှုကို ယခုမကြည့်နိုင်ပါ။ ခဏအကြာ ပြန်ကြိုးစားပါ။", nil), nil)
	}
	if len(items) == 0 {
		text := b.template(ctx, "automation_customer_empty", "အလိုအလျောက်သက်တမ်းတိုးမှု မသတ်မှတ်ရသေးပါ။\n{help}", map[string]string{"help": b.template(ctx, "automation_help", "အလိုအလျောက်သက်တမ်းတိုးရန်: {renewal_command}", map[string]string{"renewal_command": "/automation_renew <o|f> <key_id> <plan_id> <frequency_days> <expiry|quota> <trigger_value> <add|replace> <add|replace> <spending_limit_mmk> <max_executions>"})})
		return b.api.sendText(ctx, chat, text, nil)
	}
	lines := []string{}
	buttons := [][]telegramButton{}
	for _, item := range items {
		kind := b.template(ctx, "automation_kind_"+item.Kind, "အလိုအလျောက်လုပ်ဆောင်မှု", nil)
		state := b.template(ctx, "automation_state_"+item.State, item.State, nil)
		trigger := b.template(ctx, "automation_trigger_schedule", "သတ်မှတ်ကာလရောက်တိုင်း", nil)
		if item.TriggerKind == "expiry" {
			trigger = b.template(ctx, "automation_trigger_expiry", "သက်တမ်းမကုန်မီ {value} ရက်", map[string]string{"value": strconv.FormatInt(item.TriggerValue, 10)})
		}
		if item.TriggerKind == "quota" {
			trigger = b.template(ctx, "automation_trigger_quota", "ကျန်ဒေတာ {value}% သို့ရောက်သည့်အခါ", map[string]string{"value": strconv.FormatInt(item.TriggerValue, 10)})
		}
		if item.TriggerKind == "expiry_or_quota" {
			trigger = b.template(ctx, "automation_trigger_either", "သက်တမ်း/ဒေတာက သတ်မှတ်ချက်ရောက်လျှင်", map[string]string{"value": strconv.FormatInt(item.TriggerValue, 10)})
		}
		terms := ""
		if item.Kind == "renewal" {
			terms = automationDataLabel(b, item.DataPolicy, ctx) + " · " + automationTimeLabel(b, item.TimePolicy, ctx)
		}
		lines = append(lines, b.template(ctx, "automation_customer_row", "{kind} · Plan #{plan_id} · {price} MMK · {state} · {next}", map[string]string{
			"kind": kind, "plan_id": strconv.FormatInt(item.GroupPlanID, 10), "price": moneyText(item.ApprovedPriceMMK), "state": state,
			"next": automationCustomerTime(item.NextEligibleAt), "frequency": b.template(ctx, "automation_frequency_days", "{days} ရက်တစ်ကြိမ်", map[string]string{"days": strconv.FormatInt(item.FrequencyMinutes/1440, 10)}), "trigger": trigger, "spending_limit": moneyText(item.SpendingLimitMMK), "max_executions": strconv.FormatInt(item.MaxExecutions, 10), "terms": terms,
		}))
		if item.State == "active" || item.State == "suspended" || item.State == "disabled" {
			buttons = append(buttons, []telegramButton{{b.template(ctx, "automation_revoke_button", "ပိတ်ရန်", nil), "ar:" + item.ID}})
		}
	}
	text := b.template(ctx, "automation_customer_list", "အလိုအလျောက်စီမံမှုများ:\n{entries}", map[string]string{"entries": strings.Join(lines, "\n")})
	return b.api.sendText(ctx, chat, text, &telegramMarkup{Inline: buttons})
}

// showCustomerAutomationHistory limits results to the Telegram-authenticated
// customer and returns only their own transaction identifiers and states.
func (b goTelegramBot) showCustomerAutomationHistory(ctx context.Context, chat, customer int64) error {
	rows, err := b.shop.QueryContext(ctx, `SELECT kind,state,amount_mmk,coalesce(order_id,0),coalesce(renewal_id,0),claimed_at
		FROM go_automation_executions WHERE customer_id=? ORDER BY claimed_at DESC,id DESC LIMIT 20`, customer)
	if err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_unavailable", "အလိုအလျောက်စီမံမှုကို ယခုမကြည့်နိုင်ပါ။ ခဏအကြာ ပြန်ကြိုးစားပါ။", nil), nil)
	}
	defer rows.Close()
	lines := []string{}
	for rows.Next() {
		var kind, state, stamp string
		var amount, orderID, renewalID int64
		if err := rows.Scan(&kind, &state, &amount, &orderID, &renewalID, &stamp); err != nil {
			return err
		}
		lines = append(lines, b.template(ctx, "automation_history_row", "{time} · {kind} · {state} · {amount} MMK · Order #{order_id} · Renewal #{renewal_id}", map[string]string{
			"time": automationCustomerTime(stamp), "kind": b.template(ctx, "automation_kind_"+kind, "အလိုအလျောက်လုပ်ဆောင်မှု", nil),
			"state": b.template(ctx, "automation_state_"+state, state, nil), "amount": moneyText(amount),
			"order_id": strconv.FormatInt(orderID, 10), "renewal_id": strconv.FormatInt(renewalID, 10),
		}))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(lines) == 0 {
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_history_empty", "အလိုအလျောက် ငွေကြေးလုပ်ဆောင်မှုမှတ်တမ်း မရှိသေးပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "automation_history_header", "သင့်အလိုအလျောက် ငွေကြေးလုပ်ဆောင်မှုများ (နောက်ဆုံး ၂၀ ခု):\n{entries}", map[string]string{"entries": strings.Join(lines, "\n")}), nil)
}

func automationCustomerTime(value string) string {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return "မသတ်မှတ်ရသေး"
	}
	return t.In(time.FixedZone("Asia/Yangon", 6*60*60)).Format("2006-01-02 15:04")
}

func (b goTelegramBot) beginAutomationRenewal(ctx context.Context, chat, customer int64, raw string) error {
	fields := strings.Fields(raw)
	if len(fields) != 11 {
		return b.sendAutomationHelp(ctx, chat)
	}
	keyKind := fields[1]
	keyID, e1 := strconv.ParseInt(fields[2], 10, 64)
	planID, e2 := strconv.ParseInt(fields[3], 10, 64)
	frequencyDays, e3 := strconv.ParseInt(fields[4], 10, 64)
	triggerValue, e4 := strconv.ParseInt(fields[6], 10, 64)
	spending, e5 := strconv.ParseInt(fields[9], 10, 64)
	maximum, e6 := strconv.ParseInt(fields[10], 10, 64)
	trigger, dataPolicy, timePolicy := fields[5], fields[7], fields[8]
	if (keyKind != "o" && keyKind != "f") || e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || keyID < 1 || planID < 1 || frequencyDays < 1 || frequencyDays > 365 || maximum < 1 || maximum > 365 || spending < 1 ||
		(trigger != "expiry" && trigger != "quota" && trigger != "expiry_or_quota") || (trigger == "quota" && (triggerValue < 1 || triggerValue > 99)) || (trigger != "quota" && (triggerValue < 0 || triggerValue > 100)) ||
		(dataPolicy != "add" && dataPolicy != "replace") || (timePolicy != "add" && timePolicy != "replace") {
		return b.sendAutomationHelp(ctx, chat)
	}
	var group int64
	var planGroup int64
	var name string
	var price int64
	var active bool
	var groupState string
	if keyKind == "o" {
		err := b.shop.QueryRowContext(ctx, `SELECT coalesce(server_group_id,0) FROM orders WHERE id=? AND user_id=? AND status='completed' AND deleted_at IS NULL`, keyID, customer).Scan(&group)
		if err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_key_unavailable", "ဤ Key ကို အသုံးမပြုနိုင်ပါ။", nil), nil)
		}
	} else {
		err := b.shop.QueryRowContext(ctx, `SELECT coalesce(g.group_id,a.group_id,0) FROM free_keys k LEFT JOIN free_key_allocation_groups g ON g.free_key_id=k.id LEFT JOIN panel_group_assignments a ON a.panel_id=k.panel_id WHERE k.id=? AND k.user_id=? AND k.deleted_at IS NULL`, keyID, customer).Scan(&group)
		if err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "customer_key_unavailable", "ဤ Key ကို အသုံးမပြုနိုင်ပါ။", nil), nil)
		}
	}
	err := b.shop.QueryRowContext(ctx, `SELECT gp.group_id,gp.name,gp.price_mmk,gp.active,g.status FROM group_plans gp JOIN server_groups g ON g.id=gp.group_id WHERE gp.id=?`, planID).Scan(&planGroup, &name, &price, &active, &groupState)
	if err != nil || group < 1 || planGroup != group || !active || groupState != "active" || price < 1 || spending < price || spending > 1_000_000_000_000 {
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_plan_unavailable", "ရွေးထားသော Plan ကို Key ၏ Server Group တွင် အသုံးမပြုနိုင်ပါ။", nil), nil)
	}
	flow, err := newAutomationTelegramFlow("renewal", keyKind, keyID, group, planID, trigger, triggerValue, frequencyDays*1440, dataPolicy, timePolicy, maximum, spending)
	if err != nil {
		return err
	}
	if err := b.saveFlow(ctx, customer, "automation-confirm", flow); err != nil {
		return err
	}
	triggerText := b.template(ctx, "automation_trigger_expiry", "သက်တမ်းမကုန်မီ {value} ရက်", map[string]string{"value": strconv.FormatInt(triggerValue, 10)})
	if trigger == "quota" {
		triggerText = b.template(ctx, "automation_trigger_quota", "ကျန်ဒေတာ {value}% သို့ရောက်သည့်အခါ", map[string]string{"value": strconv.FormatInt(triggerValue, 10)})
	}
	if trigger == "expiry_or_quota" {
		triggerText = b.template(ctx, "automation_trigger_either", "သက်တမ်းမကုန်မီ {value} ရက် သို့မဟုတ် ကျန်ဒေတာ {value}%", map[string]string{"value": strconv.FormatInt(triggerValue, 10)})
	}
	text := b.template(ctx, "automation_customer_summary", "အလိုအလျောက်သက်တမ်းတိုးမှုကို အတည်ပြုပါ။\n{kind}: {plan} · {group}\nဈေးနှုန်း: {price} MMK\nကာလ: {frequency}\nTrigger: {trigger}\nData: {data_policy} · သက်တမ်း: {time_policy}\nအများဆုံးသုံးစွဲငွေ: {spending_limit} MMK · အကြိမ်အများဆုံး: {max_executions}\nအတည်ပြုပါက ထပ်တလဲလဲ သက်တမ်းတိုးမှုအတွက် ရှင်းလင်းသော သဘောတူညီချက် မှတ်တမ်းတင်မည်။", map[string]string{
		"kind": b.template(ctx, "automation_kind_renewal", "အလိုအလျောက်သက်တမ်းတိုးမှု", nil), "plan": name, "group": strconv.FormatInt(group, 10), "price": moneyText(price), "frequency": b.template(ctx, "automation_frequency_days", "{days} ရက်တစ်ကြိမ်", map[string]string{"days": strconv.FormatInt(frequencyDays, 10)}), "trigger": triggerText, "data_policy": automationDataLabel(b, dataPolicy, ctx), "time_policy": automationTimeLabel(b, timePolicy, ctx), "spending_limit": moneyText(spending), "max_executions": strconv.FormatInt(maximum, 10),
	})
	return b.api.sendText(ctx, chat, text, &telegramMarkup{Inline: [][]telegramButton{{{b.template(ctx, "automation_confirm_button", "ထပ်တလဲလဲသက်တမ်းတိုးရန် သဘောတူပြီး အတည်ပြုမည်", nil), "ac:" + flow.Token}}}})
}

func newAutomationTelegramFlow(kind, keyKind string, keyID, group, plan int64, trigger string, triggerValue, frequency int64, dataPolicy, timePolicy string, maximum, spending int64) (telegramTopupFlow, error) {
	token, err := operationUUID()
	if err != nil {
		return telegramTopupFlow{}, err
	}
	return telegramTopupFlow{Token: token, AutomationKind: kind, AutomationKeyKind: keyKind, AutomationKeyID: keyID, AutomationGroupID: group, AutomationGroupPlanID: plan, AutomationTrigger: trigger, AutomationTriggerValue: triggerValue, AutomationFrequency: frequency, AutomationDataPolicy: dataPolicy, AutomationTimePolicy: timePolicy, AutomationMaxExecutions: maximum, AutomationSpendingLimit: spending}, nil
}

func (b goTelegramBot) sendAutomationHelp(ctx context.Context, chat int64) error {
	return b.api.sendText(ctx, chat, b.template(ctx, "automation_help", "အလိုအလျောက်သက်တမ်းတိုးရန်: {renewal_command}", map[string]string{"renewal_command": "/automation_renew <o|f> <key_id> <plan_id> <frequency_days> <expiry|quota|expiry_or_quota> <trigger_value> <add|replace> <add|replace> <spending_limit_mmk> <max_executions>"}), nil)
}

func (b goTelegramBot) confirmCustomerAutomation(ctx context.Context, chat, customer int64, token string) error {
	var flowName, raw string
	if err := b.shop.QueryRowContext(ctx, `SELECT flow,payload_json FROM go_telegram_flows WHERE telegram_id=?`, customer).Scan(&flowName, &raw); err != nil || flowName != "automation-confirm" {
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_confirm_expired", "အတည်ပြုချက်သက်တမ်းကုန်သွားပါပြီ။ /automation ဖြင့် ပြန်စတင်ပါ။", nil), nil)
	}
	var flow telegramTopupFlow
	if json.Unmarshal([]byte(raw), &flow) != nil || flow.Token != token {
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_confirm_expired", "အတည်ပြုချက်သက်တမ်းကုန်သွားပါပြီ။ /automation ဖြင့် ပြန်စတင်ပါ။", nil), nil)
	}
	enabled := true
	input := automationMandateInput{IdempotencyKey: flow.Token, Kind: flow.AutomationKind, KeyKind: flow.AutomationKeyKind, KeyID: flow.AutomationKeyID, GroupID: flow.AutomationGroupID, GroupPlanID: flow.AutomationGroupPlanID, TriggerKind: flow.AutomationTrigger, FrequencyMinutes: flow.AutomationFrequency, TriggerValue: flow.AutomationTriggerValue, DataPolicy: flow.AutomationDataPolicy, TimePolicy: flow.AutomationTimePolicy, MaxPerExecutionMMK: flow.AutomationSpendingLimit, SpendingLimitMMK: flow.AutomationSpendingLimit, MaxExecutions: flow.AutomationMaxExecutions, NotificationEnabled: &enabled, Consent: true, ConsentRevision: automationConsentRevision}
	var price int64
	if err := b.shop.QueryRowContext(ctx, `SELECT price_mmk FROM group_plans WHERE id=? AND group_id=? AND active=1`, flow.AutomationGroupPlanID, flow.AutomationGroupID).Scan(&price); err != nil || price < 1 {
		_ = b.clearFlow(ctx, customer)
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_terms_changed", "Plan ပြောင်းလဲသွားပါပြီ။ ဈေးနှုန်းကို ပြန်စစ်ပြီး ထပ်မံသဘောတူပါ။", nil), nil)
	}
	input.MaxPerExecutionMMK = price
	if input.SpendingLimitMMK < price {
		_ = b.clearFlow(ctx, customer)
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_terms_changed", "သတ်မှတ်ငွေက Plan ဈေးနှုန်းထက်နည်းနေပါသည်။ ပြန်သတ်မှတ်ပါ။", nil), nil)
	}
	id, state, err := createCustomerAutomation(ctx, b.shop, customer, input, b.now())
	if err != nil {
		_ = b.clearFlow(ctx, customer)
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_terms_changed", "အတည်ပြုထားသော Plan သို့မဟုတ် ဈေးနှုန်း ပြောင်းလဲသွားပါပြီ။ ပြန်စတင်ပြီး စစ်ဆေးပါ။", nil), nil)
	}
	if err := b.clearFlow(ctx, customer); err != nil {
		return err
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "automation_customer_created", "အလိုအလျောက်ခွင့်ပြုချက်ကို သိမ်းပြီးပါပြီ။ ID: {mandate_id} · အခြေအနေ: {state}", map[string]string{"mandate_id": id, "state": b.template(ctx, "automation_state_"+state, state, nil)}), nil)
}

func (b goTelegramBot) revokeCustomerAutomationTelegram(ctx context.Context, chat, customer int64, id string) error {
	if err := revokeCustomerAutomation(ctx, b.shop, customer, id, b.now()); err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "automation_revoke_failed", "ဤအလိုအလျောက်ခွင့်ပြုချက်ကို ပိတ်၍မရပါ။", nil), nil)
	}
	return b.api.sendText(ctx, chat, b.template(ctx, "automation_revoked", "အလိုအလျောက်လုပ်ဆောင်မှုကို ပိတ်လိုက်ပါပြီ။ လက်ရှိစတင်ပြီးသားလုပ်ဆောင်မှုကိုသာ လုံခြုံစွာ ပြန်လည်စစ်ဆေးပါမည်။", nil), nil)
}

func automationDataLabel(b goTelegramBot, value string, ctx context.Context) string {
	if value == "replace" {
		return b.template(ctx, "automation_policy_replace", "ကျန်ပမာဏကို Plan quota ဖြင့် အစားထိုးမည်", nil)
	}
	return b.template(ctx, "automation_policy_add", "quota ထပ်ပေါင်းမည်", nil)
}
func automationTimeLabel(b goTelegramBot, value string, ctx context.Context) string {
	if value == "replace" {
		return b.template(ctx, "automation_policy_replace_time", "ယခုအချိန်မှ Plan သက်တမ်းအသစ်", nil)
	}
	return b.template(ctx, "automation_policy_extend", "လက်ရှိအနာဂတ် expiry မှ သက်တမ်းတိုးမည်", nil)
}
