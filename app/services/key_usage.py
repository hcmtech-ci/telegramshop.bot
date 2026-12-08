"""Read live limits for a key only after verifying numeric Telegram ownership."""

import asyncio
from datetime import datetime, timezone
import math

import aiohttp

from app.database import panels, renewals as store
from app.services import renewals
from app.services.panel_status import PanelResolver, credential_cipher, decrypt_password, management_url
from app.integrations.xui.client import XUIPanel


def key_target(user_id, kind, key_id):
    row = store.customer_key(user_id, kind, key_id)
    if row is None:
        return None
    return row, store.client_info(row), panels.panel_row(row["panel_id"])


def gb(amount):
    if amount == 0:
        return "0 GB"
    value = amount / (1024**3)
    return "<0.01 GB" if value < .01 else f"{value:,.2f} GB"


def usage_values(state, now):
    quota, expiry = state["quota"], state["expiry"]
    if quota != state["inbound_quota"] or expiry != state["inbound_expiry"]:
        return None
    if expiry > 0:
        ends = datetime.fromtimestamp(expiry / 1000, timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
        days = max(0, math.ceil((expiry - now) / renewals.DAY_MS))
        expiry_state = "expired" if expiry <= now else "dated"
    else:
        ends, days = None, None
        expiry_state = "unlimited" if expiry == 0 else "first_use"
    return {"quota": gb(quota) if quota else None,
            "remaining": gb(renewals.remaining(state)) if quota else None,
            "days": days, "expiry": ends, "expiry_state": expiry_state}


USAGE_ERRORS = (*renewals.READ_ERRORS, ValueError, OverflowError)


async def current(user_id, kind, key_id):
    async def fetch():
        target = await asyncio.to_thread(key_target, user_id, kind, key_id)
        if target is None:
            return None
        row, saved, panel = target
        if panel is None:
            return None
        password = decrypt_password(credential_cipher(), panel)
        async with XUIPanel(management_url(panel["base_url"]), panel["username"], password, strict=True,
                            resolver=PanelResolver(), timeout=aiohttp.ClientTimeout(total=5)) as api:
            snapshot, *_ = await api.renewal_state(row["inbound_id"], saved)
        return usage_values(snapshot, renewals.now_ms())

    try:
        return await asyncio.wait_for(fetch(), timeout=7)
    except USAGE_ERRORS:
        return None
