"""Session-bound form tokens and validation shared by admin management pages."""

import asyncio
from html import escape
import hmac
import re

from aiohttp import web

from app.services.admin_auth import session_account


def require_owner(account):
    if account["role"] != "owner":
        raise web.HTTPForbidden()


def csrf_token(request):
    return hmac.digest(request["token"].encode("ascii"), b"shop-settings-write-v1", "sha256").hex()


def csrf_input(request):
    return f'<input type="hidden" name="csrf" value="{csrf_token(request)}">'


def verify_csrf(request, form):
    supplied = form.get("csrf", "")
    if not re.fullmatch(r"[0-9a-f]{64}", supplied) or not hmac.compare_digest(supplied, csrf_token(request)):
        raise web.HTTPForbidden(text="Invalid form token.")


def input_field(row, key, label, attributes=""):
    value = escape(str(row.get(key, "")))
    return f'<label>{label}<input name="{key}" value="{value}" {attributes}></label>'


async def read_simple_form(request):
    if request.content_type != "application/x-www-form-urlencoded":
        raise web.HTTPUnsupportedMediaType()
    return await request.post()


def text_value(form, key, limit, required=False):
    value = form.get(key, "").strip()
    if len(value) > limit or (required and not value):
        raise ValueError(f"Check the {key.replace('_', ' ')} field (maximum {limit} characters).")
    return value


async def active_actor(request):
    # A long-running form operation can outlive the session checked by the middleware.
    account = await asyncio.to_thread(session_account, request["token"])
    if account is None:
        raise web.HTTPUnauthorized()
    return account
