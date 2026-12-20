"""Customer Mini App routes, restricted to the separately configured HTTPS origin."""

import asyncio
from html import escape
import os
from pathlib import Path
import re
import sqlite3
from string import Template

from aiohttp import web

from app.config.mini_app import MiniAppConfig
from app.database import customer_shop as shop, mini_app as store, renewals
from app.database.admin_accounts import telegram_admin
from app.database.branding import display_names
from app.services.mini_app_auth import telegram_customer
from app.services import key_usage
from app.services.permissions import allows
from app.panels_web import PANEL_REQUESTS
from app.services.shop_order_notice import notify_order, order_payment
from app.support_web import SUPPORT_BOT


CONFIG = web.AppKey("mini_app_config", MiniAppConfig)
ASSETS = Path(__file__).with_name("mini_app")
routes = web.RouteTableDef()
CUSTOMER_CSP = (
    "default-src 'none'; script-src 'self' https://telegram.org/js/telegram-web-app.js; "
    "style-src 'self'; connect-src 'self'; img-src 'self' blob:; base-uri 'none'; "
    "form-action 'none'; frame-ancestors https://web.telegram.org"
)


class CustomerError(Exception):
    def __init__(self, status, code):
        self.status = status
        self.code = code


def response_error(status, code):
    return web.json_response({"error": code}, status=status)


def customer_surface(request, handler):
    config = request.app.get(CONFIG)
    on_customer_host = config is not None and request.host.lower() == config.host
    # The actual registered handler determines which routes are customer-facing.
    # A path prefix cannot bypass the Admin middleware.
    is_customer_route = handler in CUSTOMER_HANDLERS
    if not (on_customer_host or is_customer_route):
        return False
    if not (on_customer_host and is_customer_route and request.headers.get("X-Forwarded-Proto") == "https"):
        raise web.HTTPNotFound()
    request["customer_surface"] = True
    return True


async def handle_customer(request, handler):
    if request.method == "POST" and request.headers.get("Origin") != request.app[CONFIG].origin:
        return response_error(403, "origin")
    try:
        return await handler(request)
    except CustomerError as error:
        return response_error(error.status, error.code)
    except sqlite3.Error:
        return response_error(503, "unavailable")


def customer_state(user_id):
    actor = telegram_admin(user_id)
    user, blocked = store.access_state(user_id, allows(actor, "admin"))
    return user, blocked, allows(actor, "keys")


async def customer(request):
    header = request.headers.get("Authorization", "")
    scheme, _, init_data = header.partition(" ")
    try:
        if scheme != "tma":
            raise ValueError
        verified = telegram_customer(init_data, os.getenv("BOT_TOKEN", "").strip())
    except (ValueError, UnicodeError, RecursionError):
        raise CustomerError(401, "launch") from None
    user, blocked, is_admin = await asyncio.to_thread(customer_state, verified["id"])
    if blocked:
        raise CustomerError(403, blocked)
    request["verified_telegram_user"] = verified
    return verified["id"], user, is_admin


def asset(name, content_type):
    return web.Response(body=(ASSETS / name).read_bytes(), content_type=content_type, charset="utf-8")


@routes.get("/mini")
async def shell(request):
    names = await asyncio.to_thread(display_names)
    markup = Template((ASSETS / "index.html").read_text(encoding="utf-8"))
    return web.Response(text=markup.substitute(shop_name=escape(names["shop_name"]),
                                                mini_app_name=escape(names["mini_app_name"])),
                        content_type="text/html")


@routes.get("/mini/shop.css")
async def stylesheet(request):
    return asset("shop.css", "text/css")


@routes.get("/mini/shop.js")
async def browser_code(request):
    return asset("shop.js", "application/javascript")


@routes.get("/mini/api/session")
async def session(request):
    user_id, user, is_admin = await customer(request)
    telegram_user = request["verified_telegram_user"]
    display_name = " ".join(telegram_user[field].strip() for field in ("first_name", "last_name")
                            if isinstance(telegram_user.get(field), str) and telegram_user[field].strip())
    return web.json_response({
        "name": user["name"] if user else None, "balance": str(user["balance"]) if user else "0",
        "admin_free": is_admin, "registered": user is not None,
        "bot_username": request.app[CONFIG].bot_username,
        "telegram_name": display_name or None, "telegram_id": str(user_id),
    })


@routes.get(r"/mini/api/list/{section:plans|payments|keys|orders|renewals|support}")
async def section(request):
    user_id, user, _ = await customer(request)
    offset = request.query.get("offset", "0")
    if not re.fullmatch(r"[0-9]{1,9}", offset):
        raise CustomerError(400, "invalid")
    offset = int(offset)
    section_name = request.match_info["section"]
    items, more = await asyncio.to_thread(store.section_data, section_name, user_id,
                                          user["name"] if user else None, offset)
    if section_name == "keys":
        async def read_usage(item):
            async def fetch():
                async with request.app[PANEL_REQUESTS]:
                    return await key_usage.current(user_id, item["kind"], int(item["id"]))
            try:
                item["usage"] = await asyncio.wait_for(fetch(), timeout=10)
            except asyncio.TimeoutError:
                item["usage"] = None
        await asyncio.gather(*(read_usage(item) for item in items))
    return web.json_response({"items": items, "next": offset + store.PAGE if more else None})


def positive_id(value):
    if not isinstance(value, str) or not re.fullmatch(r"[0-9]{1,19}", value):
        raise CustomerError(400, "invalid")
    number = int(value)
    if not 0 < number <= shop.MAX_SQLITE_INTEGER:
        raise CustomerError(400, "invalid")
    return number


@routes.get(r"/mini/api/payment/{account_id:[0-9]{1,19}}/qr")
async def qr(request):
    await customer(request)
    account = await asyncio.to_thread(shop.payment_quote, positive_id(request.match_info["account_id"]))
    if account is None or not account["qr_png"]:
        raise CustomerError(404, "changed")
    return web.Response(body=account["qr_png"], content_type="image/png")


async def json_fields(request, fields):
    if request.content_type != "application/json":
        raise CustomerError(415, "invalid")
    try:
        body = await request.json()
    except (ValueError, UnicodeError, RecursionError):
        raise CustomerError(400, "invalid") from None
    if not isinstance(body, dict) or body.keys() != fields or any(not isinstance(v, str) for v in body.values()):
        raise CustomerError(400, "invalid")
    return body


async def submitted_plan(body):
    plan = await asyncio.to_thread(shop.plan_quote, positive_id(body["plan_id"]))
    if plan is None or body["revision"] != store.quote_revision(plan):
        raise CustomerError(409, "changed")
    return plan


@routes.post("/mini/api/purchase")
async def purchase(request):
    user_id, user, is_admin = await customer(request)
    body = await json_fields(request, {"plan_id", "revision", "intent"})
    if not re.fullmatch(r"[a-f0-9]{32}", body["intent"]):
        raise CustomerError(400, "invalid")
    token = f'mini:{user_id}:{body["intent"]}'
    existing = await asyncio.to_thread(store.submitted_order, user_id, token)
    if existing:
        return web.json_response({"id": existing, "already_submitted": True})
    bot = request.app.get(SUPPORT_BOT)
    if user is None or bot is None:
        raise CustomerError(503, "open_bot" if user is None else "unavailable")
    plan = await submitted_plan(body)
    try:
        result, order_id = await asyncio.to_thread(shop.create_order, user_id, plan, token, is_admin, renewals.timestamp())
    except ValueError:
        raise CustomerError(409, "changed") from None
    if result == "created":
        await notify_order(bot, order_id, user["name"], user_id, plan, order_payment(plan, is_admin))
        return web.json_response({"id": str(order_id)}, status=201)
    if result == "duplicate":
        existing = await asyncio.to_thread(store.submitted_order, user_id, token)
        return web.json_response({"id": existing, "already_submitted": True})
    raise CustomerError(409, result)


@routes.post("/mini/api/renewal")
async def renewal(request):
    user_id, _, _ = await customer(request)
    body = await json_fields(request, {"kind", "key_id", "plan_id", "revision"})
    if body["kind"] not in renewals.TABLES:
        raise CustomerError(400, "invalid")
    key_id = positive_id(body["key_id"])
    plan = await submitted_plan(body)
    try:
        renewal_id, created = await asyncio.to_thread(renewals.request_renewal, user_id, body["kind"], key_id, plan)
    except ValueError:
        raise CustomerError(409, "changed") from None
    return web.json_response({"id": str(renewal_id), "created": created}, status=201 if created else 200)


CUSTOMER_HANDLERS = frozenset(route.handler for route in routes)
