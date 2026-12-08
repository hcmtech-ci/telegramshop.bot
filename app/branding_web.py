"""Owner-only display name settings."""

import asyncio
from html import escape
import sqlite3

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, read_simple_form, require_owner, verify_csrf
from app.admin_layout import page
from app.database import branding


routes = web.RouteTableDef()
LABELS = {
    "shop_name": "ဆိုင်အမည်",
    "admin_name": "Admin Web App အမည်",
    "mini_app_name": "Customer Mini App အမည်",
}


async def editor(request, message="", status=200):
    try:
        names = await asyncio.to_thread(branding.read_names)
    except (OSError, sqlite3.Error):
        raise web.HTTPServiceUnavailable(text="Branding settings are unavailable.") from None
    token = csrf_input(request)
    forms = "".join(f"""
<section class="card"><form class="fields" action="/branding" method="post">
{token}<input type="hidden" name="field" value="{field}">
<label>{label}<input name="name" value="{escape(names[field])}" maxlength="{branding.MAX_NAME_LENGTH}" required></label>
<div><button class="primary">သိမ်းရန်</button></div>
</form></section>""" for field, label in LABELS.items())
    notice = f'<p class="notice{" error" if status >= 400 else ""}" role="status">{escape(message)}</p>' if message else ""
    return page("အမှတ်တံဆိပ် ဆက်တင်များ", notice + forms, status)


@routes.get("/branding")
async def view(request):
    require_owner(request["account"])
    message = "အမည်ကို သိမ်းဆည်းပြီးပါပြီ။" if request.query.get("saved") == "1" else ""
    return await editor(request, message)


@routes.post("/branding")
async def save(request):
    require_owner(request["account"])
    form = await read_simple_form(request)
    verify_csrf(request, form)
    require_owner(await active_actor(request))
    field = form.get("field", "")
    if field not in LABELS:
        raise web.HTTPBadRequest(text="Invalid branding field.")
    try:
        await asyncio.to_thread(branding.save_name, field, form.get("name", ""))
    except ValueError:
        return await editor(request, "စာကြောင်းတစ်ကြောင်းတည်းဖြင့် အက္ခရာ ၁ မှ ၈၀ အတွင်း ထည့်ပါ။", 400)
    except (OSError, sqlite3.Error):
        raise web.HTTPServiceUnavailable(text="Branding settings are unavailable.") from None
    raise web.HTTPSeeOther("/branding?saved=1")
