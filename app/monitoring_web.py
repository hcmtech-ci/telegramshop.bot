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
    return page(title, f'<p class="notice{" error" if status >= 400 else ""}">{escape(message)}</p>'
                       f'<p><a href="/panels/{panel_id}/monitoring">'
                       'စောင့်ကြည့်မှု ဆက်တင်များသို့ ပြန်ရန်</a></p>', status)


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
        "endpoint", "alerts_enabled", "cpu_limit", "memory_limit", "disk_limit", "cooldown_minutes",
        "poll_interval_sec", "version",
        "failure_threshold",
    )} if config else {
        "endpoint": "", "alerts_enabled": 0, "cpu_limit": store.CPU_DEFAULT,
        "memory_limit": store.MEMORY_DEFAULT, "disk_limit": store.DISK_DEFAULT,
        "cooldown_minutes": store.COOLDOWN_DEFAULT, "poll_interval_sec": store.POLL_INTERVAL_DEFAULT,
        "failure_threshold": store.FAILURE_THRESHOLD_DEFAULT, "version": 0,
    }
    base = f"/panels/{panel_id}/monitoring"
    token = csrf_input(request)
    version = f'<input type="hidden" name="version" value="{values["version"]}">'
    endpoint = input_field(values, "endpoint", "တိုင်းတာချက် HTTPS URL", 'type="url" required maxlength="2048"')
    password = '<input name="token" type="password" autocomplete="new-password" maxlength="43"'
    password += '>' if config else ' required>'
    checked = "checked" if values["alerts_enabled"] else ""
    limits = "".join(input_field(values, key, label, 'type="number" required min="1" max="100"')
                     for key, label in (("cpu_limit", "CPU သတိပေးအဆင့် (%)"),
                                        ("memory_limit", "RAM သတိပေးအဆင့် (%)"), ("disk_limit", "Disk သတိပေးအဆင့် (%)")))
    cooldown = input_field(values, "cooldown_minutes", "ထပ်မံ သတိပေးရန် ကြာချိန် (မိနစ်)",
                           'type="number" required min="5" max="1440"')
    poll_interval = input_field(values, "poll_interval_sec", "တိုင်းတာမှု စစ်ဆေးရန် ကြားကာလ (စက္ကန့်)",
                                'type="number" required min="15" max="25"')
    failure_threshold = input_field(values, "failure_threshold", "သတိပေးမီ ဆက်တိုက် မအောင်မြင်မှုများ",
                                    'type="number" required min="1" max="10"')
    actions = f"""<div class="actions">
<form method="post" action="{base}/test">{token}<button>သိမ်းထားသည့် URL စစ်ရန်</button></form>
<details><summary>စောင့်ကြည့်မှု ဖယ်ရန်</summary>
<form method="post" action="{base}/remove">{token}{version}<button class="danger">ဖယ်ရှားမှု အတည်ပြုရန်</button></form>
</details></div>""" if config else ""
    return page("ဆာဗာ စောင့်ကြည့်မှု", f"""
<p><a href="/overview?panel={panel_id}">Inbound များ ကြည့်ရန်</a></p>
<h2>{escape(panel["name"] or "Unnamed panel")}</h2>
<section class="card"><form class="fields" method="post" action="{base}/save">
{token}{version}{endpoint}
<label>Agent token {password}</label>
<p>စောင့်ကြည့်မှု ထည့်ရာတွင် သို့မဟုတ် URL ပြောင်းရာတွင် token ထည့်ပါ။ သိမ်းထားသည့် token ကို ဆက်သုံးရန် ကွက်လပ်ထားပါ။</p>
<label class="check"><input type="checkbox" name="alerts_enabled" value="1" {checked}> Owner ကို Telegram မှ သတိပေးရန်</label>
{limits}{cooldown}{failure_threshold}{poll_interval}
<div><button class="primary">စောင့်ကြည့်မှု ဆက်တင် သိမ်းရန်</button></div></form></section>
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
            numeric_setting(form, "poll_interval_sec", 15, 25),
            numeric_setting(form, "failure_threshold", 1, 10),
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
        return "မရရှိပါ"
    gib = 1024**3
    return f'{value["used"] / gib:.2f} / {value["total"] / gib:.2f} GiB'


def rate(value):
    return "မရရှိပါ" if value is None else f"{value / 1024:.1f} KiB/s"


def uptime(value):
    if value is None:
        return "မရရှိပါ"
    days, remainder = divmod(int(value), 86400)
    hours, seconds = divmod(remainder, 3600)
    return f"{days}d {hours}h {seconds // 60}m"


def monitoring_summary(config, reading):
    if config is not None and monitoring.fresh(reading):
        stamp = datetime.fromtimestamp(reading["sampled_at"], timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC")
        note = f"တိုင်းတာချိန် {stamp}"
        cpu = reading["cpu_percent"]
        network = reading["network"]
        services = reading["services"]
        service_states = {"up": "လုပ်ဆောင်နေသည်", "down": "ရပ်နေသည်"}
        extra = f"""<details><summary>ဆာဗာ အချက်အလက်များ</summary>
<dl><dt>လက်ခံ ကွန်ရက်နှုန်း</dt><dd>{rate(network["rx_bytes_per_sec"])}</dd>
<dt>ပို့ ကွန်ရက်နှုန်း</dt><dd>{rate(network["tx_bytes_per_sec"])}</dd>
<dt>ဆာဗာ လည်ပတ်ချိန်</dt><dd>{uptime(reading["uptime_seconds"])}</dd>
<dt>3x-UI service</dt><dd>{service_states.get(services["panel"], "မရရှိပါ")}</dd>
<dt>Xray service</dt><dd>{service_states.get(services["xray"], "မရရှိပါ")}</dd></dl></details>"""
        memory, disk = reading["memory"], reading["disk"]
    else:
        note = "Monitoring agent မသတ်မှတ်ရသေးပါ။" if config is None else "လတ်တလော တိုင်းတာချက် မရရှိပါ။"
        cpu = memory = disk = None
        extra = ""
    return f"""<dl class="metrics">
<div><dt>CPU အသုံးပြုမှု</dt><dd>{f"{cpu:.1f}%" if cpu is not None else "မရရှိပါ"}</dd></div>
<div><dt>RAM သုံး / စုစုပေါင်း</dt><dd>{sizes(memory)}</dd></div>
<div><dt>Disk သုံး / စုစုပေါင်း</dt><dd>{sizes(disk)}</dd></div></dl>
<p class="lede">{note}</p>{extra}"""
