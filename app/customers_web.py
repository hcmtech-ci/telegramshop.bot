"""Protected customer views and manual 3x-UI key issuance."""

import asyncio
import json
from html import escape
import re
import secrets
from urllib.parse import urlencode

import aiohttp
from aiohttp import web

from app.admin_forms import active_actor, csrf_input, input_field, read_simple_form, verify_csrf
from app.admin_layout import edit_page, page
from app.database import customer_shop, manual_keys as store, panels, shop_settings
from app.database.renewals import key_operation, RenewalError
from app.integrations.xui.client import XUIError, XUIPanel
from app.services import key_provisioning, panel_status
from app.support_web import SUPPORT_BOT


routes = web.RouteTableDef()
PAGE = 24
HISTORY_PAGE = 20
SUPPORTED = {"vless", "vmess", "trojan", "shadowsocks"}
PANEL_ERRORS = (XUIError, panel_status.PanelInputError, OSError, asyncio.TimeoutError, ValueError)


def authorized(request):
    if request["account"]["role"] not in ("owner", "admin"):
        raise web.HTTPForbidden()


def number(value, minimum=1):
    if not isinstance(value, str) or not re.fullmatch(r"[0-9]{1,19}", value):
        raise ValueError("ကိန်းဂဏန်း မှန်ကန်စွာ ထည့်ပါ။")
    result = int(value)
    if not minimum <= result <= customer_shop.MAX_SQLITE_INTEGER:
        raise ValueError("လက်ခံနိုင်သော အရေအတွက်ကို ထည့်ပါ။")
    return result


def resource_id(value):
    try:
        return number(value)
    except ValueError:
        raise web.HTTPNotFound() from None


def telegram_id(value):
    result = number(value)
    if result >= 2**52:  # Match the numeric ID range accepted by Telegram Mini App authentication.
        raise ValueError("Telegram ID ကို စစ်ဆေးပါ။")
    return result


def page_offset(request):
    value = request.query.get("offset", "0")
    if not re.fullmatch(r"[0-9]{1,9}", value):
        raise web.HTTPBadRequest()
    return int(value)


def pagination(path, offset, page_size, has_more, params):
    links = []
    for label, pos in (("ယခင်", max(offset - page_size, 0)), ("နောက်ထပ်", offset + page_size)):
        if (label == "ယခင်" and offset) or (label == "နောက်ထပ်" and has_more):
            query = escape(urlencode({**params, "offset": pos}))
            links.append(f'<a class="control" href="{path}?{query}">{label}</a>')
    return f'<nav class="pager">{"".join(links)}</nav>' if links else ""


def identity(row):
    username = f' · @{escape(row["username"])}' if row["username"] else ""
    return f'{escape(row["name"] or "အမည်မရှိ")}{username} · Telegram ID {row["id"]}'


@routes.get("/customers")
async def index(request):
    authorized(request)
    search = request.query.get("q", "").strip()[:100]
    keys = request.query.get("keys") == "1"
    balance = request.query.get("balance") == "1"
    offset = page_offset(request)
    rows, pending = await asyncio.gather(
        asyncio.to_thread(store.customer_page, search.lstrip("@"), keys, balance, offset, PAGE),
        asyncio.to_thread(store.recovery_queue),
    )
    cards = "".join(f"""<li class="queue-row"><div><strong>{identity(row)}</strong>
<p>လက်ကျန် {row["balance"]:,} MMK · Key {row["keys"]} ခု</p></div>
<a class="control" href="/customers/{row["id"]}">ကြည့်ရန်</a></li>""" for row in rows[:PAGE])
    recovery = "".join(f'<li><a class="control" href="/customers/issues/{row["id"]}">#{row["id"]} စစ်ဆေးရန်</a></li>'
                       for row in pending)
    queue = (f'<details class="card"><summary>မပြီးသေးသော Key ထုတ်ပေးမှုများ ({len(pending)})</summary>'
             f'<ul class="records">{recovery}</ul></details>' if pending else "")
    return page("ဖောက်သည်များ", f"""<div class="actions record-bar">
<a class="control primary" href="/customers/issue">+ Key ထုတ်ပေးရန်</a></div>
<form class="card fields" action="/customers" method="get">
{input_field({"q": search}, "q", "အမည်၊ @username သို့မဟုတ် Telegram ID", 'maxlength="100"')}
<div class="actions"><label class="check"><input type="checkbox" name="keys" value="1"{" checked" if keys else ""}> Key ရှိသူ</label>
<label class="check"><input type="checkbox" name="balance" value="1"{" checked" if balance else ""}> လက်ကျန်ငွေရှိသူ</label>
<button>ရှာရန်</button></div></form>
{queue}<ul class="records">{cards or "<li>ဖောက်သည် မတွေ့ပါ။</li>"}</ul>
{pagination("/customers", offset, PAGE, len(rows) > PAGE, {"q": search, "keys": int(keys), "balance": int(balance)})}""")


def key_summary(row):
    try:
        info = json.loads(row["client_info"])
        if not isinstance(info, dict):
            info = {}
    except (TypeError, ValueError):
        info = {}
    panel = row["panel_name"] or info.get("panel_name")
    return f"""<li><strong>{escape(row["plan"] or "Key")} · #{row["id"]}</strong>
<p>Panel {escape(str(panel or "မရရှိပါ"))} · Inbound #{row["inbound_id"] or "—"} {escape(str(info.get("inbound") or ""))}
· သက်တမ်းကုန်ချိန် {escape(str(info.get("expiry_text") or "မရရှိပါ"))}</p></li>"""


@routes.get(r"/customers/{user_id:[0-9]{1,19}}")
async def details(request):
    authorized(request)
    user_id = resource_id(request.match_info["user_id"])
    offset = page_offset(request)
    user = await asyncio.to_thread(store.customer, user_id)
    if user is None:
        raise web.HTTPNotFound()
    history = await asyncio.to_thread(store.customer_history, user_id, offset, HISTORY_PAGE)
    statuses = {"pending": "စောင့်ဆိုင်းနေသည်", "approved": "အတည်ပြုပြီး", "rejected": "ပယ်ပြီး",
                "awaiting_admin": "Admin စစ်ဆေးရန်", "completed": "ပြီးစီးပြီ", "complete": "ပြီးစီးပြီ",
                "refunded": "ငွေပြန်အမ်းပြီး", "declined": "ပယ်ပြီး", "recovery": "ပြန်စစ်ရန်",
                "reserved": "ငွေချန်ထားသည်", "provisioning": "Key ထုတ်နေသည်", "cancelled": "ပယ်ဖျက်ပြီး"}
    sections = []
    for field, label in (("keys", "Key များ"), ("topups", "ငွေဖြည့်မှုများ"), ("purchases", "ဝယ်ယူမှုများ"),
                         ("renewals", "သက်တမ်းတိုးမှုများ")):
        if field == "keys":
            items = "".join(key_summary(row) for row in history[field][:HISTORY_PAGE])
        else:
            items = "".join(f'<li>#{row["id"]} · {escape(dict(row).get("plan") or label)}'
                            f' · {row["amount"]:,} MMK · {escape(statuses.get(row["status"], row["status"]))}'
                            f'<br><time>{escape(row["created"])}</time></li>' for row in history[field][:HISTORY_PAGE])
        sections.append(f'<section class="card"><h2>{label}</h2><ul class="records">{items or "<li>မရှိသေးပါ။</li>"}</ul></section>')
    path = f"/customers/{user_id}"
    return page("ဖောက်သည် အချက်အလက်", f"""<div class="actions">
<a class="control" href="/customers">စာရင်းသို့ ပြန်ရန်</a>
<a class="control primary" href="/customers/issue?user_id={user_id}">+ Key ထုတ်ပေးရန်</a></div>
<section class="card"><h2>{identity(user)}</h2><p>လက်ကျန်ငွေ {user["balance"]:,} MMK</p></section>
<div class="grid record-grid">{"".join(sections)}</div>
{pagination(path, offset, HISTORY_PAGE, any(len(rows) > HISTORY_PAGE for rows in history.values()), {})}""")


def choices(name, label, records, selected="", first="ရွေးပါ"):
    options = "".join(f'<option value="{escape(str(key))}"{" selected" if str(key) == str(selected) else ""}>'
                      f'{escape(text)}</option>' for key, text in records)
    return f'<label>{label}<select name="{name}"><option value="">{first}</option>{options}</select></label>'


def connection(panel):
    password = panel_status.decrypt_password(panel_status.credential_cipher(), panel)
    return XUIPanel(panel_status.management_url(panel["base_url"]), panel["username"], password,
                    panel["share_host"], strict=True, resolver=panel_status.PanelResolver(),
                    timeout=aiohttp.ClientTimeout(total=7))


async def selected_inbounds(panel):
    async with connection(panel) as api:
        return {row["id"]: f'#{row["id"]} · {row.get("remark") or row["protocol"]}'
                for row in await panel_status.read_inbounds(api)
                if row.get("enable") is True and row.get("protocol") in SUPPORTED and type(row.get("id")) is int}


async def issue_editor(request, values, error="", status=200):
    uid, panel_id = values.get("user_id", ""), values.get("panel_id", "")
    all_panels = await asyncio.to_thread(panels.panel_rows)
    available = [(row["id"], row["name"] or f'Panel #{row["id"]}') for row in all_panels if row["enabled"]]
    lookup = f"""<form class="fields" method="get" action="/customers/issue">
{input_field(values, "user_id", "Telegram ID", 'required inputmode="numeric" maxlength="19" pattern="[0-9]+"')}
{choices("panel_id", "Panel", available, panel_id)}<div><button>ဖောက်သည်နှင့် Inbound များ ရှာရန်</button></div></form>"""
    form = ""
    if str(uid).isdigit() and str(panel_id).isdigit():
        try:
            user_id, requested_panel = telegram_id(uid), number(panel_id)
            panel = next((row for row in all_panels if row["enabled"] and row["id"] == requested_panel), None)
            if panel is None:
                raise ValueError
            known, plans, inbounds = await asyncio.gather(
                asyncio.to_thread(store.customer, user_id),
                asyncio.to_thread(shop_settings.entries, "shop_plans"),
                asyncio.wait_for(selected_inbounds(panel), timeout=10),
            )
        except PANEL_ERRORS:
            return edit_page("Key ထုတ်ပေးရန်", lookup, "/customers", error or "ဖောက်သည် ID သို့မဟုတ် Panel ကို စစ်ဆေးပါ။", status if error else 400)
        if not inbounds:
            return edit_page("Key ထုတ်ပေးရန်", lookup, "/customers", "အသုံးပြုနိုင်သော Inbound မရှိပါ။", 400)
        fields = {**values}
        if known and known["name"]:
            recipient = (f'<p>Telegram ID {user_id} · လက်ကျန် {known["balance"]:,} MMK</p>'
                         + input_field(dict(known), "name", "ဖောက်သည်အမည်", "readonly")
                         + input_field({"username": "@" + known["username"] if known["username"] else ""},
                                       "username", "@username", "readonly"))
        else:
            recipient = (f'<p>Telegram ID {user_id} · ဖောက်သည်အသစ်</p>'
                         + input_field(fields, "name", "ဖောက်သည်အမည်", 'required maxlength="100"')
                         + input_field(fields, "username", "@username (ထည့်လိုပါက)", 'maxlength="33"'))
        catalog = [(p["id"], f'{p["name"]} · {p["quota_gb"]} GB · {p["validity_days"]} ရက် · {p["price_mmk"]:,} MMK')
                   for p in plans if p["active"]]
        nonce = values.get("nonce", "")
        if not re.fullmatch(r"[0-9a-f]{32}", nonce):
            nonce = secrets.token_hex(16)
        form = f"""<hr><h2>Key အချက်အလက်</h2>
<form class="fields" method="post" action="/customers/issue">{csrf_input(request)}
<input type="hidden" name="nonce" value="{nonce}">
<input type="hidden" name="user_id" value="{user_id}"><input type="hidden" name="panel_id" value="{requested_panel}">
{recipient}{choices("inbound_id", "Inbound", inbounds.items(), fields.get("inbound_id", ""))}
{choices("plan_id", "ပလန်", catalog, fields.get("plan_id", ""), "စိတ်ကြိုက် သတ်မှတ်ရန်")}
<details{" open" if not fields.get("plan_id") else ""}><summary>စိတ်ကြိုက် ပလန်အတွက်သာ</summary>
{input_field(fields, "quota_gb", "ဒေတာ (GB)", 'inputmode="decimal" maxlength="12"')}
{input_field(fields, "days", "သက်တမ်း (ရက်)", 'inputmode="numeric" maxlength="7"')}
{input_field(fields, "devices", "စက်အရေအတွက်", 'inputmode="numeric" maxlength="9"')}
{input_field(fields, "amount", "Wallet ဖြတ်ငွေ (MMK)", 'inputmode="numeric" maxlength="19"')}
</details>
{choices("payment", "ပေးချေမှု", [("free", "အခမဲ့"), ("wallet", "Wallet မှ ဖြတ်မည်")], fields.get("payment", "free"))}
<div><button class="primary">အချက်အလက် စစ်ဆေးရန်</button></div></form>"""
    return edit_page("Key ထုတ်ပေးရန်", lookup + form, "/customers", error, status)


@routes.get("/customers/issue")
async def issue_form(request):
    authorized(request)
    return await issue_editor(request, dict(request.query))


async def make_quote(form):
    user_id = telegram_id(form.get("user_id"))
    panel_id, inbound_id = (number(form.get(field)) for field in ("panel_id", "inbound_id"))
    user, panel = await asyncio.gather(asyncio.to_thread(store.customer, user_id),
                                       asyncio.to_thread(panels.panel_row, panel_id))
    if panel is None or not panel["enabled"]:
        raise ValueError("အသုံးပြုနိုင်သော Panel ကို ရွေးပါ။")
    if user is None or not user["name"]:
        name = form.get("name", "").strip()
        username = form.get("username", "").strip().removeprefix("@")
        if not name or len(name) > 100 or not all(char.isprintable() for char in name):
            raise ValueError("ဖောက်သည်အမည် မှန်ကန်စွာ ထည့်ပါ။")
        if username and not re.fullmatch(r"[A-Za-z0-9_]{5,32}", username):
            raise ValueError("Telegram username ကို စစ်ဆေးပါ။")
    else:
        name, username = user["name"], user["username"]
    payment = form.get("payment")
    if payment not in ("free", "wallet"):
        raise ValueError("အခမဲ့ သို့မဟုတ် Wallet ကို ရွေးပါ။")
    plan_id = number(form["plan_id"]) if form.get("plan_id") else None
    if plan_id is not None:
        plan = await asyncio.to_thread(customer_shop.plan_quote, plan_id)
        if plan is None:
            raise ValueError("အသုံးပြုနိုင်သော ပလန်ကို ရွေးပါ။")
        quota, days, devices, price, label = (plan[k] for k in
            ("quota_gb", "validity_days", "device_limit", "price_mmk", "name"))
    else:
        quota = form.get("quota_gb", "")
        if not re.fullmatch(r"[0-9]{1,8}(?:\.[0-9]{1,3})?", quota):
            raise ValueError("ဒေတာပမာဏ (GB) ကို စစ်ဆေးပါ။")
        days, devices = number(form.get("days")), number(form.get("devices"))
        price = number(form.get("amount")) if payment == "wallet" else 0
        label = "စိတ်ကြိုက် ပလန်"
    if not 0 < devices < 2**31 or (payment == "wallet" and not 0 < price <= customer_shop.MAX_SQLITE_INTEGER):
        raise ValueError("စက်အရေအတွက်နှင့် ဖြတ်မည့်ငွေကို စစ်ဆေးပါ။")
    days = customer_shop.validate_validity(days)
    quota_bytes = customer_shop.quota_bytes(quota)
    inbounds = await asyncio.wait_for(selected_inbounds(panel), timeout=10)
    if inbound_id not in inbounds:
        raise ValueError("အသုံးပြုနိုင်သော Inbound ကို ရွေးပါ။")
    return {"user_id": user_id, "name": name, "username": username or None, "panel_id": panel_id,
            "panel_name": panel["name"], "panel_revision": panels.revision(panel), "inbound_id": inbound_id,
            "inbound": inbounds[inbound_id], "plan": label, "plan_id": plan_id, "quota_gb": quota,
            "quota_bytes": quota_bytes, "days": days, "devices": devices,
            "amount": price if payment == "wallet" else 0}


@routes.post("/customers/issue")
async def preview(request):
    authorized(request)
    form = await read_simple_form(request)
    verify_csrf(request, form)
    nonce = form.get("nonce", "")
    if not re.fullmatch(r"[0-9a-f]{32}", nonce):
        raise web.HTTPBadRequest()
    try:
        quote = await make_quote(form)
        issue_id = await asyncio.to_thread(store.draft, nonce, quote, await active_actor(request))
    except ValueError as error:
        message = str(error) if not isinstance(error, panel_status.PanelInputError) else "Panel ဆက်တင်များကို စစ်ဆေးပါ။"
        return await issue_editor(request, dict(form), message, 400)
    except (XUIError, OSError, asyncio.TimeoutError):
        return await issue_editor(request, dict(form), "Panel မှ Inbound များကို မဖတ်နိုင်ပါ။", 502)
    raise web.HTTPSeeOther(f"/customers/issues/{issue_id}")


async def issue_row(request):
    authorized(request)
    row = await asyncio.to_thread(store.read, resource_id(request.match_info["issue_id"]))
    if row is None or (row["status"] == "draft" and row["actor_id"] != request["account"]["id"]):
        raise web.HTTPNotFound()
    return row


def issue_result(request, row, error="", status=200):
    quote = row["quote"]
    target = f'/customers/issues/{row["id"]}'
    token = csrf_input(request)
    state = row["status"]
    operation = "confirm" if state == "draft" else "retry"
    labels = {"draft": "အတည်ပြုပြီး Key ထုတ်ရန်", "reserved": "Key ထပ်စစ်ပြီး ဆက်လုပ်ရန်",
              "uncertain": "Panel တွင် ထုတ်ပြီးသား Key ကို ပြန်စစ်ရန်"}
    action = (f'<form method="post" action="{target}/{operation}">{token}'
              f'<button class="primary">{labels[state]}</button></form>' if state in labels else "")
    if state == "reserved":
        action += (f'<details><summary>ရပ်ရန်</summary><form method="post" action="{target}/cancel">{token}'
                   '<button class="danger">ပယ်ဖျက်မှု အတည်ပြုရန်</button></form></details>')
    if state == "uncertain":
        action += "<p>Panel မှ အဖြေ မသေချာပါ။ မူလ Key ကိုသာ ပြန်စစ်မည်။ Key အသစ် မထုတ်ပါ။</p>"
    if state == "issued":
        action = ("<p class='notice'>Key ထုတ်ပေးပြီး · Telegram သို့ ပို့ပြီးပါပြီ။</p>" if row["delivered_at"] else
                  "<p class='notice'>Key ထုတ်ပေးပြီး · Telegram သို့ ပို့ရန် ကျန်ရှိပါသည်။</p>")
        action += f'<a class="control" href="/customers/{quote["user_id"]}">ဖောက်သည် Key များ</a>'
    if state == "cancelled":
        action = "<p>ပယ်ဖျက်ပြီးပါပြီ။ ဖြတ်ထားသည့်ငွေကို ပြန်အမ်းပြီးပါပြီ။</p>"
    if state == "draft":
        edit_query = urlencode({"user_id": quote["user_id"], "panel_id": quote["panel_id"]})
        action += f'<a class="control" href="/customers/issue?{escape(edit_query)}">ရွေးချယ်မှု ပြောင်းရန်</a>'
    return edit_page(f"Key ထုတ်ပေးမှု #{row['id']}", f"""
<h2>{escape(quote["name"])} · Telegram ID {quote["user_id"]}</h2>
<p>{escape(quote["panel_name"] or "Panel")} · {escape(quote["inbound"])}</p>
<dl class="metrics"><div><dt>ဒေတာ</dt><dd>{escape(str(quote["quota_gb"]))} GB</dd></div>
<div><dt>သက်တမ်း</dt><dd>{quote["days"]} ရက်</dd></div>
<div><dt>စက်အရေအတွက်</dt><dd>{quote["devices"]}</dd></div>
<div><dt>Wallet ဖြတ်ငွေ</dt><dd>{quote["amount"]:,} MMK</dd></div></dl>
<div class="actions">{action}</div>""", "/customers", error, status)


@routes.get(r"/customers/issues/{issue_id:[0-9]{1,19}}")
async def issue_details(request):
    return issue_result(request, await issue_row(request))


@routes.post(r"/customers/issues/{issue_id:[0-9]{1,19}}/{action:confirm|retry|cancel}")
async def apply(request):
    row = await issue_row(request)
    form = await read_simple_form(request)
    verify_csrf(request, form)
    actor = await active_actor(request)
    issue_id, action = row["id"], request.match_info["action"]
    try:
        # The persistent status and the lock jointly prevent concurrent charges or panel writes.
        with key_operation("manual", issue_id):
            row = await issue_row(request)
            quote, state = row["quote"], row["status"]
            if state in ("issued", "cancelled"):
                raise web.HTTPSeeOther(f"/customers/issues/{issue_id}")
            if action == "cancel":
                await asyncio.to_thread(store.cancel, row, actor)
                raise web.HTTPSeeOther(f"/customers/issues/{issue_id}")
            if state == "draft" and action != "confirm":
                raise web.HTTPBadRequest()
            panel = await asyncio.to_thread(panels.panel_row, quote["panel_id"])
            if panel is None or not panel["enabled"] or panels.revision(panel) != quote["panel_revision"]:
                raise store.IssueError("Panel ဆက်တင်များ ပြောင်းထားပါသည်။ မူလ Panel ကို Admin မှ စစ်ဆေးပါ။")
            if state == "draft":
                await asyncio.to_thread(store.reserve, row, actor)

            async def before_write():
                await active_actor(request)
                await asyncio.to_thread(store.attempting, issue_id, actor)

            async def provision():
                async with connection(panel) as api:
                    return await key_provisioning.provision(
                        api, panel, quote["inbound_id"], quote["user_id"], quote["plan"], 0, quote["devices"],
                        issue_id, duration_days=quote["days"], quota_bytes=quote["quota_bytes"],
                        manual_name=quote["name"], before_write=before_write if state != "uncertain" else None,
                        reconcile_only=state == "uncertain", manual_free=not quote["amount"])

            info = await asyncio.wait_for(provision(), timeout=18)
            await asyncio.to_thread(store.finish, row, info, actor)
            bot = request.app.get(SUPPORT_BOT)
            sent = False
            if bot is not None:
                try:
                    await asyncio.wait_for(key_provisioning.send_key(
                        bot, quote["user_id"], quote["name"], info, quote["quota_bytes"]), timeout=8)
                    sent = True
                except Exception:
                    # Delivery does not roll back an issued key or expose Telegram details.
                    pass
            await asyncio.to_thread(store.delivery, issue_id, actor, sent)
    except (store.IssueError, RenewalError) as error:
        return issue_result(request, await issue_row(request), str(error), 409)
    except PANEL_ERRORS:
        return issue_result(request, await issue_row(request), "Key ထုတ်ပေးမှုကို မအတည်ပြုနိုင်ပါ။ လက်ရှိအခြေအနေကို စစ်ဆေးပါ။", 502)
    raise web.HTTPSeeOther(f"/customers/issues/{issue_id}")
