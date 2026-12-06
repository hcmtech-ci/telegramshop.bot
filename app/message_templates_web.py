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
NAV = '<nav aria-label="Message templates"><a href="/">Dashboard</a><a href="/message-templates">Message templates</a></nav>'


def label(key):
    return key.removeprefix("bot_").replace("_", " ").capitalize()


def selected_key(request):
    key = request.match_info["key"]
    if key not in templates.DEFAULTS:
        raise web.HTTPNotFound()
    return key


@routes.get("/message-templates")
async def index(request):
    by_group = {}
    for key, (group, _) in templates.DEFAULTS.items():
        by_group.setdefault(group, []).append(key)
    cards = ""
    for group, keys in by_group.items():
        links = "".join(f'<li><a href="/message-templates/{key}">{escape(label(key))}</a></li>' for key in keys)
        cards += f'<section class="card"><h2>{escape(group)}</h2><ul>{links}</ul></section>'
    return page("Telegram message templates", f'{NAV}<div class="grid">{cards}</div>')


def editor(request, key, body, revision, audit, error=None, status=200):
    preview = ""
    try:
        preview = templates.preview(key, body)
    except templates.InvalidTemplate as invalid:
        if error is None:
            error = str(invalid)
    required = templates.required_fields(key)
    fields = ", ".join(f"<code>{{{name}}}</code>" for name in required)
    field_hint = f"<p>Required placeholders: {fields}</p>" if fields else "<p>This message uses no placeholders.</p>"
    locked = ""
    if key in templates.LOCKED_DETAILS:
        names = ", ".join(field.replace("_", " ") for field, _ in templates.LOCKED_DETAILS[key])
        locked = f"<p>Locked details appended by the bot: {escape(names)}.</p>"
    alerts = f'<p role="alert">{escape(str(error))}</p>' if error else ""
    events = "".join(f'<li>{escape(row["changed_at"])} · {escape(row["actor_username"])} '
                     f'({escape(row["actor_role"])})</li>' for row in audit)
    history = f'<details><summary>Recent changes</summary><ul>{events}</ul></details>' if events else ""
    return page(label(key), f"""{NAV}
<section class="card">
{alerts}<p>Message text is plain text. The bot adds any formatting.</p>{field_hint}{locked}
<form class="fields" action="/message-templates/{key}" method="post">
{csrf_input(request)}
<input type="hidden" name="revision" value="{revision}">
<label>Message text <textarea name="body" rows="9" maxlength="4096" required>{escape(body)}</textarea></label>
<div class="actions"><button name="action" value="preview">Preview</button>
<button class="primary" name="action" value="save">Save</button></div></form>
</section>
<section class="card"><h2>Preview with sample values</h2>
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
