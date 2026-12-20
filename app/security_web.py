"""Protected account security, sessions and factor enrollment."""

import asyncio
from datetime import datetime, timezone
from html import escape
from io import BytesIO
import ipaddress
import os

from aiohttp import web

from app.admin_forms import csrf_input, read_simple_form, verify_csrf
from app.admin_layout import edit_page, page
from app.services import auth_security as security
from app.services.permissions import PERMISSIONS, allows


routes = web.RouteTableDef()
COOKIE = "__Host-admin_session"
PASSWORD_WORK = web.AppKey("password_work", asyncio.Lock)


def peer_ip(request):
    try:
        peer = ipaddress.ip_address(request.remote)
    except ValueError:
        return "unknown"
    trusted = {value.strip() for value in os.environ.get("ADMIN_TRUSTED_PROXY_IPS", "").split(",")}
    # Accept only a single address from an explicitly trusted proxy that overwrites the header.
    headers = request.headers.getall("X-Forwarded-For", [])
    if str(peer) in trusted and len(headers) == 1:
        try:
            return str(ipaddress.ip_address(headers[0]))
        except ValueError:
            pass
    return str(peer)


async def password_operation(request, operation, *args):
    lock = request.app[PASSWORD_WORK]
    if lock.locked():
        raise web.HTTPTooManyRequests(headers={"Retry-After": "1"})
    async with lock:
        return await asyncio.to_thread(operation, *args)


def redirect(location, token=None):
    response = web.Response(status=303, headers={"Location": location})
    if token:
        set_cookie(response, token)
    return response


def set_cookie(response, token):
    response.set_cookie(COOKIE, token, max_age=security.SESSION_SECONDS, path="/",
                        secure=True, httponly=True, samesite="Strict")


def ensure_recent(request):
    account = request["account"]
    if (account["has_totp"] or account["totp_required"]) and (
            not account["has_totp"] or security.timestamp() - account["verified_at"] >= security.RECENT_SECONDS):
        return page("လုံခြုံရေး အတည်ပြုရန်", '<p>ဆက်လုပ်ရန် လုံခြုံရေး စာမျက်နှာတွင် ပြန်လည်အတည်ပြုပါ။</p>'
                    '<a class="control" href="/security">လုံခြုံရေး ဆက်တင်</a>', 403)
    return None


def password_fields(with_factor):
    return ('<label>လက်ရှိ စကားဝှက်<input type="password" name="password" autocomplete="current-password" '
            'required maxlength="128"></label>' + (factor_field() if with_factor else ""))


def factor_field(required=True):
    return ('<label>2FA သို့မဟုတ် ပြန်လည်ရယူရန် ကုဒ်<input name="factor" autocomplete="one-time-code" '
            f'maxlength="27" {"required" if required else ""}></label>')


def post_form(request, path, label, fields=""):
    return (f'<form class="fields" action="{path}" method="post">{csrf_input(request)}{fields}'
            f'<div><button class="primary">{label}</button></div></form>')


async def render(request, message="", status=200):
    actor = request["account"]
    enabled, enforced = actor["has_totp"], actor["totp_required"]
    pending = await asyncio.to_thread(security.enrollment_key, request["token"]) if not enabled else None
    content = f'<p class="notice error" role="alert">{escape(message)}</p>' if message else ""
    content += ('<p>2FA ဖွင့်ထားပါသည်။</p>' if enabled else '<p>2FA ပိတ်ထားပါသည်။</p>')
    if enforced and not enabled:
        content += '<p class="notice">Owner က Admin 2FA သတ်မှတ်ထားပါသည်။ ဆက်သုံးရန် ဦးစွာ ဖွင့်ပါ။</p>'
    if pending:
        fields = '<label>Authenticator ကုဒ်<input name="factor" inputmode="numeric" autocomplete="one-time-code" required maxlength="6" pattern="[0-9]{6}"></label>'
        content += (f'<p>Authenticator တွင် QR ကို ဖတ်ပါ၊ သို့မဟုတ် ဤ key ကို ထည့်ပါ။</p>'
                    f'<img src="/security/qr" class="qr" alt="Authenticator enrollment QR"><p><code>{escape(pending)}</code></p>'
                    + post_form(request, "/security/confirm", "2FA အတည်ပြုရန်", fields)
                    + post_form(request, "/security/cancel", "ပယ်ဖျက်ရန်"))
    elif not enabled:
        content += post_form(request, "/security/enroll", "2FA စတင်ဖွင့်ရန်", password_fields(False))
    else:
        for operation, label in (("reauthenticate", "ပြန်လည် အတည်ပြုရန်"),
                                 ("regenerate", "ပြန်လည်ရယူရန် ကုဒ်များ အသစ်ထုတ်ရန်"),
                                 ("disable", "2FA ပိတ်ရန်")):
            if operation != "disable" or not enforced:
                content += (f'<details><summary>{label}</summary>'
                            + post_form(request, "/security/" + operation, label, password_fields(True)) + "</details>")
    if allows(actor, "owner"):
        policy = await asyncio.to_thread(security.enforcement)
        content += '<hr><h2>Admin 2FA</h2>' + post_form(
            request, "/security/policy", "စည်းမျဉ်း သိမ်းရန်",
            f'<label class="check"><input type="checkbox" name="required" value="1" {"checked" if policy else ""}> Admin များ 2FA ဖွင့်ရန် မဖြစ်မနေ</label>')
        events = await asyncio.to_thread(security.recent_events)
        items = "".join(f'<li>{time_label(row["created_at"])} · {escape(row["action"])} · #{row["account_id"] or "—"}</li>'
                        for row in events)
        content += f'<details><summary>လတ်တလော လုံခြုံရေးမှတ်တမ်း</summary><ul>{items}</ul></details>'
    return edit_page("အကောင့် လုံခြုံရေး", content, "/", status=status)


@routes.get("/security")
async def settings(request):
    return await render(request)


@routes.get("/security/qr")
async def qr(request):
    import qrcode

    secret = await asyncio.to_thread(security.enrollment_key, request["token"])
    if secret is None or request["account"]["has_totp"]:
        raise web.HTTPNotFound()
    uri = security.provisioning_uri(request["account"]["username"], secret)
    png = BytesIO()
    qrcode.make(uri).save(png, format="PNG")
    return web.Response(body=png.getvalue(), content_type="image/png", headers={"Cache-Control": "no-store"})


def display_codes(token, codes):
    rows = "".join(f"<li><code>{escape(code)}</code></li>" for code in codes)
    response = page("ပြန်လည်ရယူရန် ကုဒ်များ", f"""<section class="card editor">
<p>တစ်ကြိမ်စီသာ အသုံးပြုနိုင်သည်။ ယခု ကူးသိမ်းထားပါ။</p><ul>{rows}</ul>
<a class="control" href="/security">လုံခြုံရေး ဆက်တင်သို့ ပြန်ရန်</a></section>""")
    set_cookie(response, token)
    return response


@routes.post(r"/security/{operation:enroll|confirm|cancel|disable|regenerate|reauthenticate|policy}")
async def change(request):
    form = await read_simple_form(request)
    verify_csrf(request, form)
    operation = request.match_info["operation"]
    token = request["token"]
    try:
        if operation == "cancel":
            await asyncio.to_thread(security.cancel_enrollment, token)
            return redirect("/security")
        if operation == "policy":
            if not allows(request["account"], "owner"):
                raise web.HTTPForbidden()
            response = ensure_recent(request)
            if response is not None:
                return response
            await asyncio.to_thread(security.set_enforcement, request["account"]["id"], form.get("required") == "1")
            return redirect("/security")
        if operation == "confirm":
            result = await asyncio.to_thread(security.confirm_enrollment, token, form.get("factor", ""), peer_ip(request))
        else:
            result = await password_operation(request, security.credentials, token, form.get("password", ""),
                                              form.get("factor", ""), peer_ip(request), operation)
    except security.Throttled:
        raise web.HTTPTooManyRequests(headers={"Retry-After": str(security.WINDOW_SECONDS)}) from None
    except security.SecurityError:
        return await render(request, "လုပ်ဆောင်မှု မအောင်မြင်ပါ။ အကောင့် ဆက်တင်ကို စစ်ပါ။", 400)
    if result is None:
        return await render(request, "အတည်ပြုချက် မမှန်ပါ။", 401)
    if operation in ("confirm", "regenerate"):
        return display_codes(*result)
    if operation == "enroll":
        return redirect("/security")
    return redirect("/security", result)


def time_label(stamp):
    return datetime.fromtimestamp(stamp, timezone.utc).strftime("%Y-%m-%d %H:%M UTC") if stamp else "—"


@routes.get("/sessions")
async def session_page(request):
    try:
        rows = await asyncio.to_thread(security.sessions, request["token"])
    except security.SecurityError:
        raise web.HTTPUnauthorized() from None
    items = "".join(f"""<article class="card record-card">
<h2>{"လက်ရှိ ဝင်ထားမှု" if row["current"] else "အခြား ဝင်ထားမှု"}</h2>
<p>{time_label(row["created_at"])} · {time_label(row["expires_at"])}</p>
{post_form(request, "/sessions/revoke", "ဝင်ထားမှု ရပ်ရန်", f'<input type="hidden" name="session" value="{row["reference"]}">')}
</article>""" for row in rows)
    action = post_form(request, "/sessions/revoke", "အခြား ဝင်ထားမှုအားလုံး ရပ်ရန်",
                       '<input type="hidden" name="session" value="others">')
    return page("ဝင်ထားသော စက်များ", f'<div class="actions">{action}</div><div class="grid record-grid">{items}</div>')


@routes.post("/sessions/revoke")
async def revoke(request):
    form = await read_simple_form(request)
    verify_csrf(request, form)
    try:
        retained = await asyncio.to_thread(security.revoke, request["token"], form.get("session", ""))
    except security.SecurityError:
        raise web.HTTPBadRequest() from None
    response = redirect("/sessions" if retained else "/login")
    if not retained:
        response.set_cookie(COOKIE, "", max_age=0, path="/", secure=True, httponly=True, samesite="Strict")
    return response


def permission_editor(request, admin):
    denied = set((admin["denied_permissions"] or "").split(","))
    fields = "".join(f'<label class="check"><input type="checkbox" name="permission" value="{name}" '
                     f'{"checked" if name not in denied else ""}> {label}</label>' for name, label in PERMISSIONS.items())
    path = f'/accounts/{admin["id"]}'
    return ("<hr><h2>Admin လုပ်ပိုင်ခွင့်များ</h2>"
            + post_form(request, path + "/permissions", "လုပ်ပိုင်ခွင့် သိမ်းရန်", fields)
            + '<details><summary>Admin 2FA ပြန်သတ်မှတ်ရန်</summary>'
            + post_form(request, path + "/reset-factor", "2FA ပြန်သတ်မှတ်မှု အတည်ပြုရန်") + "</details>")
