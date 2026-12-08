"""HTTPS-proxied Admin Web App. Run with python -m app.admin_web."""

import asyncio
from collections import deque
from html import escape
import os
import re
from time import monotonic
from urllib.parse import urlsplit

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, require_owner, verify_csrf
from app.admin_layout import STYLE_HASH, THEME_HASH, admin_page_context, page
from app.branding_web import routes as branding_routes
from app.database.branding import display_names
from app.config.mini_app import mini_app_config
from app.database.backup_runtime import live_data_lock
from app.message_templates_web import routes as message_template_routes
from app import mini_app_web
from app.monitoring_web import routes as monitoring_routes
from app.panels_web import PANEL_REQUESTS, panel_dashboard, routes as panel_routes
from app.renewals_web import routes as renewal_routes
from app.restore_web import RESTORE_UPLOAD, routes as restore_routes
from app.services import admin_auth as auth
from app.services.backup_schedule import backup_context
from app.services.monitoring import monitoring_context
from app.shop_settings_web import routes as settings_routes
from app.support_web import routes as support_routes, support_context


COOKIE = "__Host-admin_session"
ORIGIN = web.AppKey("origin", str)
ATTEMPTS = web.AppKey("attempts", deque)
PASSWORD_WORK = web.AppKey("password_work", asyncio.Lock)


async def security_headers(request, response):
    if request.get("customer_surface"):
        response.headers.update({
            "Cache-Control": "no-store", "Content-Security-Policy": mini_app_web.CUSTOMER_CSP,
            "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff",
        })
        return
    response.headers.update({
        "Cache-Control": "no-store",
        "Content-Security-Policy": (
            "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; "
            f"style-src 'sha256-{STYLE_HASH}'; script-src 'sha256-{THEME_HASH}'; img-src 'self'"
        ),
        # Native same-origin form POSTs need a non-null Origin for authorize().
        "Referrer-Policy": "same-origin",
        "X-Content-Type-Options": "nosniff",
    })


@web.middleware
async def authorize(request, handler):
    if mini_app_web.customer_surface(request, handler):
        return await mini_app_web.handle_customer(request, handler)
    if request.method == "POST" and request.headers.get("Origin") != request.app[ORIGIN]:
        raise web.HTTPForbidden(text="Invalid request origin.")
    if handler in (login_page, login):
        names = await asyncio.to_thread(display_names)
        with admin_page_context(request, names["admin_name"]):
            return await handler(request)

    token = request.cookies.get(COOKIE, "")
    account = None
    if re.fullmatch(r"[A-Za-z0-9_-]{43}", token):
        account = await asyncio.to_thread(auth.session_account, token)
    if account is None:
        if request.method in ("GET", "HEAD"):
            raise web.HTTPSeeOther("/login")
        raise web.HTTPUnauthorized()
    request["account"] = account
    request["token"] = token
    names = await asyncio.to_thread(display_names)
    with admin_page_context(request, names["admin_name"]):
        return await handler(request)


def login_form(message=""):
    notice = f'<p class="notice error" role="alert">{escape(message)}</p>' if message else ""
    return f"""{notice}
<form class="card fields" action="/login" method="post">
<label>အကောင့်အမည် <input name="username" autocomplete="username" maxlength="64" required></label>
<label>စကားဝှက် <input name="password" type="password" autocomplete="current-password"
maxlength="128" required></label>
<button class="primary">ဝင်ရန်</button></form>"""


async def login_page(request):
    return page("Admin အကောင့်ဝင်ရန်", login_form())


async def password_operation(request, operation, *args):
    lock = request.app[PASSWORD_WORK]
    if lock.locked():
        raise web.HTTPTooManyRequests(headers={"Retry-After": "1"})
    async with lock:
        return await asyncio.to_thread(operation, *args)


async def login(request):
    form = await read_form(request)
    attempts = request.app[ATTEMPTS]
    now = monotonic()
    while attempts and attempts[0] <= now - 60:
        attempts.popleft()
    if len(attempts) >= 30:
        raise web.HTTPTooManyRequests(headers={"Retry-After": "60"})
    attempts.append(monotonic())
    token = await password_operation(
        request, auth.sign_in, form.get("username", ""), form.get("password", ""),
    )
    if token is None:
        return page("Admin အကောင့်ဝင်ရန်", login_form("အကောင့်အမည် သို့မဟုတ် စကားဝှက် မမှန်ပါ။"), status=401)

    response = web.HTTPSeeOther("/")
    response.set_cookie(
        COOKIE, token, max_age=auth.SESSION_SECONDS, path="/",
        secure=True, httponly=True, samesite="Strict",
    )
    return response


async def logout(request):
    await asyncio.to_thread(auth.sign_out, request["token"])
    response = web.HTTPSeeOther("/login")
    response.set_cookie(COOKIE, "", max_age=0, path="/", secure=True, httponly=True, samesite="Strict")
    return response


async def home(request):
    return await panel_dashboard(request)


async def read_form(request):
    if request.content_type != "application/x-www-form-urlencoded":
        raise web.HTTPUnsupportedMediaType()
    return await request.post()


def admin_row(account, csrf):
    account_id = account["id"]
    status = "အသုံးပြုနိုင်သည်" if account["active"] else "ပိတ်ထားသည်"
    deactivate = (
        f'<form action="/accounts/{account_id}/deactivate" method="post">{csrf}<button class="danger">အကောင့်ပိတ်ရန်</button></form>'
        if account["active"] else ""
    )
    telegram_id = account["telegram_id"]
    return f"""
<li class="card">{escape(account["username"])} · {status} · {"Telegram ID " + str(telegram_id) if telegram_id else "Telegram မချိတ်ထားပါ"}
<form action="/accounts/{account_id}/telegram" method="post">{csrf}
<label>Telegram ID <input name="telegram_id" inputmode="numeric" maxlength="19" value="{telegram_id or ""}"></label>
<button>Telegram ID သိမ်းရန်</button></form>
<form action="/accounts/{account_id}/reset" method="post">{csrf}
<label>စကားဝှက်အသစ် <input name="password" type="password" autocomplete="new-password"
minlength="15" maxlength="128" required></label>
<button>စကားဝှက် ပြောင်းရန်</button></form>
{deactivate}</li>"""


async def accounts(request):
    require_owner(request["account"])
    admins = await asyncio.to_thread(auth.list_admins)
    csrf = csrf_input(request)
    rows = "".join(admin_row(account, csrf) for account in admins)
    return page("Admin အကောင့်များ", f"""

<h2>Admin အသစ် ထည့်ရန်</h2><p>Bot အသုံးပြုခွင့် ဖြုတ်ရန် Telegram ID ကို ရှင်းပြီး သိမ်းပါ။</p>
<form class="card fields" action="/accounts" method="post">{csrf}
<label>အကောင့်အမည် <input name="username" minlength="3" maxlength="64" required></label>
<label>Telegram ID (ထည့်လိုပါက) <input name="telegram_id" inputmode="numeric" maxlength="19"></label>
<label>စကားဝှက် <input name="password" type="password" autocomplete="new-password"
minlength="15" maxlength="128" required></label>
<button class="primary">Admin ထည့်ရန်</button></form>
<ul>{rows}</ul>""")


def account_form_error(error):
    return page("Admin အကောင့်များ", f'<p>{escape(str(error))}</p><p><a href="/accounts">ပြန်သွားရန်</a></p>', 400)


async def create_account(request):
    require_owner(request["account"])
    form = await read_form(request)
    verify_csrf(request, form)
    await active_actor(request)
    try:
        await password_operation(
            request, auth.create_admin, form.get("username", ""),
            form.get("telegram_id", "").strip(), form.get("password", ""),
        )
    except ValueError as error:
        return account_form_error(error)
    raise web.HTTPSeeOther("/accounts")


async def change_account(request):
    require_owner(request["account"])
    account_id = int(request.match_info["account_id"])
    if not 0 < account_id < 2**63:
        raise web.HTTPNotFound()
    form = await read_form(request)
    verify_csrf(request, form)
    await active_actor(request)
    try:
        action = request.match_info["action"]
        if action == "reset":
            updated = await password_operation(request, auth.update_admin, account_id, form.get("password", ""))
        elif action == "telegram":
            updated = await asyncio.to_thread(auth.update_admin_telegram, account_id, form.get("telegram_id", "").strip())
        else:
            updated = await asyncio.to_thread(auth.update_admin, account_id)
    except ValueError as error:
        return account_form_error(error)
    if not updated:
        raise web.HTTPNotFound()
    raise web.HTTPSeeOther("/accounts")


def create_app(origin):
    parsed = urlsplit(origin)
    if (parsed.scheme != "https" or not parsed.hostname or parsed.username is not None
            or origin != f"https://{parsed.netloc}" or origin != origin.lower()
            or parsed.port == 443):
        raise ValueError("ADMIN_WEB_ORIGIN must be the HTTPS browser origin, without a trailing slash or default port.")

    app = web.Application(middlewares=[authorize], client_max_size=64 * 1024)
    app[ORIGIN] = origin
    customer_config = mini_app_config(origin)
    if customer_config is not None:
        app[mini_app_web.CONFIG] = customer_config
    app[ATTEMPTS] = deque()
    app[PASSWORD_WORK] = asyncio.Lock()
    app[PANEL_REQUESTS] = asyncio.Semaphore(4)
    app[RESTORE_UPLOAD] = asyncio.Lock()
    app.on_response_prepare.append(security_headers)
    app.add_routes([
        web.get("/login", login_page),
        web.post("/login", login),
        web.post("/logout", logout),
        web.get("/", home),
        web.get("/accounts", accounts),
        web.post("/accounts", create_account),
        web.post(r"/accounts/{account_id:[0-9]{1,19}}/{action:reset|deactivate|telegram}", change_account),
    ])
    app.add_routes(settings_routes)
    app.add_routes(panel_routes)
    app.add_routes(monitoring_routes)
    app.add_routes(restore_routes)
    app.add_routes(renewal_routes)
    app.add_routes(support_routes)
    app.add_routes(message_template_routes)
    app.add_routes(branding_routes)
    app.add_routes(mini_app_web.routes)
    app.cleanup_ctx.append(support_context)
    app.cleanup_ctx.append(backup_context)
    app.cleanup_ctx.append(monitoring_context)
    return app


def main():
    try:
        with live_data_lock():
            app = create_app(os.getenv("ADMIN_WEB_ORIGIN", ""))
            auth.initialize()
            os.environ.pop("OWNER_PASSWORD", None)
            host = os.getenv("ADMIN_WEB_BIND_HOST", "127.0.0.1")
            if host not in ("127.0.0.1", "0.0.0.0"):
                raise ValueError("ADMIN_WEB_BIND_HOST must be 127.0.0.1 or 0.0.0.0.")
            port = os.getenv("ADMIN_WEB_PORT", "8080")
            if not (port.isascii() and port.isdecimal() and len(port) <= 5 and 1024 <= int(port) <= 65535):
                raise ValueError("ADMIN_WEB_PORT must be an unprivileged TCP port (1024–65535).")
            web.run_app(app, host=host, port=int(port), access_log=None)
    except ValueError as error:
        raise SystemExit(str(error)) from None


if __name__ == "__main__":
    main()
