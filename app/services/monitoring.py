"""Server-side monitoring fetch, freshness validation, and Owner alerts."""

import asyncio
from contextlib import closing, suppress
import json
import logging
import math
import os
import re
import sqlite3
import time
from urllib.parse import urlsplit

import aiohttp
from aiohttp import web
from cryptography.fernet import InvalidToken

from app.database import monitoring as store
from app.database.admin_accounts import connect_admin
from app.integrations.xui.client import XUIError
from app.services.message_templates import message
from app.services.panel_status import (PanelInputError, PanelResolver, credential_cipher,
                                       decrypt_password, management_url, probe)


MONITOR_SESSION = web.AppKey("monitor_session", aiohttp.ClientSession)
MONITOR_SLOTS = web.AppKey("monitor_slots", asyncio.Semaphore)
TOKEN_PATTERN = re.compile(r"[A-Za-z0-9_-]{43}")
MAX_AGE_SECONDS = 25
MAX_PACKET = 4096
log = logging.getLogger(__name__)


def endpoint_url(value):
    endpoint = management_url(value)
    if urlsplit(endpoint).path != "/metrics" or endpoint != value:
        raise PanelInputError("Enter the HTTPS agent endpoint ending in /metrics.")
    return endpoint


def fresh(reading):
    return reading is not None and -5 <= time.time() - reading["sampled_at"] <= MAX_AGE_SECONDS


def number(value, upper):
    if type(value) in (int, float) and 0 <= value <= upper and math.isfinite(value):
        return value
    return None


def byte_totals(value):
    if not isinstance(value, dict):
        return None
    total = number(value.get("total"), 2**63 - 1)
    used = number(value.get("used"), 2**63 - 1)
    return {"used": used, "total": total} if total and used is not None and used <= total else None


def normalize(raw):
    if not isinstance(raw, dict):
        return None
    stamp = raw.get("sampled_at")
    now = int(time.time())
    if type(stamp) is not int or not now - MAX_AGE_SECONDS <= stamp <= now + 5:
        return None
    network = raw.get("network")
    services = raw.get("services")
    return {
        "sampled_at": stamp,
        "cpu_percent": number(raw.get("cpu_percent"), 100),
        "memory": byte_totals(raw.get("memory")),
        "disk": byte_totals(raw.get("disk")),
        "network": {
            key: number(network.get(key), 2**63 - 1) if isinstance(network, dict) else None
            for key in ("rx_bytes_per_sec", "tx_bytes_per_sec")
        },
        "uptime_seconds": number(raw.get("uptime_seconds"), 2**53 - 1),
        "services": {
            key: services[key] if isinstance(services, dict) and services.get(key) in ("up", "down") else None
            for key in ("panel", "xray")
        },
    }


async def fetch_metrics(app, config):
    if config is None:
        return None

    async def fetch():
        url = endpoint_url(config["endpoint"])
        token = credential_cipher().decrypt(config["token_enc"].encode("ascii")).decode("ascii")
        if not TOKEN_PATTERN.fullmatch(token):
            return None
        async with app[MONITOR_SLOTS], app[MONITOR_SESSION].get(
            url, headers={"Authorization": f"Bearer {token}"}, allow_redirects=False,
        ) as response:
            if response.status != 200 or response.content_type != "application/json":
                return None
            data = bytearray()
            async for chunk in response.content.iter_chunked(1024):
                data.extend(chunk)
                if len(data) > MAX_PACKET:
                    return None
            return normalize(json.loads(data))

    try:
        return await asyncio.wait_for(fetch(), timeout=5)
    except (aiohttp.ClientError, asyncio.TimeoutError, InvalidToken, ValueError, OSError, RecursionError):
        return None


def owner_telegram_id():
    with closing(connect_admin()) as db:
        row = db.execute("SELECT telegram_id FROM admin_accounts WHERE role = 'owner' AND active = 1").fetchone()
        return row["telegram_id"] if row else None


async def panel_reachable(app, config):
    async def check():
        async with app[MONITOR_SLOTS]:
            cipher = credential_cipher()
            await probe(config["base_url"], config["username"], decrypt_password(cipher, config))

    try:
        await asyncio.wait_for(check(), timeout=10)
        return True
    except (PanelInputError, XUIError, OSError, asyncio.TimeoutError):
        return False


def triggered_events(config, reading, reachable):
    events = {}
    if not reachable:
        events["panel-unreachable"] = message("monitoring_panel_unreachable")
    if not fresh(reading):
        events["metrics-unavailable"] = message("monitoring_metrics_unavailable")
        return events
    services = reading["services"]
    for key, name in (("panel", "3x-UI"), ("xray", "Xray")):
        if services[key] == "down":
            events[f"{key}-service-down"] = message("monitoring_service_down",
                                                   service=message("monitoring_service_label", service=name))
    for label, key, limit in (("CPU", "cpu_percent", "cpu_limit"),
                              ("RAM", "memory", "memory_limit"), ("Disk", "disk", "disk_limit")):
        used = reading[key]
        if isinstance(used, dict):
            used = used["used"] / used["total"] * 100
        if used is not None and used >= config[limit]:
            metric = message("monitoring_metric_disk") if label == "Disk" else label
            events[key] = message("monitoring_threshold", metric=metric, usage=f"{used:.1f}", threshold=config[limit])
    return events


async def send_owner_alert(app, owner_id, config, lines, bot_token):
    # Do not log Telegram request failures: its API URL contains the bot token.
    try:
        async with app[MONITOR_SESSION].post(
            f"https://api.telegram.org/bot{bot_token}/sendMessage",
            json={"chat_id": owner_id,
                  "text": message("monitoring_alert", panel_name=config["name"],
                                  panel_id=config["panel_id"], details="\n".join(lines))},
            allow_redirects=False,
        ) as response:
            if response.status != 200:
                log.warning("Could not deliver an Owner monitoring alert.")
    except (aiohttp.ClientError, asyncio.TimeoutError, OSError):
        log.warning("Could not deliver an Owner monitoring alert.")


async def check_alerts(app):
    while True:
        try:
            targets = await asyncio.to_thread(store.alert_targets)
            bot_token = os.getenv("BOT_TOKEN", "").strip()
            owner = (await asyncio.to_thread(owner_telegram_id)
                     if targets and re.fullmatch(r"[0-9]+:[A-Za-z0-9_-]+", bot_token) else None)
            if owner is not None:
                # Bound concurrency without treating checks waiting in a large queue as outages.
                for start in range(0, len(targets), 4):
                    await asyncio.gather(*(evaluate_alerts(app, row, owner, bot_token)
                                           for row in targets[start:start + 4]))
        except sqlite3.Error:
            log.warning("Host monitoring database unavailable. Check the shop database and migration.")
        await asyncio.sleep(60)


async def evaluate_alerts(app, config, owner_id, bot_token):
    reading, reachable = await asyncio.gather(fetch_metrics(app, config), panel_reachable(app, config))
    events = triggered_events(config, reading, reachable)
    if events:
        reserved = await asyncio.to_thread(store.reserve_alerts, config, events, int(time.time()))
        if reserved and await asyncio.to_thread(owner_telegram_id) == owner_id:
            await send_owner_alert(app, owner_id, config, [events[key] for key in reserved], bot_token)


async def monitoring_context(app):
    connector = aiohttp.TCPConnector(resolver=PanelResolver(), limit=12)
    async with aiohttp.ClientSession(
        connector=connector, timeout=aiohttp.ClientTimeout(total=4), trust_env=False,
        auto_decompress=False, cookie_jar=aiohttp.DummyCookieJar(), headers={"Accept-Encoding": "identity"},
    ) as session:
        app[MONITOR_SESSION] = session
        app[MONITOR_SLOTS] = asyncio.Semaphore(8)
        task = asyncio.create_task(check_alerts(app), name="owner-host-monitoring-alerts")
        try:
            yield
        finally:
            task.cancel()
            with suppress(asyncio.CancelledError):
                await task
