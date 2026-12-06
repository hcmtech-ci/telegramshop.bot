"""Authenticated panel administration and inbound overview."""

import asyncio
from html import escape
from urllib.parse import urlsplit

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, input_field, read_simple_form, text_value, verify_csrf
from app.admin_layout import page
from app.database import monitoring as monitor_store
from app.database import panels as store
from app.integrations.xui.client import XUIError
from app.monitoring_web import monitoring_summary
from app.services import monitoring, panel_status


routes = web.RouteTableDef()
PANEL_REQUESTS = web.AppKey("panel_requests", asyncio.Semaphore)
NAV = """<nav aria-label="Panel navigation"><a href="/">Dashboard</a>
<a href="/panels">Manage panels</a><a href="/overview">Inbound overview</a></nav>"""


def record_id(value):
    if value is not None:
        if not value.isascii() or not value.isdecimal() or len(value) > 19 or not 0 < int(value) < 2**63:
            raise web.HTTPNotFound()
        return int(value)
    return None


def panel_form(request, saved=None):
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
    suffix = f'/{saved["id"]}' if saved else ""
    revision = f'<input type="hidden" name="revision" value="{store.revision(saved)}">' if saved else ""
    password_help = ("Enter the panel password when changing the management URL or username. "
                     "Leave it blank to keep the saved password.") if saved else ""
    required = "" if saved else "required"
    fields = input_field(config, "name", "Panel name", 'required maxlength="100"')
    fields += input_field(config, "base_url", "Management URL", 'required type="url" maxlength="2048"')
    fields += input_field(config, "username", "Management username", 'required maxlength="200"')
    fields += input_field(config, "share_host", "Customer server host", 'required maxlength="253"')
    return f"""<form class="fields" method="post" action="/panels{suffix}/save">
{csrf_input(request)}{revision}{fields}
<label>Management password <input type="password" name="password" maxlength="512"
autocomplete="new-password" {required}></label>
<p>{password_help}</p>
<div class="actions"><button class="primary">{"Save changes" if saved else "Add panel"}</button>
<button formaction="/panels{suffix}/test">Test connection</button></div></form>"""


def panel_card(request, row):
    panel_id = row["id"]
    token = csrf_input(request)
    action = "disable" if row["enabled"] else "enable"
    monitor_link = (f' · <a href="/panels/{panel_id}/monitoring">Host monitoring</a>'
                    if request["account"]["role"] == "owner" else "")
    return f"""<article class="card">
<h2>{escape(row["name"] or "Unnamed panel")}</h2>
<p>{"Enabled" if row["enabled"] else "Disabled"} · <a href="/overview?panel={panel_id}">View inbounds</a>{monitor_link}</p>
{panel_form(request, row)}
<div class="actions">
<form method="post" action="/panels/{panel_id}/{action}">{token}
<button>{action.title()}</button></form>
<details><summary>Remove</summary><p>This removes the local panel configuration. Existing VPN keys stay on 3x-UI.</p>
<form method="post" action="/panels/{panel_id}/remove">{token}
<button class="danger">Confirm removal</button></form></details>
</div></article>"""


@routes.get("/panels")
async def manage_panels(request):
    rows = await asyncio.to_thread(store.panel_rows)
    cards = "".join(panel_card(request, row) for row in rows) if rows else "<p>No panels configured.</p>"
    return page("3x-UI panels", f"""{NAV}
<section class="card"><h2>Add panel</h2>{panel_form(request)}</section>
<section class="grid" aria-label="Configured panels">{cards}</section>""")


def result_page(title, message, status=200):
    return page(title, f'{NAV}<p>{escape(message)}</p>', status)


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
        return result_page("Panel changed", "Reload the panel form before editing.", 409)
    test_only = request.match_info["operation"] == "test"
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
        return result_page("Panel settings", str(error), 400)

    ciphertext = saved["password_enc"] if saved is not None else None
    try:
        if test_only or identity_changed or password:
            cipher = panel_status.credential_cipher()
            entered = bool(password)
            if not entered:
                password = panel_status.decrypt_password(cipher, saved)
            count = await check_connection(request, url, username, password)
            if test_only:
                return result_page("Connection successful", f"Retrieved {count} inbounds. No changes were saved.")
            if entered:
                ciphertext = cipher.encrypt(password.encode("utf-8")).decode("utf-8")
    except panel_status.PanelInputError as error:
        return result_page("Panel settings", str(error), 400)
    except (XUIError, asyncio.TimeoutError, OSError, UnicodeError):
        return result_page("Connection failed",
                           "Could not authenticate and read inbounds over HTTPS. Saved settings were kept.", 502)

    actor = await active_actor(request)
    config = (name, url, username, ciphertext, host)
    if not await asyncio.to_thread(store.save, panel_id, previous, config, actor):
        return result_page("Panel changed", "The saved configuration changed during the connection check.", 409)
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
    return "Unavailable" if value is None else str(value)


def inbound_row(row):
    name = escape(row["name"] or "Unnamed inbound")
    panel_inbound_id = f'#{row["id"]} · ' if row["id"] is not None else ""
    return f"""<li><h3>{panel_inbound_id}{name}{' · ' + escape(row["protocol"]) if row["protocol"] else ''}</h3>
<dl><dt>Active client keys</dt><dd>{metric(row["active"])}</dd>
<dt>Currently online clients</dt><dd>{metric(row["online"])}</dd></dl></li>"""


def overview_card(panel, report, host_summary):
    status, rows = report
    if rows is None:
        body = "<p>Inbound list unavailable.</p>"
    elif not rows:
        body = "<p>No inbounds reported.</p>"
    else:
        body = "<ul>" + "".join(inbound_row(row) for row in rows) + "</ul>"
    return f"""<article class="card"><h2>{escape(panel["name"] or "Unnamed panel")}</h2>
<dl><dt>Panel configuration</dt><dd>{"Enabled" if panel["enabled"] else "Disabled"}</dd>
<dt>Connection status</dt><dd>{escape(status)}</dd></dl>{host_summary}{body}</article>"""


@routes.get("/overview", allow_head=False)
async def overview(request):
    selected = request.query.get("panel", "")
    selected_id = record_id(selected) if selected else None
    panels = await asyncio.to_thread(store.panel_rows)
    targets = [row for row in panels if selected_id is None or row["id"] == selected_id]
    if selected_id is not None and not targets:
        raise web.HTTPNotFound()
    options = "".join(
        f'<option value="{row["id"]}"{" selected" if row["id"] == selected_id else ""}>'
        f'{escape(row["name"] or "Unnamed panel")} (#{row["id"]})</option>' for row in panels
    )
    configs = await asyncio.to_thread(monitor_store.monitoring_rows)
    panel_reports, host_readings = await asyncio.gather(
        asyncio.gather(*(panel_status.live_overview(row, request.app[PANEL_REQUESTS]) for row in targets)),
        asyncio.gather(*(monitoring.fetch_metrics(request.app, configs.get(row["id"])) for row in targets)),
    )
    cards = "".join(
        overview_card(row, report, monitoring_summary(configs.get(row["id"]), reading))
        for row, report, reading in zip(targets, panel_reports, host_readings)
    )
    return page("Inbound overview", f"""{NAV}
<form method="get" action="/overview" class="actions">
<label>Panel <select name="panel"><option value="">All panels</option>{options}</select></label>
<button>Show inbounds</button></form>
<p>Active keys are enabled and within their validity and traffic limits. Online counts use
the panel's current online list and are unavailable if an online client cannot be attributed
to a single inbound.</p>

<section class="grid" aria-label="Panel status">{cards or "<p>No panels configured.</p>"}</section>""")
