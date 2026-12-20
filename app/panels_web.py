"""Authenticated panel administration and inbound overview."""

import asyncio
from html import escape
from urllib.parse import urlsplit

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, input_field, read_simple_form, text_value, verify_csrf
from app.admin_layout import edit_page, page, record_menu, remove_confirmation
from app.database import monitoring as monitor_store
from app.database import panels as store
from app.integrations.xui.client import XUIError
from app.monitoring_web import monitoring_summary
from app.services import monitoring, panel_status
from app.services.permissions import allows


routes = web.RouteTableDef()
PANEL_REQUESTS = web.AppKey("panel_requests", asyncio.Semaphore)


def record_id(value):
    if value is not None:
        if not value.isascii() or not value.isdecimal() or len(value) > 19 or not 0 < int(value) < 2**63:
            raise web.HTTPNotFound()
        return int(value)
    return None


def panel_form(request, saved=None, submitted=None):
    saved = dict(saved) if saved else {}
    config = {key: saved.get(key) or "" for key in ("name", "base_url", "username", "share_host")}
    if saved:
        # Legacy panels without an explicit host used the old management hostname.
        try:
            valid_url = panel_status.management_url(config["base_url"])
        except panel_status.PanelInputError:
            valid_url = ""
        if not config["share_host"]:
            try:
                config["share_host"] = urlsplit(config["base_url"]).hostname or ""
                panel_status.host_value(config["share_host"])
            except ValueError:
                config["share_host"] = ""
        config["base_url"] = valid_url
    if submitted is not None:
        config.update((key, submitted.get(key, "")) for key in config)
    suffix = f'/{saved["id"]}' if saved else ""
    revision = f'<input type="hidden" name="revision" value="{store.revision(saved)}">' if saved else ""
    password_help = ("စီမံရန် URL သို့မဟုတ် စီမံသူအမည် ပြောင်းလျှင် Panel စကားဝှက် ထည့်ပါ။ "
                     "သိမ်းထားသည့် စကားဝှက်ကို ဆက်သုံးရန် ကွက်လပ်ထားပါ။") if saved else ""
    required = "" if saved else "required"
    fields = input_field(config, "name", "Panel အမည်", 'required maxlength="100"')
    fields += input_field(config, "base_url", "စီမံရန် URL", 'required type="url" maxlength="2048"')
    fields += input_field(config, "username", "စီမံသူအမည်", 'required maxlength="200"')
    fields += input_field(config, "share_host", "ဖောက်သည် ချိတ်ဆက်မည့် host", 'required maxlength="253"')
    return f"""<form class="fields" method="post" action="/panels{suffix}/save">
{csrf_input(request)}{revision}{fields}
<label>စီမံသူ စကားဝှက် <input type="password" name="password" maxlength="512"
autocomplete="new-password" {required}></label>
<p>{password_help}</p>
<div class="actions"><button class="primary">{"ပြောင်းလဲမှု သိမ်းရန်" if saved else "Panel ထည့်ရန်"}</button>
<button formaction="/panels{suffix}/test">ချိတ်ဆက်မှု စစ်ရန်</button></div></form>"""


def panel_editor(request, saved=None, submitted=None, message="", status=200):
    if submitted is not None and submitted.get("password"):
        message += " Panel စကားဝှက်ကို ပြန်ထည့်ပါ။"
    return edit_page("Panel ပြင်ရန်" if saved else "Panel ထည့်ရန်",
                     panel_form(request, saved, submitted), "/panels", message, status)


def panel_card(request, row):
    panel_id = row["id"]
    token = csrf_input(request)
    action = "disable" if row["enabled"] else "enable"
    monitoring = (f'<a class="control" href="/panels/{panel_id}/monitoring">ဆာဗာ စောင့်ကြည့်မှု</a>'
                  if request["account"]["role"] == "owner" else "")
    secondary = f"""<form method="post" action="/panels/{panel_id}/{action}">{token}
<button>{"ပိတ်ရန်" if row["enabled"] else "ဖွင့်ရန်"}</button></form>
<form method="post" action="/panels/{panel_id}/test">{token}
<input type="hidden" name="revision" value="{store.revision(row)}">
<input type="hidden" name="use_saved" value="1"><button>ချိတ်ဆက်မှု စစ်ရန်</button></form>{monitoring}"""
    menu = record_menu(secondary + remove_confirmation(
        f"/panels/{panel_id}/remove", token,
        "ဤ Panel ဆက်တင်ကို ဖယ်ရှားမည်။ လက်ရှိ VPN key များသည် 3x-UI ပေါ်တွင် ကျန်ရှိပါမည်။"))
    return f"""<article class="card record-card">
<h2>{escape(row["name"] or "အမည်မဲ့ Panel")}</h2>
<p><span class="chip{'' if row["enabled"] else ' off'}">{"ဖွင့်ထားသည်" if row["enabled"] else "ပိတ်ထားသည်"}</span></p>
<p>{escape(row["share_host"] or "ဖောက်သည် Host မသတ်မှတ်ရသေးပါ")}</p>
<div class="actions"><a class="control" href="/panels?edit={panel_id}">ပြင်ရန်</a>
<a class="control" href="/overview?panel={panel_id}">Inbound များ</a>{menu}</div></article>"""


@routes.get("/panels")
async def manage_panels(request):
    selection = request.query.get("edit")
    if selection == "new":
        return panel_editor(request)
    if selection is not None:
        saved = await asyncio.to_thread(store.panel_row, record_id(selection))
        if saved is None:
            raise web.HTTPNotFound()
        return panel_editor(request, saved)
    rows = await asyncio.to_thread(store.panel_rows)
    cards = "".join(panel_card(request, row) for row in rows) if rows else "<p>Panel မသတ်မှတ်ရသေးပါ။</p>"
    return page("3x-UI Panel များ", f"""
<div class="actions record-bar"><a class="control primary" href="/panels?edit=new">+ ထည့်ရန်</a></div>
<section class="grid record-grid" aria-label="သတ်မှတ်ထားသော Panel များ">{cards}</section>""")


def result_page(title, message, status=200):
    return page(title, f'<p class="notice{" error" if status >= 400 else ""}">{escape(message)}</p>'
                '<p><a href="/panels">Panel များသို့ ပြန်သွားရန်</a></p>', status)


async def check_connection(request, url, username, password):
    async def connect():
        async with request.app[PANEL_REQUESTS]:
            return await panel_status.probe(url, username, password)

    return await asyncio.wait_for(connect(), timeout=15)


@routes.post(r"/panels/{operation:save|test}")
@routes.post(r"/panels/{panel_id:[0-9]{1,19}}/{operation:save|test}")
async def save_or_test(request):
    form = await read_simple_form(request)
    verify_csrf(request, form)
    panel_id = record_id(request.match_info.get("panel_id"))
    saved = await asyncio.to_thread(store.panel_row, panel_id) if panel_id is not None else None
    if panel_id is not None and saved is None:
        raise web.HTTPNotFound()
    previous = store.revision(saved) if saved is not None else None
    if previous is not None and previous != form.get("revision"):
        return result_page("Panel ပြောင်းလဲထားသည်", "ပြင်ဆင်ရန် စာမျက်နှာကို ပြန်ဖွင့်ပါ။", 409)
    test_only = request.match_info["operation"] == "test"
    if test_only and saved is not None and form.get("use_saved") == "1":
        try:
            url = panel_status.management_url(saved["base_url"])
            password = panel_status.decrypt_password(panel_status.credential_cipher(), saved)
            count = await check_connection(request, url, saved["username"], password)
        except (ValueError, XUIError, asyncio.TimeoutError, OSError):
            return result_page("ချိတ်ဆက်မှု မအောင်မြင်ပါ", "သိမ်းထားသော Panel ဖြင့် Inbound များကို ဖတ်၍ မရပါ။", 502)
        return result_page("ချိတ်ဆက်မှု အောင်မြင်သည်", f"Inbound {count} ခု ရရှိသည်။")
    try:
        name = text_value(form, "name", 100, required=True)
        url = panel_status.management_url(text_value(form, "base_url", 2048, required=True))
        username = text_value(form, "username", 200, required=True)
        host = text_value(form, "share_host", 253, required=True)
        panel_status.host_value(host)
        password = form.get("password", "")
        if len(password) > 512:
            raise panel_status.PanelInputError("The management password is too long.")
        identity_changed = saved is None or url != (saved["base_url"] or "").rstrip("/") or username != saved["username"]
        if identity_changed and not password:
            raise panel_status.PanelInputError("Enter the panel password for the proposed management URL and username.")
    except ValueError as error:
        return panel_editor(request, saved, form, str(error), 400)

    ciphertext = saved["password_enc"] if saved is not None else None
    try:
        if test_only or identity_changed or password:
            cipher = panel_status.credential_cipher()
            entered = bool(password)
            if not entered:
                password = panel_status.decrypt_password(cipher, saved)
            count = await check_connection(request, url, username, password)
            if test_only:
                return panel_editor(request, saved, form, f"Inbound {count} ခု ရရှိသည်။ ပြောင်းလဲမှုများ မသိမ်းရသေးပါ။")
            if entered:
                ciphertext = cipher.encrypt(password.encode("utf-8")).decode("utf-8")
    except panel_status.PanelInputError as error:
        return panel_editor(request, saved, form, str(error), 400)
    except (XUIError, asyncio.TimeoutError, OSError, UnicodeError):
        return panel_editor(request, saved, form,
                           "HTTPS ဖြင့် အတည်ပြုပြီး Inbound များကို ဖတ်၍ မရပါ။ သိမ်းထားသော ဆက်တင်များ ကျန်ရှိပါသည်။", 502)

    actor = await active_actor(request)
    config = (name, url, username, ciphertext, host)
    if not await asyncio.to_thread(store.save, panel_id, previous, config, actor):
        return panel_editor(request, saved, form, "ချိတ်ဆက်မှု စစ်နေစဉ် သိမ်းထားသော ဆက်တင် ပြောင်းလဲသွားသည်။ စာမျက်နှာကို ပြန်ဖွင့်ပါ။", 409)
    raise web.HTTPSeeOther("/panels")


@routes.post(r"/panels/{panel_id:[0-9]{1,19}}/{action:enable|disable|remove}")
async def change_panel(request):
    form = await read_simple_form(request)
    verify_csrf(request, form)
    actor = await active_actor(request)
    panel_id = record_id(request.match_info["panel_id"])
    if not await asyncio.to_thread(store.change, panel_id, request.match_info["action"], actor):
        raise web.HTTPNotFound()
    raise web.HTTPSeeOther("/panels")


def metric(value):
    return "မရရှိပါ" if value is None else str(value)


def inbound_label(row):
    name = escape(row["name"] or "အမည်မဲ့ Inbound")
    inbound_id = f'#{row["id"]} · ' if row["id"] is not None else ""
    protocol = ' · ' + escape(row["protocol"]) if row["protocol"] else ""
    return f"{inbound_id}{name}{protocol}"


def inbound_row(row):
    return f"""<tr><th scope="row">{inbound_label(row)}</th>
<td>{metric(row["active"])}</td><td>{metric(row["online"])}</td></tr>"""


def inbound_card(row):
    return f"""<article class="inbound-card"><h3>{inbound_label(row)}</h3>
<dl class="metrics"><div><dt>အသုံးပြုနိုင်သော Key</dt><dd>{metric(row["active"])}</dd></div>
<div><dt>အွန်လိုင်း</dt><dd>{metric(row["online"])}</dd></div></dl></article>"""


def overview_card(panel, report, config, reading, show_inbounds, can_monitor=True, can_list=True):
    status, rows, online = report
    connected = status == "Connected"
    connection = {"Connected": "ချိတ်ဆက်ထားသည်", "Connection check timed out": "ချိတ်ဆက်မှု စစ်ဆေးချိန်ကုန်သွားသည်",
                  "Connection check failed": "ချိတ်ဆက်မှု မအောင်မြင်ပါ"}.get(status, status)
    if not show_inbounds:
        body = f'<a href="/overview?panel={panel["id"]}">Inbound များ ကြည့်ရန်</a>' if can_list else ""
    elif rows is None:
        body = '<p class="notice">Inbound စာရင်း မရရှိပါ။</p>'
    elif not rows:
        body = '<p class="notice">Inbound မရှိသေးပါ။</p>'
    else:
        body = ('<div class="table-scroll inbound-table" tabindex="0"><table aria-label="Inbound များ"><thead><tr>'
                '<th scope="col">Inbound</th><th scope="col">အသုံးပြုနိုင်သော Key</th><th scope="col">အွန်လိုင်း</th>'
                '</tr></thead><tbody>' + "".join(inbound_row(row) for row in rows) + "</tbody></table></div>"
                + '<div class="inbound-cards">' + "".join(inbound_card(row) for row in rows) + "</div>")
    host_summary = monitoring_summary(config, reading) if can_monitor else ""
    return f"""<article class="card"><h2>{escape(panel["name"] or "အမည်မဲ့ Panel")}</h2>
<span class="chip{' off' if not connected else ''}">{escape(connection)}</span>
<dl class="metrics"><div><dt>Panel အခြေအနေ</dt><dd>{"ဖွင့်ထားသည်" if panel["enabled"] else "ပိတ်ထားသည်"}</dd></div>
<div><dt>လက်ရှိ အွန်လိုင်း Client</dt><dd>{metric(online)}</dd></div></dl>{host_summary}{body}</article>"""


@routes.get("/overview", allow_head=False)
async def overview(request):
    return await panel_dashboard(request, show_inbounds=True)


async def panel_dashboard(request, show_inbounds=False):
    selected = request.query.get("panel", "")
    selected_id = record_id(selected) if selected else None
    panels = await asyncio.to_thread(store.panel_rows)
    targets = [row for row in panels if selected_id is None or row["id"] == selected_id]
    if selected_id is not None and not targets:
        raise web.HTTPNotFound()
    options = "".join(
        f'<option value="{row["id"]}"{" selected" if row["id"] == selected_id else ""}>'
        f'{escape(row["name"] or "အမည်မဲ့ Panel")} (#{row["id"]})</option>' for row in panels
    )
    can_monitor = allows(request["account"], "monitoring")
    can_list = allows(request["account"], "panels")
    configs = await asyncio.to_thread(monitor_store.monitoring_rows) if can_monitor else {}
    panel_reports, host_readings = await asyncio.gather(
        asyncio.gather(*(panel_status.live_overview(row, request.app[PANEL_REQUESTS]) for row in targets)),
        asyncio.gather(*(monitoring.fetch_metrics(request.app, configs.get(row["id"])) for row in targets)),
    )
    cards = "".join(
        overview_card(row, report, configs.get(row["id"]), reading, show_inbounds, can_monitor, can_list)
        for row, report, reading in zip(targets, panel_reports, host_readings)
    )
    title = "Inbound များ" if show_inbounds else "ခြုံငုံသုံးသပ်ချက်"
    path = "/overview" if show_inbounds else "/"
    return page(title, f"""
<p class="lede">Panel ချိတ်ဆက်မှု၊ ဆာဗာအသုံးပြုမှုနှင့် လက်ရှိ အွန်လိုင်း Client များ</p>
<form method="get" action="{path}" class="card actions filter">
<label>Panel ရွေးရန် <select name="panel"><option value="">Panel အားလုံး</option>{options}</select></label>
<button class="primary">ကြည့်ရန်</button></form>
<section class="grid" aria-label="Panel အခြေအနေ">{cards or '<p class="notice">Panel မသတ်မှတ်ရသေးပါ။ <a href="/panels">Panel ထည့်ရန်</a></p>'}</section>""")
