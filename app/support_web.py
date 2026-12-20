"""Authenticated အကူအညီ Inbox, outbound replies, and attachment delivery."""

import asyncio
from html import escape
import os
import re
import secrets
import sqlite3

import aiohttp
from aiohttp import web
from aiogram import Bot
from aiogram.client.session.aiohttp import AiohttpSession

from app.admin_forms import active_actor, csrf_input, read_simple_form, verify_csrf
from app.admin_layout import page
from app.database import support as store
from app.services import support as telegram


routes = web.RouteTableDef()
SUPPORT_BOT = web.AppKey("support_bot", Bot)
FILE_SESSION = web.AppKey("support_files", aiohttp.ClientSession)
FILE_SLOTS = web.AppKey("support_file_slots", asyncio.Semaphore)
DELIVERY_LABEL = {"sending": "ပို့နေဆဲ သို့မဟုတ် အတည်မပြုရသေး", "sent": "ပို့ပြီး",
                  "failed": "ပို့၍ မရပါ", "unconfirmed": "ပို့ပြီးကြောင်း အတည်မပြုရသေး"}


async def support_context(app):
    token = os.getenv("BOT_TOKEN", "").strip()
    if not re.fullmatch(r"[0-9]+:[A-Za-z0-9_-]+", token):
        yield
        return
    bot = Bot(token, session=AiohttpSession(timeout=20))
    try:
        async with aiohttp.ClientSession(
            timeout=aiohttp.ClientTimeout(total=20), cookie_jar=aiohttp.DummyCookieJar(),
            trust_env=False, auto_decompress=False, headers={"Accept-Encoding": "identity"},
        ) as session:
            app[SUPPORT_BOT] = bot
            app[FILE_SESSION] = session
            app[FILE_SLOTS] = asyncio.Semaphore(2)
            yield
    finally:
        await bot.session.close()


def numeric(raw, allow_zero=False):
    if not raw.isascii() or not raw.isdecimal() or len(raw) > 19:
        raise web.HTTPBadRequest()
    value = int(raw)
    minimum = 0 if allow_zero else 1
    if not minimum <= value < 2**63:
        raise web.HTTPBadRequest()
    return value


def customer_label(row):
    username = f' · @{escape(row["username"])}' if row["username"] else ""
    return f'{escape(row["name"] or "Customer")}{username} · Telegram ID {row["customer_id"]}'


def unread_label(row):
    return "မဖတ်ရသေးပါ" if row["last_incoming_id"] > row["read_through_id"] else "ဖတ်ပြီးပါပြီ"


def claim_label(row):
    return f'တာဝန်ယူသူ {escape(row["claimed_username"])}' if row["claimed_username"] else "တာဝန်ယူသူ မရှိသေးပါ"


@routes.get("/support")
async def inbox(request):
    offset = numeric(request.query.get("offset", "0"), allow_zero=True)
    rows = await asyncio.to_thread(store.conversation_page, offset)
    items = "".join(f'<li class="queue-row"><div><strong>{customer_label(row)}</strong>'
                    f'<p>{unread_label(row)} · {claim_label(row)} · {escape(row["last_at"] or row["created_at"])}</p></div>'
                    f'<a class="control" href="/support/{row["customer_id"]}" aria-label="{customer_label(row)} စကားဝိုင်း ဖွင့်ရန်">ဖွင့်ရန်</a></li>'
                    for row in rows[:store.THREAD_PAGE])
    earlier = (f'<a href="/support?offset={max(0, offset - store.THREAD_PAGE)}">ယခင်</a>' if offset else "")
    later = (f'<a href="/support?offset={offset + store.THREAD_PAGE}">နောက်ထပ်</a>'
             if len(rows) > store.THREAD_PAGE else "")
    queue = f'<ul class="records">{items}</ul>' if items else "<p>စကားဝိုင်း မရှိသေးပါ။</p>"
    return page("အကူအညီ Inbox", f"{queue}"
                f'<nav class="pager" aria-label="စကားဝိုင်း စာမျက်နှာများ">{earlier}{later}</nav>')


def message_card(customer_id, row):
    actor = escape(row["actor_username"] or "Admin") if row["direction"] == "outgoing" else "Customer"
    status = f' · {DELIVERY_LABEL[row["delivery"]]}' if row["direction"] == "outgoing" else ""
    attachment = ""
    if row["kind"] in store.MEDIA_TYPES:
        url = f'/support/{customer_id}/media/{row["id"]}'
        label = escape(row["file_name"] or row["kind"].capitalize())
        attachment = f'<p><a href="{url}">{label}</a></p>'
    return f"""<article class="card">
<h3>{actor} · {escape(row["kind"])}{status}</h3>
<p><time datetime="{escape(row["created_at"])}">{escape(row["created_at"])}</time></p>
<div class="message-body">{escape(row["body"])}</div>{attachment}</article>"""


def status_button(customer_id, token, action, label, fields=""):
    return f'<form action="/support/{customer_id}/{action}" method="post">{token}{fields}<button>{label}</button></form>'


@routes.get(r"/support/{customer_id:[0-9]{1,19}}")
async def thread_page(request, draft="", error="", status=200):
    customer_id = numeric(request.match_info["customer_id"])
    before = numeric(request.query["before"]) if "before" in request.query else None
    thread, rows = await asyncio.to_thread(store.conversation, customer_id, before)
    if thread is None:
        raise web.HTTPNotFound()
    token = csrf_input(request)
    actor = request["account"]
    cards = "".join(message_card(customer_id, row) for row in reversed(rows[:store.MESSAGE_PAGE]))
    pager = []
    if before is not None:
        pager.append(f'<a href="/support/{customer_id}">နောက်ဆုံး စာများ</a>')
    if len(rows) > store.MESSAGE_PAGE:
        pager.append(f'<a href="/support/{customer_id}?before={rows[store.MESSAGE_PAGE - 1]["id"]}">အရင် စာများ</a>')
    actions = []
    if before is None and thread["last_incoming_id"] > thread["read_through_id"]:
        actions.append(status_button(customer_id, token, "read", "ဖတ်ပြီး သတ်မှတ်ရန်",
                                     f'<input type="hidden" name="seen" value="{thread["last_incoming_id"]}">'))
    if thread["last_incoming_id"] and thread["last_incoming_id"] <= thread["read_through_id"]:
        actions.append(status_button(customer_id, token, "unread", "မဖတ်ရသေးဟု သတ်မှတ်ရန်"))
    if thread["claimed_by"] is None:
        actions.append(status_button(customer_id, token, "claim", "တာဝန်ယူရန်"))
    elif thread["claimed_by"] == actor["id"] or actor["role"] == "owner":
        actions.append(status_button(customer_id, token, "release", "တာဝန် ပြန်လွှတ်ရန်"))
    reply = ""
    if before is None and thread["claimed_by"] in (None, actor["id"]):
        reply = f"""<section class="card editor"><h2>စာပြန်ရန်</h2>
<form class="fields" action="/support/{customer_id}/reply" method="post">
{token}<input type="hidden" name="nonce" value="{secrets.token_hex(16)}">
<input type="hidden" name="latest" value="{thread["last_message_id"]}">
<label>စာ <textarea name="body" rows="5" maxlength="{telegram.reply_limit()}" required>{escape(draft)}</textarea></label>
<div><button class="primary">Telegram သို့ စာပြန်ပို့ရန်</button></div></form></section>"""
    history = await asyncio.to_thread(store.recent_events, customer_id)
    log = "".join(f'<li>{escape(row["created_at"])} · {escape(row["actor_username"])} · '
                  f'{escape(row["action"])}</li>' for row in history)
    audit = f'<details><summary>မကြာသေးမီ လုပ်ဆောင်မှုများ</summary><ul>{log}</ul></details>' if log else ""
    alert = f'<p class="notice error" role="alert">{escape(error)}</p>' if error else ""
    return page("အကူအညီ စကားဝိုင်း", f"""<a class="control" href="/support">စာရင်းသို့ ပြန်သွားရန်</a>
{alert}<h2>{customer_label(thread)}</h2>
<p>{unread_label(thread)} · {claim_label(thread)}</p><div class="actions">{"".join(actions)}</div>
<nav class="pager" aria-label="စာတို စာမျက်နှာများ">{"".join(pager)}</nav>{cards}{reply}{audit}""", status)


def notice(customer_id, text, status):
    return page("အကူအညီ Inbox", f'<p class="notice{" error" if status >= 400 else ""}">{escape(text)}</p>'
                f'<p><a href="/support/{customer_id}">စကားဝိုင်းသို့ ပြန်ရန်</a></p>', status)


@routes.post(r"/support/{customer_id:[0-9]{1,19}}/{action:read|unread|claim|release|reply}")
async def change(request):
    customer_id = numeric(request.match_info["customer_id"])
    action = request.match_info["action"]
    form = await read_simple_form(request)
    verify_csrf(request, form)
    actor = await active_actor(request)
    try:
        if action == "reply":
            bot = request.app.get(SUPPORT_BOT)
            if bot is None:
                return notice(customer_id, "Telegram delivery is unavailable.", 503)
            nonce = form.get("nonce", "")
            if not re.fullmatch(r"[0-9a-f]{32}", nonce):
                raise web.HTTPBadRequest()
            latest = numeric(form.get("latest", ""), allow_zero=True)
            body = telegram.outgoing_text(form.get("body", ""))
            row, created = await asyncio.to_thread(store.reserve_reply, customer_id, body, actor, f"web:{nonce}", latest)
            if created:
                try:
                    await active_actor(request)
                except web.HTTPUnauthorized:
                    await asyncio.to_thread(store.finish_reply, row, "failed")
                    raise
                delivery = await telegram.deliver_reply(bot, row)
            else:
                delivery = row["delivery"]
            if delivery != "sent":
                message = ("Telegram did not confirm delivery. Check the conversation before sending again."
                           if delivery != "failed" else "Telegram could not deliver the reply.")
                return notice(customer_id, message, 502)
        else:
            seen = numeric(form.get("seen", ""), allow_zero=True) if action == "read" else None
            await asyncio.to_thread(store.change_status, customer_id, action, actor, seen)
    except store.SupportConflict as error:
        if action == "reply":
            return await thread_page(request, form.get("body", ""), str(error), 409)
        return notice(customer_id, str(error), 409)
    except sqlite3.Error:
        return notice(customer_id, "Could not update support history. Reload before sending another reply.", 503)
    raise web.HTTPSeeOther(f"/support/{customer_id}")


def attachment_type(kind, data, filename):
    if kind == "photo":
        if data.startswith(b"\xff\xd8\xff"):
            return "image/jpeg", ".jpg"
        if data.startswith(b"\x89PNG\r\n\x1a\n"):
            return "image/png", ".png"
    if kind == "video" and data[4:8] == b"ftyp":
        return "video/mp4", ".mp4"
    if kind == "voice":
        if data.startswith(b"OggS"):
            return "audio/ogg", ".ogg"
        if data[4:8] == b"ftyp":
            return "audio/mp4", ".m4a"
        if data.startswith(b"ID3"):
            return "audio/mpeg", ".mp3"
    if kind == "document" and filename:
        extension = re.search(r"\.[a-zA-Z0-9]{1,8}$", filename)
        if extension and extension[0].lower() in (".pdf", ".txt", ".csv", ".zip", ".doc", ".docx", ".xls",
                                                  ".xlsx", ".ppt", ".pptx", ".jpg", ".jpeg", ".png", ".webp"):
            return "application/octet-stream", extension[0].lower()
    return "application/octet-stream", ".bin"


@routes.get(r"/support/{customer_id:[0-9]{1,19}}/media/{message_id:[0-9]{1,19}}", allow_head=False)
async def attachment(request):
    customer_id = numeric(request.match_info["customer_id"])
    message_id = numeric(request.match_info["message_id"])
    row = await asyncio.to_thread(store.media, customer_id, message_id)
    if row is None:
        raise web.HTTPNotFound()
    bot = request.app.get(SUPPORT_BOT)
    if bot is None:
        raise web.HTTPServiceUnavailable(text="Telegram attachments are unavailable.")
    slots = request.app[FILE_SLOTS]
    if slots.locked():
        raise web.HTTPTooManyRequests(text="Try the download again shortly.")
    async with slots:
        try:
            data = await telegram.fetch_attachment(bot, request.app[FILE_SESSION], row)
        except telegram.AttachmentUnavailable as error:
            raise web.HTTPBadGateway(text=str(error)) from None
        await active_actor(request)
        content_type, extension = attachment_type(row["kind"], data, row["file_name"])
        return web.Response(body=data, content_type=content_type, headers={
            "Content-Disposition": f'attachment; filename="support-{message_id}{extension}"',
            "Cache-Control": "private, no-store",
            "X-Content-Type-Options": "nosniff",
        })
