"""Owner-only monitoring setup and rendering for the shared panel overview."""

import asyncio
from datetime import datetime, timezone
import hashlib
from html import escape

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, input_field, read_simple_form, text_value, verify_csrf
from app.admin_layout import page
from app.database import monitoring as store
from app.database.panels import panel_row
from app.services import monitoring
from app.services.panel_status import credential_cipher


routes = web.RouteTableDef()


def require_owner(actor):
    if actor["role"] != "owner":
        raise web.HTTPForbidden()


def panel_id_from(request):
    panel_id = int(request.match_info["panel_id"])
    if not 0 < panel_id < 2**63:
        raise web.HTTPNotFound()
    return panel_id


def monitoring_page(title, panel_id, message, status=200):
    return page(title, f'<p>{escape(message)}</p><p><a href="/panels/{panel_id}/monitoring">'
                       'Back to monitoring settings</a></p>', status)


def numeric_setting(form, key, low, high):
    raw = form.get(key, "")
    if not raw.isascii() or not raw.isdecimal() or len(raw) > 4 or not low <= int(raw) <= high:
        raise ValueError(f"Enter a value from {low} to {high} for {key.replace('_', ' ')}.")
    return int(raw)


def version_from(form):
    raw = form.get("version", "")
    if not raw.isascii() or not raw.isdecimal() or len(raw) > 19 or int(raw) >= 2**63:
        raise web.HTTPBadRequest(text="Invalid configuration version.")
    return int(raw)


@routes.get(r"/panels/{panel_id:[0-9]{1,19}}/monitoring")
async def settings(request):
    require_owner(request["account"])
    panel_id = panel_id_from(request)
    panel = await asyncio.to_thread(panel_row, panel_id)
    if panel is None:
        raise web.HTTPNotFound()
    config = await asyncio.to_thread(store.monitoring_row, panel_id)
    values = {field: config[field] for field in (
        "endpoint", "alerts_enabled", "cpu_limit", "memory_limit", "disk_limit", "cooldown_minutes", "version",
    )} if config else {
        "endpoint": "", "alerts_enabled": 0, "cpu_limit": store.CPU_DEFAULT,
        "memory_limit": store.MEMORY_DEFAULT, "disk_limit": store.DISK_DEFAULT,
        "cooldown_minutes": store.COOLDOWN_DEFAULT, "version": 0,
    }
    base = f"/panels/{panel_id}/monitoring"
    token = csrf_input(request)
    version = f'<input type="hidden" name="version" value="{values["version"]}">'
    endpoint = input_field(values, "endpoint", "HTTPS metrics URL", 'type="url" required maxlength="2048"')
    password = '<input name="token" type="password" autocomplete="new-password" maxlength="43"'
    password += '>' if config else ' required>'
    checked = "checked" if values["alerts_enabled"] else ""
    limits = "".join(input_field(values, key, label, 'type="number" required min="1" max="100"')
                     for key, label in (("cpu_limit", "CPU threshold (%)"),
                                        ("memory_limit", "RAM threshold (%)"), ("disk_limit", "Disk threshold (%)")))
    cooldown = input_field(values, "cooldown_minutes", "Repeat alert cooldown (minutes)",
                           'type="number" required min="5" max="1440"')
    actions = f"""<div class="actions">
<form method="post" action="{base}/test">{token}<button>Test saved endpoint</button></form>
<details><summary>Remove monitoring</summary>
<form method="post" action="{base}/remove">{token}{version}<button class="danger">Confirm removal</button></form>
</details></div>""" if config else ""
    return page("Host monitoring", f"""
<nav aria-label="Monitoring navigation"><a href="/panels">Manage panels</a>
<a href="/overview?panel={panel_id}">Inbound overview</a></nav>
<h2>{escape(panel["name"] or "Unnamed panel")}</h2>
<section class="card"><form class="fields" method="post" action="{base}/save">
{token}{version}{endpoint}
<label>Agent token {password}</label>
<p>Enter the token when adding monitoring or changing its URL. Leave it empty to keep the stored token.</p>
<label class="check"><input type="checkbox" name="alerts_enabled" value="1" {checked}> Send Telegram alerts to the Owner</label>
{limits}{cooldown}
<div><button class="primary">Save monitoring settings</button></div></form></section>
{actions}""")


@routes.post(r"/panels/{panel_id:[0-9]{1,19}}/monitoring/{action:save|test|remove}")
async def change(request):
    require_owner(request["account"])
    panel_id = panel_id_from(request)
    form = await read_simple_form(request)
    verify_csrf(request, form)
    action = request.match_info["action"]
    # Testing always uses the persisted panel configuration, even if extra fields were submitted.
    saved = await asyncio.to_thread(store.monitoring_row, panel_id)
    if action == "test":
        if saved is None:
            raise web.HTTPNotFound()
        reading = await monitoring.fetch_metrics(request.app, saved)
        if not monitoring.fresh(reading):
            return monitoring_page("Metrics unavailable", panel_id,
                                   "Could not retrieve a fresh, authenticated reading.", 502)
        return monitoring_page("Monitoring connection successful", panel_id,
                               "The saved endpoint returned a fresh reading.")
    require_owner(await active_actor(request))
    version = version_from(form)
    if action == "remove":
        if not await asyncio.to_thread(store.remove, panel_id, version):
            return monitoring_page("Monitoring settings changed", panel_id, "Reload settings and try again.", 409)
        raise web.HTTPSeeOther(f"/panels/{panel_id}/monitoring")
    try:
        endpoint = monitoring.endpoint_url(text_value(form, "endpoint", 2048, required=True))
        new_token = form.get("token", "")
        if new_token and not monitoring.TOKEN_PATTERN.fullmatch(new_token):
            raise ValueError("Enter the 43-character URL-safe token generated for this agent.")
        if not new_token and (saved is None or saved["endpoint"] != endpoint):
            raise ValueError("Enter the agent token for the new endpoint.")
        thresholds = (
            form.get("alerts_enabled") == "1",
            numeric_setting(form, "cpu_limit", 1, 100),
            numeric_setting(form, "memory_limit", 1, 100),
            numeric_setting(form, "disk_limit", 1, 100),
            numeric_setting(form, "cooldown_minutes", 5, 1440),
        )
        if new_token:
            digest = hashlib.sha256(new_token.encode("ascii")).hexdigest()
            encrypted = credential_cipher().encrypt(new_token.encode("ascii")).decode("ascii")
        else:
            digest, encrypted = saved["token_hash"], saved["token_enc"]
        await asyncio.to_thread(store.save, panel_id, version, endpoint, encrypted, digest, thresholds)
    except store.MonitoringConflict as error:
        return monitoring_page("Monitoring settings", panel_id, str(error), 409)
    except ValueError as error:
        return monitoring_page("Monitoring settings", panel_id, str(error), 400)
    raise web.HTTPSeeOther(f"/panels/{panel_id}/monitoring")


def sizes(value):
    if value is None:
        return "Unavailable"
    gib = 1024**3
    return f'{value["used"] / gib:.2f} / {value["total"] / gib:.2f} GiB'


def rate(value):
    return "Unavailable" if value is None else f"{value / 1024:.1f} KiB/s"


def uptime(value):
    if value is None:
        return "Unavailable"
    days, remainder = divmod(int(value), 86400)
    hours, seconds = divmod(remainder, 3600)
    return f"{days}d {hours}h {seconds // 60}m"


def monitoring_summary(config, reading):
    if config is None:
        return "<h3>Host metrics</h3><p>Unavailable. Agent not configured.</p>"
    if not monitoring.fresh(reading):
        return "<h3>Host metrics</h3><p>Unavailable. No fresh reading.</p>"
    stamp = datetime.fromtimestamp(reading["sampled_at"], timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC")
    cpu = reading["cpu_percent"]
    services = reading["services"]
    network = reading["network"]
    return f"""<h3>Host metrics</h3><p>Sampled {stamp}</p>
<dl><dt>CPU usage</dt><dd>{f"{cpu:.1f}%" if cpu is not None else "Unavailable"}</dd>
<dt>RAM used / total</dt><dd>{sizes(reading["memory"])}</dd>
<dt>Root disk used / total</dt><dd>{sizes(reading["disk"])}</dd>
<dt>Network receive</dt><dd>{rate(network["rx_bytes_per_sec"])}</dd>
<dt>Network transmit</dt><dd>{rate(network["tx_bytes_per_sec"])}</dd>
<dt>Host uptime</dt><dd>{uptime(reading["uptime_seconds"])}</dd>
<dt>3x-UI service</dt><dd>{(services["panel"] or "Unavailable").capitalize()}</dd>
<dt>Xray service</dt><dd>{(services["xray"] or "Unavailable").capitalize()}</dd></dl>"""
