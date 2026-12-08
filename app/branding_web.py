"""Owner-only display name settings."""

import asyncio
from html import escape
import sqlite3

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, input_field, read_simple_form, require_owner, verify_csrf
from app.admin_layout import edit_page, page
from app.database import branding


routes = web.RouteTableDef()
LABELS = {
    "shop_name": "ဆိုင်အမည်",
    "admin_name": "Admin Web App အမည်",
    "mini_app_name": "Customer Mini App အမည်",
}


def editor(request, field, value, message="", status=200):
    name_field = input_field({"name": value}, "name", LABELS[field], f'maxlength="{branding.MAX_NAME_LENGTH}" required')
    form = f"""<form class="fields" action="/branding" method="post">
{csrf_input(request)}<input type="hidden" name="field" value="{field}">{name_field}
<div><button class="primary">သိမ်းရန်</button></div></form>"""
    return edit_page("အမှတ်တံဆိပ် အမည် ပြင်ရန်", form, "/branding", message, status)


@routes.get("/branding")
async def view(request):
    require_owner(request["account"])
    try:
        names = await asyncio.to_thread(branding.read_names)
    except (OSError, sqlite3.Error):
        raise web.HTTPServiceUnavailable(text="Branding settings are unavailable.") from None
    selected = request.query.get("edit")
    if selected is not None:
        if selected not in LABELS:
            raise web.HTTPNotFound()
        return editor(request, selected, names[selected])
    cards = "".join(f"""<article class="card record-card"><h2>{label}</h2><p>{escape(names[field])}</p>
<div><a class="control" href="/branding?edit={field}">ပြင်ရန်</a></div></article>""" for field, label in LABELS.items())
    notice = '<p class="notice" role="status">အမည်ကို သိမ်းဆည်းပြီးပါပြီ။</p>' if request.query.get("saved") == "1" else ""
    return page("အမှတ်တံဆိပ် ဆက်တင်များ", f'{notice}<section class="grid record-grid">{cards}</section>')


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
        return editor(request, field, form.get("name", ""), "စာကြောင်းတစ်ကြောင်းတည်းဖြင့် အက္ခရာ ၁ မှ ၈၀ အတွင်း ထည့်ပါ။", 400)
    except (OSError, sqlite3.Error):
        raise web.HTTPServiceUnavailable(text="Branding settings are unavailable.") from None
    raise web.HTTPSeeOther("/branding?saved=1")
