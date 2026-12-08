"""HTTPS-proxied Admin Web App. Run with python -m app.admin_web."""

import asyncio
from html import escape
import os
import re
from urllib.parse import urlsplit

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, input_field, require_owner, verify_csrf
from app.admin_layout import STYLE_HASH, THEME_HASH, admin_page_context, edit_page, page, record_menu
from app.branding_web import routes as branding_routes
from app.database.branding import display_names
from app.config.mini_app import mini_app_config
from app.database.backup_runtime import live_data_lock
from app.message_templates_web import routes as message_template_routes
from app import mini_app_web, customers_web, security_web
from app.monitoring_web import routes as monitoring_routes
from app.panels_web import PANEL_REQUESTS, panel_dashboard, routes as panel_routes
from app.renewals_web import routes as renewal_routes
from app.restore_web import RESTORE_UPLOAD, routes as restore_routes
from app.services import admin_auth as auth, auth_security as security
from app.services.permissions import allows, web_permission
from app.services.message_templates import message
from app.services.backup_schedule import backup_context
from app.services.monitoring import monitoring_context
from app.shop_settings_web import routes as settings_routes
from app.support_web import SUPPORT_BOT, routes as support_routes, support_context


COOKIE = security_web.COOKIE
ORIGIN = web.AppKey("origin", str)
PASSWORD_WORK = security_web.PASSWORD_WORK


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
    allowed = web_permission(request)
    if account["totp_required"] and not account["has_totp"] and request.path not in (
            "/security", "/security/qr", "/security/enroll", "/security/confirm", "/security/cancel", "/logout"):
        if request.method in ("GET", "HEAD"):
            raise web.HTTPSeeOther("/security")
        raise web.HTTPForbidden()
    if allowed is not None and not allows(account, allowed):
        raise web.HTTPForbidden()
    names = await asyncio.to_thread(display_names)
    with admin_page_context(request, names["admin_name"]):
        root = request.path.split("/")[1]
        if ((request.method == "POST" and root in ("accounts", "restore", "backups", "updates"))
                or (request.method == "POST" and root == "panels" and (
                    request.path.endswith(("/save", "/remove", "/test")) or "/monitoring/" in request.path))
                or (request.method in ("GET", "HEAD") and root == "backups")):
            response = security_web.ensure_recent(request)
            if response is not None:
                return response
        return await handler(request)


def login_form(message=""):
    notice = f'<p class="notice error" role="alert">{escape(message)}</p>' if message else ""
    return f"""{notice}
<form class="card fields" action="/login" method="post">
<label>အကောင့်အမည် <input name="username" autocomplete="username" maxlength="64" required></label>
<label>စကားဝှက် <input name="password" type="password" autocomplete="current-password"
maxlength="128" required></label>
{security_web.factor_field(False)}
<button class="primary">ဝင်ရန်</button></form>"""


async def login_page(request):
    return page("Admin အကောင့်ဝင်ရန်", login_form())


async def password_operation(request, operation, *args):
    return await security_web.password_operation(request, operation, *args)


async def notify_failed_sign_in(request):
    bot = request.app.get(SUPPORT_BOT)
    if bot is not None:
        owner = await asyncio.to_thread(security.security_alert_slot)
        if owner is not None:
            try:
                await asyncio.wait_for(bot.send_message(owner, message("security_login_alert")), timeout=3)
            except Exception:
                # A security alert must never change the authentication result or log credentials.
                pass


async def login(request):
    form = await read_form(request)
    try:
        token = await password_operation(
            request, auth.sign_in, form.get("username", ""), form.get("password", ""),
            form.get("factor", ""), security_web.peer_ip(request),
        )
    except security.Throttled:
        raise web.HTTPTooManyRequests(headers={"Retry-After": str(security.WINDOW_SECONDS)}) from None
    if token is None:
        await notify_failed_sign_in(request)
        return page("Admin အကောင့်ဝင်ရန်", login_form("ဝင်ရောက်ရန် အချက်အလက် မှားနေပါသည်။"), status=401)
    previous = request.cookies.get(COOKIE, "")
    if re.fullmatch(r"[A-Za-z0-9_-]{43}", previous):
        await asyncio.to_thread(auth.sign_out, previous)
    return security_web.redirect("/", token)


async def logout(request):
    verify_csrf(request, await read_form(request))
    await asyncio.to_thread(auth.sign_out, request["token"])
    response = web.HTTPSeeOther("/login")
    response.set_cookie(COOKIE, "", max_age=0, path="/", secure=True, httponly=True, samesite="Strict")
    return response


async def home(request):
    if not (allows(request["account"], "monitoring") or allows(request["account"], "panels")):
        return page("ခြုံငုံသုံးသပ်ချက်", "<p>လုပ်ပိုင်ခွင့်ရှိသော ကဏ္ဍကို မီနူးမှ ရွေးပါ။</p>")
    return await panel_dashboard(request)


async def read_form(request):
    if request.content_type != "application/x-www-form-urlencoded":
        raise web.HTTPUnsupportedMediaType()
    return await request.post()


def account_card(account, csrf):
    account_id = account["id"]
    status = "အသုံးပြုနိုင်သည်" if account["active"] else "ပိတ်ထားသည်"
    telegram_id = account["telegram_id"]
    deactivate = (
        f'<details><summary>အကောင့်ပိတ်ရန်</summary><form action="/accounts/{account_id}/deactivate" method="post">'
        f'{csrf}<button class="danger">အကောင့်ပိတ်မှု အတည်ပြုရန်</button></form></details>'
        if account["active"] else ""
    )
    return f"""<article class="card record-card"><h2>{escape(account["username"])}</h2>
<p><span class="chip{'' if account["active"] else ' off'}">{status}</span></p>
<p>{"Telegram ID " + str(telegram_id) if telegram_id else "Telegram မချိတ်ထားပါ"}</p>
<div class="actions"><a class="control" href="/accounts?edit={account_id}">ပြင်ရန်</a>
{record_menu(deactivate) if deactivate else ""}</div></article>"""


def account_editor(request, account=None, submitted=None, message="", status=200):
    values = dict(account) if account is not None else {}
    if submitted is not None:
        values.update((key, submitted[key]) for key in ("username", "telegram_id") if key in submitted)
    if values.get("telegram_id") is None:
        values["telegram_id"] = ""
    csrf = csrf_input(request)
    telegram = input_field(values, "telegram_id", "Telegram ID (ထည့်လိုပါက)", 'inputmode="numeric" maxlength="19"')
    password = ('<label>စကားဝှက် <input name="password" type="password" autocomplete="new-password" '
                'minlength="15" maxlength="128" required></label>')
    if account is None:
        username = input_field(values, "username", "အကောင့်အမည်", 'minlength="3" maxlength="64" required')
        form = f"""<form class="fields" action="/accounts" method="post">{csrf}{username}{telegram}{password}
<div><button class="primary">Admin ထည့်ရန်</button></div></form>"""
        return edit_page("Admin ထည့်ရန်", form, "/accounts", message, status)
    account_id = account["id"]
    form = f"""<h2>{escape(account["username"])}</h2>
<form class="fields" action="/accounts/{account_id}/telegram" method="post">{csrf}{telegram}
<p>Bot အသုံးပြုခွင့် ဖြုတ်ရန် Telegram ID ကို ရှင်းပြီး သိမ်းပါ။</p>
<div><button class="primary">Telegram ID သိမ်းရန်</button></div></form>
<details{" open" if submitted is not None and "password" in submitted else ""}><summary>စကားဝှက် ပြောင်းရန်</summary>
<form class="fields" action="/accounts/{account_id}/reset" method="post">{csrf}{password}
<div><button>စကားဝှက် သိမ်းရန်</button></div></form></details>"""
    if account["active"]:
        form += security_web.permission_editor(request, account)
    return edit_page("Admin အကောင့် ပြင်ရန်", form, "/accounts", message, status)


async def accounts(request):
    require_owner(request["account"])
    selection = request.query.get("edit")
    if selection == "new":
        return account_editor(request)
    admins = await asyncio.to_thread(auth.list_admins)
    if selection is not None:
        selected = next((account for account in admins if str(account["id"]) == selection), None)
        if selected is None:
            raise web.HTTPNotFound()
        return account_editor(request, selected)
    csrf = csrf_input(request)
    rows = "".join(account_card(account, csrf) for account in admins)
    return page("Admin အကောင့်များ", f"""<div class="actions record-bar">
<a class="control primary" href="/accounts?edit=new">+ ထည့်ရန်</a></div>
<section class="grid record-grid">{rows or "<p>Admin အကောင့် မရှိသေးပါ။</p>"}</section>""")


async def create_account(request):
    require_owner(request["account"])
    form = await read_form(request)
    verify_csrf(request, form)
    actor = await active_actor(request)
    try:
        await password_operation(
            request, auth.create_admin, form.get("username", ""),
            form.get("telegram_id", "").strip(), form.get("password", ""), actor["id"],
        )
    except ValueError as error:
        return account_editor(request, submitted=form, message=str(error) + " စကားဝှက်ကို ပြန်ထည့်ပါ။", status=400)
    raise web.HTTPSeeOther("/accounts")


async def change_account(request):
    require_owner(request["account"])
    account_id = int(request.match_info["account_id"])
    if not 0 < account_id < 2**63:
        raise web.HTTPNotFound()
    form = await read_form(request)
    verify_csrf(request, form)
    actor = await active_actor(request)
    action = request.match_info["action"]
    try:
        if action == "reset-factor":
            await asyncio.to_thread(security.reset_admin_factor, actor["id"], account_id)
            updated = True
        elif action == "permissions":
            await asyncio.to_thread(security.set_permissions, actor["id"], account_id, form.getall("permission", []))
            updated = True
        elif action == "reset":
            updated = await password_operation(request, auth.update_admin, account_id, form.get("password", ""))
        elif action == "telegram":
            updated = await asyncio.to_thread(auth.update_admin_telegram, account_id, form.get("telegram_id", "").strip())
        else:
            updated = await asyncio.to_thread(auth.update_admin, account_id)
    except ValueError as error:
        admins = await asyncio.to_thread(auth.list_admins)
        selected = next((account for account in admins if account["id"] == account_id), None)
        if selected is None:
            raise web.HTTPNotFound()
        return account_editor(request, selected, form if action == "telegram" else {"password": ""},
                              str(error), 400)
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
        web.post(r"/accounts/{account_id:[0-9]{1,19}}/{action:reset|deactivate|telegram|permissions|reset-factor}", change_account),
    ])
    app.add_routes(security_web.routes)
    app.add_routes(settings_routes)
    app.add_routes(customers_web.routes)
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
