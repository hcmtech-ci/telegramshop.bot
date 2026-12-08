"""HTTPS-proxied Admin Web App. Run with python -m app.admin_web."""

import asyncio
from collections import deque
from html import escape
import os
import re
from time import monotonic
from urllib.parse import urlsplit

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, verify_csrf
from app.admin_layout import STYLE_HASH, page
from app.config.mini_app import mini_app_config
from app.database.backup_runtime import live_data_lock
from app.message_templates_web import routes as message_template_routes
from app import mini_app_web
from app.monitoring_web import routes as monitoring_routes
from app.panels_web import PANEL_REQUESTS, routes as panel_routes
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
            f"style-src 'sha256-{STYLE_HASH}'; img-src 'self'"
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
    return await handler(request)


def login_form(message=""):
    return f"""<p>{escape(message)}</p>
<form action="/login" method="post">
<label>Username <input name="username" autocomplete="username" maxlength="64" required></label>
<label>Password <input name="password" type="password" autocomplete="current-password"
maxlength="128" required></label>
<button>Sign in</button></form>"""


async def login_page(request):
    return page("Admin sign in", login_form())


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
        return page("Admin sign in", login_form("Invalid username or password."), status=401)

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
    account = request["account"]
    management = '<p><a href="/accounts">Manage admin accounts</a> · <a href="/restore">Restore app data</a></p>' if account["role"] == "owner" else ""
    return page("Admin Web App", f"""
<p>Signed in as {escape(account["username"])} ({escape(account["role"])}).</p>
<nav aria-label="Shop settings"><a href="/kbzpay">KBZPay settings</a>
<a href="/plans">Plan management</a><a href="/panels">Manage panels</a><a href="/overview">Inbound overview</a><a href="/renewals">Key renewals</a><a href="/support">Support Inbox</a><a href="/message-templates">Message templates</a></nav>
{management}
<form action="/logout" method="post"><button>Sign out</button></form>""")


def require_owner(request):
    if request["account"]["role"] != "owner":
        raise web.HTTPForbidden()


async def read_form(request):
    if request.content_type != "application/x-www-form-urlencoded":
        raise web.HTTPUnsupportedMediaType()
    return await request.post()


def admin_row(account, csrf):
    account_id = account["id"]
    status = "Active" if account["active"] else "Inactive"
    deactivate = (
        f'<form action="/accounts/{account_id}/deactivate" method="post">{csrf}<button>Deactivate</button></form>'
        if account["active"] else ""
    )
    telegram_id = account["telegram_id"]
    return f"""
<li>{escape(account["username"])} · {status} · {"Telegram ID " + str(telegram_id) if telegram_id else "Telegram unlinked"}
<form action="/accounts/{account_id}/telegram" method="post">{csrf}
<label>Telegram ID <input name="telegram_id" inputmode="numeric" maxlength="19" value="{telegram_id or ""}"></label>
<button>Save Telegram ID</button></form>
<form action="/accounts/{account_id}/reset" method="post">{csrf}
<label>Replacement password <input name="password" type="password" autocomplete="new-password"
minlength="15" maxlength="128" required></label>
<button>Reset password</button></form>
{deactivate}</li>"""


async def accounts(request):
    require_owner(request)
    admins = await asyncio.to_thread(auth.list_admins)
    csrf = csrf_input(request)
    rows = "".join(admin_row(account, csrf) for account in admins)
    return page("Admin accounts", f"""
<p><a href="/">Back to dashboard</a></p>
<h2>Create an Admin</h2><p>To remove Telegram bot access, clear the Telegram ID and save.</p>
<form action="/accounts" method="post">{csrf}
<label>Username <input name="username" minlength="3" maxlength="64" required></label>
<label>Telegram ID (optional) <input name="telegram_id" inputmode="numeric" maxlength="19"></label>
<label>Password <input name="password" type="password" autocomplete="new-password"
minlength="15" maxlength="128" required></label>
<button>Create Admin</button></form>
<ul>{rows}</ul>""")


def account_form_error(error):
    return page("Admin accounts", f'<p>{escape(str(error))}</p><p><a href="/accounts">Back</a></p>', 400)


async def create_account(request):
    require_owner(request)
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
    require_owner(request)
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
            web.run_app(app, host=host, port=8080, access_log=None)
    except ValueError as error:
        raise SystemExit(str(error)) from None


if __name__ == "__main__":
    main()
