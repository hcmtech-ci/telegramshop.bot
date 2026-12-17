"""Protected Telegram message editor with a synthetic preview."""

import asyncio
from html import escape
import re
import sqlite3

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, read_simple_form, verify_csrf
from app.admin_layout import page
from app.services import message_templates as templates


routes = web.RouteTableDef()

def label(key):
    return key.removeprefix("bot_").replace("_", " ").capitalize()


def selected_key(request):
    key = request.match_info["key"]
    if key not in templates.DEFAULTS:
        raise web.HTTPNotFound()
    return key


@routes.get("/message-templates")
async def index(request):
    try:
        saved = await asyncio.to_thread(templates.template_bodies)
    except (sqlite3.Error, OSError):
        raise web.HTTPServiceUnavailable(text="Message templates are unavailable. Run the database migration.") from None
    by_group = {}
    for key, (group, default) in templates.DEFAULTS.items():
        body = saved.get(key, default)
        snippet = body[:100].rstrip() + ("…" if len(body) > 100 else "")
        by_group.setdefault(group, []).append(f"""<li class="template-item"><div class="queue-row">
<strong>{escape(label(key))}</strong><a class="control" href="/message-templates/{key}">ပြင်ရန်</a></div>
<p class="template-preview">{escape(snippet)}</p></li>""")
    cards = "".join(f'<section class="card"><h2>{escape(group)}</h2><ul class="records">{"".join(items)}</ul></section>'
                    for group, items in by_group.items())
    return page("Telegram စာတိုပုံစံများ", f'<div class="grid record-grid">{cards}</div>')


def editor(request, key, body, revision, audit, error=None, status=200):
    preview = ""
    try:
        preview = templates.preview(key, body)
    except templates.InvalidTemplate as invalid:
        if error is None:
            error = str(invalid)
    required = templates.required_fields(key)
    fields = ", ".join(f"<code>{{{name}}}</code>" for name in required)
    field_hint = f"<p>လိုအပ်သော နေရာဖြည့်တန်ဖိုးများ {fields}</p>" if fields else "<p>ဤစာတိုတွင် နေရာဖြည့်တန်ဖိုး မလိုပါ။</p>"
    locked = ""
    if key in templates.LOCKED_DETAILS:
        names = ", ".join(field.replace("_", " ") for field, _ in templates.LOCKED_DETAILS[key])
        locked = f"<p>Bot မှ ထည့်ပေးမည့် ပြင်လို့မရသော အချက်အလက်များ {escape(names)}.</p>"
    alerts = f'<p role="alert">{escape(str(error))}</p>' if error else ""
    events = "".join(f'<li>{escape(row["changed_at"])} · {escape(row["actor_username"])} '
                     f'({escape(row["actor_role"])})</li>' for row in audit)
    history = f'<details><summary>မကြာသေးမီ ပြောင်းလဲမှုများ</summary><ul>{events}</ul></details>' if events else ""
    return page(label(key), f"""
<section class="card editor">
<a class="control" href="/message-templates">ပြန်သွားရန်</a>
{alerts}<p>စာသားသက်သက် ထည့်ပါ။ Bot က စာပုံစံ ထည့်ပေးပါမည်။</p>{field_hint}{locked}
<form class="fields" action="/message-templates/{key}" method="post">
{csrf_input(request)}
<input type="hidden" name="revision" value="{revision}">
<label>စာသား <textarea name="body" rows="9" maxlength="4096" required>{escape(body)}</textarea></label>
<div class="actions"><button name="action" value="preview">အစမ်းကြည့်ရန်</button>
<button class="primary" name="action" value="save">သိမ်းရန်</button></div></form>
</section>
<section class="card editor"><h2>နမူနာတန်ဖိုးဖြင့် အစမ်းကြည့်ရန်</h2>
<div class="message-body">{escape(preview)}</div></section>{history}""", status)


@routes.get(r"/message-templates/{key:[a-z0-9_]+}")
async def get_template(request):
    key = selected_key(request)
    try:
        body, revision = await asyncio.to_thread(templates.template_record, key)
        audit = await asyncio.to_thread(templates.history, key)
    except (sqlite3.Error, OSError):
        raise web.HTTPServiceUnavailable(text="Message templates are unavailable. Run the database migration.") from None
    return editor(request, key, body, revision, audit)


@routes.post(r"/message-templates/{key:[a-z0-9_]+}")
async def update_template(request):
    key = selected_key(request)
    form = await read_simple_form(request)
    verify_csrf(request, form)
    raw_revision = form.get("revision", "")
    if not re.fullmatch(r"[0-9]{1,19}", raw_revision) or int(raw_revision) >= 2**63:
        raise web.HTTPBadRequest(text="Invalid template revision.")
    revision = int(raw_revision)
    body = form.get("body", "").replace("\r\n", "\n")
    if len(body) > 4096:
        raise web.HTTPBadRequest(text="Message text is too long.")
    action = form.get("action")
    try:
        audit = await asyncio.to_thread(templates.history, key)
        if action == "preview":
            return editor(request, key, body, revision, audit)
        if action != "save":
            raise web.HTTPBadRequest()
        actor = await active_actor(request)
        await asyncio.to_thread(templates.save_template, key, body, revision, actor)
    except templates.InvalidTemplate as error:
        return editor(request, key, body, revision, audit, error=error, status=400)
    except (sqlite3.Error, OSError):
        raise web.HTTPServiceUnavailable(text="Message templates are unavailable. Run the database migration.") from None
    raise web.HTTPSeeOther(f"/message-templates/{key}")
