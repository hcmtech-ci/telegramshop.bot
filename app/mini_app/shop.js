"use strict";

const telegram = window.Telegram?.WebApp;
const initData = telegram?.initData;
const status = document.querySelector("#status");
const sections = document.querySelector("#sections");
const content = document.querySelector("#content");
const heading = document.querySelector("#section-title");
const intro = document.querySelector("#intro");
const items = document.querySelector("#items");
const more = document.querySelector("#more");
const confirmDialog = document.querySelector("#confirm");
const refreshButton = document.querySelector("#refresh");
const walletTopUp = document.querySelector("#wallet-topup");
const historyOptions = document.querySelector("#history-options");
const loading = document.querySelector("#loading");
const shopName = document.querySelector("#shop-name");
const theme = document.querySelector("#theme");
const systemTheme = window.matchMedia("(prefers-color-scheme: dark)");

function applyTheme() {
  document.documentElement.dataset.theme = theme.value === "auto"
    ? (telegram?.colorScheme || (systemTheme.matches ? "dark" : "light"))
    : theme.value;
}
try {
  const stored = localStorage.getItem("telegramshop.mini.theme");
  if (stored === "dark" || stored === "light") theme.value = stored;
} catch { /* The Telegram WebView may restrict storage. */ }
applyTheme();
theme.addEventListener("change", () => {
  try { localStorage.setItem("telegramshop.mini.theme", theme.value); } catch { /* Session-only choice. */ }
  applyTheme();
});
telegram?.onEvent?.("themeChanged", applyTheme);
systemTheme.addEventListener?.("change", applyTheme);

const titles = {
  plans: "ရနိုင်သော ပလန်များ", payments: "KBZPay ဖြင့် ငွေဖြည့်ရန်",
  keys: "ကျွန်ုပ်၏ Key များ", orders: "အော်ဒါမှတ်တမ်း",
  renewals: "သက်တမ်းတိုး တောင်းဆိုချက်များ", support: "အကူအညီ မှတ်တမ်း",
};
const empty = {
  plans: "ဖွင့်ထားသော ပလန် မရှိသေးပါ။", payments: "KBZPay အကောင့် မဖွင့်ရသေးပါ။ ငွေမလွှဲပါနှင့်။",
  keys: "Key မရှိသေးပါ။", orders: "အော်ဒါ မရှိသေးပါ။", renewals: "သက်တမ်းတိုး တောင်းဆိုချက် မရှိသေးပါ။",
  support: "အကူအညီ စကားဝိုင်း မရှိသေးပါ။",
};
const errors = {
  launch: "အချိန်ကုန်သွားပါပြီ။ Telegram bot ရှိ Open Shop ကို ပြန်နှိပ်ပါ။",
  maintenance: "ဆိုင်ကို ယာယီပြုပြင်နေပါသည်။ နောက်မှ ပြန်ဖွင့်ပါ။",
  paused: "သင့်အကောင့်ကို ယာယီရပ်ထားပါသည်။ အကူအညီအတွက် bot chat သို့ ဆက်သွယ်ပါ။",
  changed: "ပလန်၊ အကောင့် သို့မဟုတ် Key ပြောင်းလဲသွားပါသည်။ စာမျက်နှာကို ပြန်ဖတ်ပြီး ထပ်ရွေးပါ။",
  insufficient: "ပိုက်ဆံအိတ် လက်ကျန် မလုံလောက်ပါ။",
  open_bot: "ဆိုင်သုံးနိုင်ရန် Telegram bot ထဲတွင် Start နှိပ်ပါ။",
  unavailable: "လောလောဆယ် ဆက်သွယ်၍ မရပါ။ ခဏစောင့်ပြီး ထပ်ကြိုးစားပါ။",
};
const statusLabels = {
  awaiting_admin: "Admin အတည်ပြုချက် စောင့်နေသည်", provisioning: "Key ပြင်ဆင်နေသည်", completed: "ပြီးမြောက်",
  pending: "ဆိုင်းငံ့", reserved: "စစ်ဆေးနေသည်", recovery: "ဆက်လက်စစ်ဆေးနေသည်",
  complete: "သက်တမ်းတိုးပြီး", refunded: "ငွေပြန်အမ်းပြီး", declined: "ပယ်ချပြီး", rejected: "ပယ်ချပြီး",
  cancelled: "ပယ်ဖျက်ပြီး", approved: "အတည်ပြုပြီး",
};
const receiptPolicy = {
  data: {add: "လက်ကျန်ဒေတာထဲ ထပ်ပေါင်း", replace: "ပလန်အသစ်၏ ဒေတာဖြင့် အစားထိုး"},
  time: {add: "လက်ရှိသက်တမ်းကို ထပ်တိုး", replace: "ယခုမှ သက်တမ်းအသစ် စတင်"},
};
const intents = new Map();
const qrUrls = new Set();
let viewer;
let page = "plans";
let selection = null;
let generation = 0;
let next = null;
let submitting = false;

function element(tag, value, className) {
  const node = document.createElement(tag);
  if (value != null) node.textContent = value;
  if (className) node.className = className;
  return node;
}

function action(label, handler, kind = "primary") {
  const button = element("button", label, kind);
  button.type = "button";
  button.addEventListener("click", handler);
  return button;
}

function notice(text, error = false) {
  status.hidden = !text;
  status.textContent = text;
  status.toggleAttribute("data-error", error);
}

function showError(error) {
  notice(errors[error.message] || errors.unavailable, true);
}

async function api(path, body, image = false) {
  const headers = {Authorization: `tma ${initData}`};
  if (body) headers["Content-Type"] = "application/json";
  const response = await fetch(`/mini/api/${path}`, {
    headers, method: body ? "POST" : "GET", body: body && JSON.stringify(body),
    credentials: "omit", cache: "no-store", redirect: "error",
  });
  if (!response.ok) {
    const result = await response.json().catch(() => ({}));
    throw new Error(result.error || "unavailable");
  }
  return image ? response.blob() : response.json();
}

function botChat(payload) {
  const url = `https://t.me/${viewer.bot_username}${payload ? `?start=${payload}` : ""}`;
  if (telegram?.openTelegramLink) telegram.openTelegramLink(url);
  else window.location.assign(url);
}

function mmk(value) {
  return `${BigInt(value).toLocaleString("en-US")} MMK`;
}

function fields(entries) {
  const list = element("dl", null, "fields");
  for (const [label, value] of entries) {
    const field = element("div");
    field.append(element("dt", label), element("dd", value ?? "မရရှိပါ"));
    list.append(field);
  }
  return list;
}

function card(title) {
  const node = element("article", null, "card");
  node.append(element("h3", title));
  return node;
}

function lockedDetails(record, quotaLabel, quota) {
  return fields([
    ["ဖောက်သည်", record.customer_name], ["Panel", record.panel_name],
    [quotaLabel, quota], ["သက်တမ်းကုန်မည့်ရက်", record.expiry_date],
  ]);
}

function confirmAction(title, copy, totalLabel, total) {
  if (typeof confirmDialog.showModal !== "function") {
    return Promise.resolve(window.confirm(`${title}\n\n${copy}\n${totalLabel} ${total}`));
  }
  document.querySelector("#confirm-title").textContent = title;
  document.querySelector("#confirm-copy").textContent = copy;
  document.querySelector("#confirm-total-label").textContent = totalLabel;
  document.querySelector("#confirm-total").textContent = total;
  confirmDialog.returnValue = "cancel";
  return new Promise((resolve) => {
    confirmDialog.addEventListener("close", () => resolve(confirmDialog.returnValue === "confirm"), {once: true});
    confirmDialog.showModal();
  });
}

async function choosePlan(plan, button) {
  if (submitting) return;
  const key = selection;
  submitting = true;
  button.disabled = true;
  try {
    const charged = !key && viewer.admin_free ? mmk("0") : mmk(plan.price_mmk);
    const title = key ? "သက်တမ်းတိုးရန် တောင်းဆိုမည်" : "ပလန် ဝယ်ယူမည်";
    const terms = `${plan.name}\n${plan.quota_gb} GB · ${plan.validity_days} ရက် · ${plan.device_limit} စက်`;
    const totalLabel = key ? "သက်တမ်းတိုး ပလန်တန်ဖိုး" : "အော်ဒါ စုစုပေါင်း";
    if (!await confirmAction(title, terms, totalLabel, charged)) return;
    notice("တောင်းဆိုချက် ဆောင်ရွက်နေပါသည်…");
    const body = {plan_id: plan.id, revision: plan.revision};
    if (key) {
      const result = await api("renewal", {...body, kind: key.kind, key_id: key.id});
      selection = null;
      await navigate("renewals");
      notice(result.created ? `သက်တမ်းတိုး တောင်းဆိုချက် #${result.id} တင်ပြီးပါပြီ။`
                            : `ရှိပြီးသား တောင်းဆိုချက် #${result.id} ကို စောင့်ဆိုင်းနေပါသည်။`);
    } else {
      const quote = `${plan.id}:${plan.revision}`;
      if (!intents.has(quote)) intents.set(quote, crypto.randomUUID().replaceAll("-", ""));
      const result = await api("purchase", {...body, intent: intents.get(quote)});
      intents.delete(quote);
      await Promise.all([loadSession(), navigate("orders")]);
      notice(result.id ? `အော်ဒါ #${result.id} တင်ပြီးပါပြီ။` : "ဤအော်ဒါကို တင်ပြီးဖြစ်ပါသည်။");
    }
  } catch (error) {
    showError(error);
  } finally {
    submitting = false;
    button.disabled = false;
  }
}

function planCard(plan) {
  const node = card(plan.name);
  node.classList.add("plan-card");
  node.append(element("p", mmk(plan.price_mmk), "price"), fields([
    ["ဒေတာ", `${plan.quota_gb} GB`], ["သက်တမ်း", `${plan.validity_days} ရက်`],
    ["စက်", `${plan.device_limit} စက်အထိ`],
  ]));
  const button = action(selection ? "ဤပလန်ဖြင့် သက်တမ်းတိုးမည်" : "ဝယ်ယူမည်", () => choosePlan(plan, button));
  node.append(button);
  return node;
}

function paymentCard(account, view) {
  const node = card(account.name);
  node.append(fields([["ဖုန်း / အကောင့်နံပါတ်", account.account_number]]));
  if (account.instructions) node.append(element("p", account.instructions, "pre"));
  if (account.has_qr) {
    const image = element("img", null, "qr");
    image.alt = "KBZPay QR";
    image.hidden = true;
    const pending = element("p", "QR ပုံ ရယူနေပါသည်…", "muted");
    pending.setAttribute("role", "status");
    node.append(pending, image);
    api(`payment/${account.id}/qr`, null, true).then((blob) => {
      if (view !== generation) return;
      const url = URL.createObjectURL(blob);
      qrUrls.add(url);
      image.src = url;
      image.hidden = false;
      pending.remove();
    }).catch(() => {
      if (view === generation) pending.textContent = "QR ပုံကို ပြန်ဖတ်၍ မရပါ။";
    });
  }
  node.append(action("Bot chat တွင် ငွေဖြည့်မည်", () => botChat(`shop_topup_${account.id}`)));
  return node;
}

function keyLink(label, value) {
  const details = element("div", null, "key-link");
  details.append(element("h4", label));
  if (typeof value === "string" && value.trim()) {
    const link = element("textarea");
    link.readOnly = true;
    link.rows = 2;
    link.value = value;
    link.setAttribute("aria-label", label);
    const copyStatus = element("p", null, "muted");
    copyStatus.setAttribute("role", "status");
    const copy = action("ကူးယူမည်", async () => {
      try {
        await navigator.clipboard.writeText(link.value);
        copyStatus.textContent = "လင့်ခ် ကူးယူပြီးပါပြီ။";
      } catch {
        link.focus();
        link.select();
        copyStatus.textContent = "ရွေးထားသော လင့်ခ်ကို ကူးယူပါ။";
      }
    }, "quiet");
    copy.setAttribute("aria-label", `${label} ကူးယူမည်`);
    details.append(copy, link, copyStatus);
  } else {
    details.append(element("p", "မရရှိပါ", "muted"));
  }
  return details;
}

function keyCard(key) {
  const node = card(`${key.plan || "Key"} · #${key.id}`);
  const usage = key.usage;
  const unavailable = "မရရှိပါ";
  const unlimited = "အကန့်အသတ်မရှိ";
  const expiry = usage?.expiry_state === "expired" ? usage.expiry + " · သက်တမ်းကုန်ပြီ"
    : usage?.expiry || (usage?.expiry_state === "first_use" ? "ပထမဆုံးအသုံးပြုချိန်မှ စမည်"
      : usage?.expiry_state === "unlimited" ? unlimited : unavailable);
  const days = usage?.days != null ? usage.days + " ရက်" : expiry;
  node.append(element("p", key.enabled ? "အသုံးပြုနိုင်သည်" : "ပိတ်ထားသည်", "muted"),
    lockedDetails({...key, expiry_date: expiry}, "ဒေတာကန့်သတ်ချက်", usage ? usage.quota ?? unlimited : unavailable),
    fields([["ကျန်ဒေတာ", usage ? usage.remaining ?? unlimited : unavailable], ["ကျန်ရက်", days]]),
    keyLink("Subscription Link", key.subscription),
    keyLink("Config Key", key.config_uri));
  node.append(action("သက်တမ်းတိုးမည်", () => {
    selection = key;
    navigate("plans");
  }));
  return node;
}

function orderCard(order) {
  const node = card(`${order.plan} · #${order.id}`);
  node.append(fields([
    ["အခြေအနေ", order.deleted ? "Key ဖျက်ပြီး" : statusLabels[order.status] || order.status],
    ["ပေးချေငွေ", mmk(order.price_mmk)], ["ဒေတာ", order.quota_gb ? `${order.quota_gb} GB` : null],
    ["သက်တမ်း", order.validity_days ? `${order.validity_days} ရက်` : `${order.months} လ`],
    ["စက်အရေအတွက်", order.devices], ["တင်သည့်အချိန်", order.created],
  ]));
  return node;
}

function renewalCard(record) {
  const node = card(`${record.plan_name} · #${record.id}`);
  node.append(fields([
    ["အခြေအနေ", statusLabels[record.status] || record.status], ["ပလန်တန်ဖိုး", mmk(record.price_mmk)],
    ["မူလ Key", `#${record.key_id}`], ["တောင်းဆိုသည့်အချိန်", record.created_at],
    ["ဒေတာကိုင်တွယ်ပုံ", receiptPolicy.data[record.data_policy]], ["သက်တမ်းကိုင်တွယ်ပုံ", receiptPolicy.time[record.time_policy]],
  ]));
  if (record.receipt) node.append(lockedDetails(record.receipt, "သက်တမ်းတိုးချိန် ကျန်ဒေတာ", record.receipt.data_quota));
  return node;
}

function supportCard(record) {
  const node = card(record.direction === "incoming" ? "သင်" : "အကူအညီအဖွဲ့");
  node.append(element("time", record.created_at, "muted"));
  if (record.body) node.append(element("p", record.body, "pre"));
  if (record.kind !== "text") node.append(element("p", "ပူးတွဲဖိုင်ကို Telegram chat တွင် ကြည့်နိုင်ပါသည်။", "muted"));
  return node;
}

const renderers = {plans: planCard, payments: paymentCard, keys: keyCard,
  orders: orderCard, renewals: renewalCard, support: supportCard};

async function loadSession() {
  viewer = await api("session");
  document.querySelector("#customer").textContent = viewer.telegram_name || viewer.name || "";
  document.querySelector("#balance").textContent = mmk(viewer.balance);
  document.querySelector("#telegram-name").textContent = viewer.telegram_name || "မရရှိပါ";
  document.querySelector("#telegram-id").textContent = viewer.telegram_id || "မရရှိပါ";
  document.querySelector("#profile").hidden = false;
}

function renderIntro(section) {
  intro.replaceChildren();
  if (section === "plans" && selection) {
    intro.append(element("p", `Key #${selection.id} အတွက် ပလန်ရွေးပါ။ Admin က ကျန်ဒေတာနှင့် သက်တမ်းကို ထပ်ပေါင်းမည်၊ အသစ်ဖြင့် အစားထိုးမည်ကို ရွေးပါမည်။`, "guidance"),
      action("Key စာရင်းသို့ ပြန်မည်", () => navigate("keys"), "quiet"));
  } else if (section === "payments") {
    intro.append(element("p", "ငွေမလွှဲမီ Bot chat တွင် လက်ခံအကောင့်နှင့် ပမာဏကို အရင်အတည်ပြုပါ။ ငွေလွှဲပြီးနောက် ပြေစာကို ထို chat ထဲ ပုံအဖြစ် ပို့ပါ။", "guidance"));
  } else if (section === "renewals") {
    intro.append(element("p", "Admin က ကျန်ဒေတာနှင့် သက်တမ်းကို ထပ်ပေါင်းမည်၊ အသစ်ဖြင့် အစားထိုးမည်ကို ရွေးပါမည်။", "guidance"));
  } else if (section === "support") {
    intro.append(element("p", "စာပို့ရန်နှင့် ပူးတွဲဖိုင်များကြည့်ရန် Telegram chat ကို သုံးပါ။", "guidance"),
      action("အကူအညီ chat ဖွင့်မည်", () => botChat("shop_support"), "quiet"));
  }
}

async function loadItems(section, view, offset = 0) {
  more.disabled = true;
  loading.hidden = false;
  items.setAttribute("aria-busy", "true");
  try {
    const data = await api(`list/${section}?offset=${offset}`);
    if (view !== generation) return;
    items.append(...data.items.map((item) => renderers[section](item, view)));
    if (offset === 0 && !data.items.length) items.append(element("p", empty[section], "empty-state"));
    next = data.next;
    more.hidden = next === null;
  } catch (error) {
    if (view === generation) {
      if (offset === 0) {
        const state = element("div", null, "card");
        const message = element("p", errors[error.message] || errors.unavailable);
        message.setAttribute("role", "alert");
        state.append(message, action("ထပ်ကြိုးစားမည်", () => navigate(section), "quiet"));
        items.append(state);
      } else {
        showError(error);
      }
    }
  } finally {
    if (view === generation) {
      more.disabled = false;
      loading.hidden = true;
      items.setAttribute("aria-busy", "false");
    }
  }
}

async function navigate(section) {
  page = section;
  if (section !== "plans") selection = null;
  const view = ++generation;
  for (const url of qrUrls) URL.revokeObjectURL(url);
  qrUrls.clear();
  notice("");
  next = null;
  more.hidden = true;
  items.replaceChildren();
  items.dataset.section = section;
  heading.textContent = titles[section];
  shopName.hidden = section !== "plans";
  const history = section === "orders" || section === "renewals";
  historyOptions.hidden = !history;
  for (const button of historyOptions.querySelectorAll("button")) {
    button.setAttribute("aria-pressed", String(button.dataset.view === section));
  }
  for (const button of sections.querySelectorAll("button")) {
    if (button.dataset.view === (history ? "orders" : section)) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
  renderIntro(section);
  await loadItems(section, view);
}

function openTab(event) {
  const view = event.target.closest("button")?.dataset.view;
  if (view) {
    navigate(view);
    heading.focus();
  }
}
sections.addEventListener("click", openTab);
historyOptions.addEventListener("click", openTab);
walletTopUp.addEventListener("click", () => {
  navigate("payments");
  heading.focus();
});
more.addEventListener("click", () => {
  if (next !== null) loadItems(page, generation, next);
});
refreshButton.addEventListener("click", async () => {
  try {
    await loadSession();
    await navigate(page);
  } catch (error) {
    showError(error);
  }
});

async function start() {
  telegram?.ready();
  telegram?.expand();
  if (!initData) {
    notice("ဒီဆိုင်ကို Telegram bot ရှိ Open Shop ခလုတ်မှ ဖွင့်ပါ။", true);
    return;
  }
  try {
    await loadSession();
    sections.hidden = false;
    content.hidden = false;
    walletTopUp.hidden = false;
    await navigate("plans");
  } catch (error) {
    showError(error);
  }
}

start();
