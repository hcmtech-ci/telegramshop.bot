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
STATUS = {"pending": "Awaiting review", "reserved": "Wallet reserved", "recovery": "Needs reconciliation",
          "complete": "Completed", "refunded": "Refunded", "declined": "Declined"}
DATA_OPTIONS = {"add": "Add plan data to the current remaining quota", "replace": "Replace remaining quota with the plan quota"}
TIME_OPTIONS = {"add": "Add plan days to future expiry, or start now if expired",
                "replace": "Replace expiry with plan days starting now"}
NAV = '<nav aria-label="Renewals"><a href="/">Dashboard</a><a href="/renewals">Key renewals</a></nav>'


def lookup_id(raw):
    if not raw.isascii() or not raw.isdecimal() or len(raw) > 19 or not 0 < int(raw) < 2**63:
        raise web.HTTPNotFound()
    return int(raw)


def title(row):
    kind = "Order" if row["key_kind"] == "o" else "Free key"
    return f'{kind} #{row["key_id"]} · {row["plan_name"]}'


def back_page(row, message, status):
    return page(f'Renewal #{row["id"]}', f'{NAV}<p>{escape(message)}</p>'
                f'<p><a href="/renewals/{row["id"]}">Review request</a></p>', status=status)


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
    items = "".join(f'<li><a href="/renewals/{row["id"]}">#{row["id"]} {escape(title(row))}</a> '
                    f'· {STATUS[row["status"]]}</li>' for row in rows[:30])
    previous = f'<a href="/renewals?offset={max(0, offset-30)}">Previous</a>' if offset else ""
    older = f'<a href="/renewals?offset={offset+30}">Next</a>' if len(rows) > 30 else ""
    return page("Key renewals", f'{NAV}<ul>{items}</ul><nav>{previous}{older}</nav>' if items else
                f'{NAV}<p>No renewal requests on this page.</p>{previous}')


def limit_summary(before, target):
    old_limit = service.data_display(before["quota"] or None)
    used = before["up"] + before["down"]
    return f"""<dl>
<dt>Client enabled</dt><dd>{'Yes' if before["enabled"] else 'No'}</dd>
<dt>Traffic used</dt><dd>{service.data_display(used)}</dd>
<dt>Current quota limit</dt><dd>{old_limit}</dd>
<dt>Current remaining data</dt><dd>{service.data_display(service.remaining(before))}</dd>
<dt>Current expiry</dt><dd>{service.expiry_display(before["expiry"])}</dd>
<dt>Resulting quota limit</dt><dd>{service.data_display(target["quota"])}</dd>
<dt>Resulting remaining data</dt><dd>{service.data_display(target["quota"] - used)}</dd>
<dt>Resulting expiry</dt><dd>{service.expiry_display(target["expiry"])}</dd></dl>"""


def select_policy(name, label, options):
    values = "".join(f'<option value="{key}">{escape(text)}</option>' for key, text in options.items())
    return f'<label>{label}<select name="{name}" required><option value="">Choose a policy</option>{values}</select></label>'


@routes.get(r"/renewals/{renewal_id:[0-9]{1,19}}")
async def detail(request):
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
        form = f"""<form class="fields" action="/renewals/{renewal_id}/preview" method="post">{token}
{select_policy("data_policy", "Data", DATA_OPTIONS)}
{select_policy("time_policy", "Time", TIME_OPTIONS)}
<div><button class="primary">Preview renewal</button></div></form>
<form action="/renewals/{renewal_id}/decline" method="post">{token}<button>Decline request</button></form>"""
    elif row["status"] in ("reserved", "recovery"):
        form = f"""<form action="/renewals/{renewal_id}/recover" method="post">{token}
<button class="primary">Reconcile saved renewal</button></form>"""
    limits = ""
    if row["before_json"]:
        limits = (f'<p>{DATA_OPTIONS[row["data_policy"]]}. {TIME_OPTIONS[row["time_policy"]]}.</p>'
                  + limit_summary(json.loads(row["before_json"]), json.loads(row["target_json"])))
    return page(f"Renewal #{renewal_id}", f"""{NAV}<h2>{escape(title(row))}</h2>
<p>{STATUS[row["status"]]} · Telegram customer {row["user_id"]}</p>
<p>Plan: {service.data_display(row["purchased_bytes"])} · {row["duration_days"]} days · {row["price_mmk"]:,} MMK</p>
{limits}{form}<h2>Audit history</h2><ol>{history}</ol>""")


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
            return page(f'Preview renewal #{renewal_id}', f"""{NAV}<h2>{escape(title(row))}</h2>
<p>{DATA_OPTIONS[data_policy]}. {TIME_OPTIONS[time_policy]}.</p>
<p>Wallet charge: {row["price_mmk"]:,} MMK. Usage and time are refreshed on confirmation.</p>
{limit_summary(before, result)}
<form action="/renewals/{renewal_id}/approve" method="post">{csrf_input(request)}
<input type="hidden" name="preview" value="{signed}">
<button class="primary">Confirm and charge wallet</button></form>
<p><a href="/renewals/{renewal_id}">Change policies</a></p>""")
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
        return back_page(row, str(error), 409)
    except service.REMOTE_ERRORS:
        return back_page(row, "The original client could not be verified. Check the panel and review the request.", 502)
    except sqlite3.Error:
        return back_page(row, "The renewal record could not be updated. Review its status before retrying.", 503)
    raise web.HTTPSeeOther(f"/renewals/{renewal_id}")
