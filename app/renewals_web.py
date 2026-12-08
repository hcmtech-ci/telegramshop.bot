"""Protected renewal review, approval, and reconciliation."""

import asyncio
import base64
from html import escape
import hmac
import json
import sqlite3
import time

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, read_simple_form, verify_csrf
from app.admin_layout import page
from app.database import renewals as store
from app.services import renewals as service


routes = web.RouteTableDef()
STATUS = {"pending": "စစ်ဆေးရန် ကျန်ရှိသည်", "reserved": "ငွေ ယာယီဖြတ်ထားသည်", "recovery": "ပြန်လည်စစ်ဆေးရန် လိုသည်",
          "complete": "ပြီးစီးသည်", "refunded": "ငွေပြန်အမ်းပြီး", "declined": "ပယ်ချပြီး"}
DATA_OPTIONS = {"add": "ကျန်ဒေတာထဲ ပလန်ဒေတာ ထပ်ပေါင်းရန်", "replace": "ကျန်ဒေတာကို ပလန်ဒေတာဖြင့် အစားထိုးရန်"}
TIME_OPTIONS = {"add": "လက်ရှိ ကုန်ဆုံးချိန်မှ စ၍ ရက်တိုးရန်၊ သက်တမ်းကုန်ပြီးပါက ယခုမှ စရန်",
                "replace": "ယခုမှ စ၍ ပလန်သက်တမ်းအသစ် သတ်မှတ်ရန်"}

def lookup_id(raw):
    if not raw.isascii() or not raw.isdecimal() or len(raw) > 19 or not 0 < int(raw) < 2**63:
        raise web.HTTPNotFound()
    return int(raw)


def title(row):
    kind = "Order" if row["key_kind"] == "o" else "Free key"
    return f'{kind} #{row["key_id"]} · {row["plan_name"]}'


def back_page(row, message, status):
    return page(f'သက်တမ်းတိုးမှု #{row["id"]}', f'<p class="notice{" error" if status >= 400 else ""}">{escape(message)}</p>'
                f'<p><a href="/renewals/{row["id"]}">တောင်းဆိုချက် စစ်ဆေးရန်</a></p>', status=status)


def preview_signature(request, encoded):
    return hmac.digest(request["token"].encode("ascii"), b"renewal-preview-v1:" + encoded, "sha256").hex()


def sign_preview(request, row, snapshot, data_policy, time_policy):
    data = {"id": row["id"], "snapshot": snapshot, "data": data_policy, "time": time_policy,
            "expires": int(time.time()) + 300}
    encoded = base64.urlsafe_b64encode(json.dumps(data, separators=(",", ":")).encode())
    return f"{encoded.decode('ascii')}.{preview_signature(request, encoded)}"


def check_preview(request, row, token):
    if len(token) > 4096:
        raise store.RenewalError("The preview expired. Review the current limits again.")
    try:
        packed, signature = token.split(".", 1)
        encoded = packed.encode("ascii")
        expected = preview_signature(request, encoded)
        if not signature.isascii() or not hmac.compare_digest(signature, expected):
            raise ValueError
        data = json.loads(base64.urlsafe_b64decode(encoded))
        if data["id"] != row["id"] or data["expires"] <= time.time():
            raise ValueError
        return data["snapshot"], data["data"], data["time"]
    except (ValueError, KeyError, TypeError):
        raise store.RenewalError("The preview expired. Review the current limits again.") from None


@routes.get("/renewals")
async def index(request):
    offset = request.query.get("offset", "0")
    if not offset.isascii() or not offset.isdecimal() or len(offset) > 9:
        raise web.HTTPBadRequest()
    offset = int(offset)
    rows = await asyncio.to_thread(store.renewal_page, offset)
    items = "".join(f'<li class="queue-row"><div><strong>#{row["id"]} {escape(title(row))}</strong> '
                    f'<span class="chip">{STATUS[row["status"]]}</span></div>'
                    f'<a class="control" href="/renewals/{row["id"]}" aria-label="#{row["id"]} တောင်းဆိုချက် ကြည့်ရန်">ကြည့်ရန်</a></li>'
                    for row in rows[:30])
    previous = f'<a href="/renewals?offset={max(0, offset-30)}">ယခင်</a>' if offset else ""
    older = f'<a href="/renewals?offset={offset+30}">နောက်ထပ်</a>' if len(rows) > 30 else ""
    return page("Key သက်တမ်းတိုးမှု", f'<ul class="records">{items}</ul><nav class="pager">{previous}{older}</nav>' if items else
                f'<p>သက်တမ်းတိုး တောင်းဆိုချက် မရှိပါ။</p>{previous}')


def limit_summary(before, target):
    old_limit = service.data_display(before["quota"] or None)
    used = before["up"] + before["down"]
    return f"""<dl>
<dt>Client ဖွင့်ထားမှု</dt><dd>{'Yes' if before["enabled"] else 'No'}</dd>
<dt>သုံးပြီး ဒေတာ</dt><dd>{service.data_display(used)}</dd>
<dt>လက်ရှိ ဒေတာကန့်သတ်ချက်</dt><dd>{old_limit}</dd>
<dt>လက်ရှိ ကျန်ဒေတာ</dt><dd>{service.data_display(service.remaining(before))}</dd>
<dt>လက်ရှိ ကုန်ဆုံးချိန်</dt><dd>{service.expiry_display(before["expiry"])}</dd>
<dt>ဒေတာကန့်သတ်ချက် အသစ်</dt><dd>{service.data_display(target["quota"])}</dd>
<dt>ကျန်ဒေတာ အသစ်</dt><dd>{service.data_display(target["quota"] - used)}</dd>
<dt>ကုန်ဆုံးချိန် အသစ်</dt><dd>{service.expiry_display(target["expiry"])}</dd></dl>"""


def select_policy(name, label, options, selected):
    values = "".join(f'<option value="{key}"{" selected" if key == selected else ""}>{escape(text)}</option>' for key, text in options.items())
    return f'<label>{label}<select name="{name}" required><option value="">လုပ်ဆောင်ပုံ ရွေးရန်</option>{values}</select></label>'


@routes.get(r"/renewals/{renewal_id:[0-9]{1,19}}")
async def detail(request, selected=None, error="", status=200):
    renewal_id = lookup_id(request.match_info["renewal_id"])
    row = await asyncio.to_thread(store.renewal_row, renewal_id)
    if row is None:
        raise web.HTTPNotFound()
    audit = await asyncio.to_thread(store.events, renewal_id)
    history = "".join(
        f'<li>{escape(item["created_at"])} · {escape(item["action"])}'
        + (f' · {escape(item["actor_username"])} (#{item["actor_account_id"]})' if item["actor_username"] else "")
        + (f' · {escape(item["detail"])}' if item["detail"] else "") + "</li>" for item in audit
    )
    token = csrf_input(request)
    form = ""
    if row["status"] == "pending":
        selected = request.query if selected is None else selected
        form = f"""<form class="fields" action="/renewals/{renewal_id}/preview" method="post">{token}
{select_policy("data_policy", "ဒေတာ", DATA_OPTIONS, selected.get("data_policy"))}
{select_policy("time_policy", "သက်တမ်း", TIME_OPTIONS, selected.get("time_policy"))}
<div><button class="primary">သက်တမ်းတိုးမည့် အချက်အလက် ကြည့်ရန်</button></div></form>
<form action="/renewals/{renewal_id}/decline" method="post">{token}<button>တောင်းဆိုချက် ပယ်ရန်</button></form>"""
    elif row["status"] in ("reserved", "recovery"):
        form = f"""<form action="/renewals/{renewal_id}/recover" method="post">{token}
<button class="primary">သိမ်းထားသော သက်တမ်းတိုးမှု ပြန်စစ်ရန်</button></form>"""
    limits = ""
    if row["before_json"]:
        limits = (f'<p>{DATA_OPTIONS[row["data_policy"]]}. {TIME_OPTIONS[row["time_policy"]]}.</p>'
                  + limit_summary(json.loads(row["before_json"]), json.loads(row["target_json"])))
    alert = f'<p class="notice error" role="alert">{escape(error)}</p>' if error else ""
    return page(f"သက်တမ်းတိုးမှု #{renewal_id}", f"""<a class="control" href="/renewals">စာရင်းသို့ ပြန်သွားရန်</a>
{alert}<section class="card editor"><h2>{escape(title(row))}</h2>
<p>{STATUS[row["status"]]} · Telegram ဖောက်သည် {row["user_id"]}</p>
<p>ပလန် {service.data_display(row["purchased_bytes"])} · {row["duration_days"]} ရက် · {row["price_mmk"]:,} MMK</p>
{limits}{form}</section><h2>လုပ်ဆောင်မှု မှတ်တမ်း</h2><ol>{history}</ol>""", status)


@routes.post(r"/renewals/{renewal_id:[0-9]{1,19}}/{action:preview|approve|recover|decline}")
async def review(request):
    renewal_id = lookup_id(request.match_info["renewal_id"])
    form = await read_simple_form(request)
    verify_csrf(request, form)
    row = await asyncio.to_thread(store.renewal_row, renewal_id)
    if row is None:
        raise web.HTTPNotFound()
    action = request.match_info["action"]
    try:
        if action == "preview":
            if row["status"] != "pending":
                raise store.RenewalError("This request is no longer awaiting review.")
            data_policy = form.get("data_policy", "")
            time_policy = form.get("time_policy", "")
            if data_policy not in service.POLICIES or time_policy not in service.POLICIES:
                raise store.RenewalError("Choose both a data policy and a time policy.")
            before, result = await service.preview(row, data_policy, time_policy)
            signed = sign_preview(request, row, before, data_policy, time_policy)
            return page(f'သက်တမ်းတိုးမည့် အချက်အလက် #{renewal_id}', f"""<section class="card"><h2>{escape(title(row))}</h2>
<p>{DATA_OPTIONS[data_policy]}. {TIME_OPTIONS[time_policy]}.</p>
<p>ပိုက်ဆံအိတ်မှ ဖြတ်မည့်ငွေ {row["price_mmk"]:,} MMK။ အတည်ပြုချိန်တွင် အသုံးပြုမှုနှင့် သက်တမ်းကို ပြန်စစ်ပါမည်။</p>
{limit_summary(before, result)}
<form action="/renewals/{renewal_id}/approve" method="post">{csrf_input(request)}
<input type="hidden" name="preview" value="{signed}">
<button class="primary">အတည်ပြုပြီး ပိုက်ဆံအိတ်မှ ဖြတ်ရန်</button></form>
<p><a class="control" href="/renewals/{renewal_id}?data_policy={data_policy}&amp;time_policy={time_policy}">လုပ်ဆောင်ပုံ ပြောင်းရန်</a></p></section>""")
        if action == "approve":
            before, data_policy, time_policy = check_preview(request, row, form.get("preview", ""))
            await service.approve(row, before, data_policy, time_policy, lambda: active_actor(request))
        elif action == "recover":
            await service.reconcile(row, lambda: active_actor(request))
        else:
            actor = await active_actor(request)
            if not await asyncio.to_thread(store.decline, renewal_id, actor):
                raise store.RenewalError("Only requests awaiting review can be declined.")
    except store.RenewalError as error:
        if action == "preview":
            return await detail(request, form, str(error), 409)
        return back_page(row, str(error), 409)
    except service.REMOTE_ERRORS:
        if action == "preview":
            return await detail(request, form, "မူလ Key ကို မစစ်ဆေးနိုင်ပါ။ Panel ကို စစ်ပြီး ပြန်ကြိုးစားပါ။", 502)
        return back_page(row, "The original client could not be verified. Check the panel and review the request.", 502)
    except sqlite3.Error:
        return back_page(row, "The renewal record could not be updated. Review its status before retrying.", 503)
    raise web.HTTPSeeOther(f"/renewals/{renewal_id}")
