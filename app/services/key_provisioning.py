"""Shared 3x-UI provisioning and key delivery for the bot and Admin Web App."""

import asyncio
from datetime import datetime, timezone

from app.database.provisioning import reserve_client
from app.integrations.xui.client import XUIError
from app.services.message_templates import detailed_message, message
from app.services.renewals import data_display


class InboundUnavailable(XUIError):
    pass


async def provision(api, panel, inbound_id, user_id, plan, months, devices, ref, *,
                    is_free=False, duration_days=None, quota_bytes=None, manual_name=None,
                    before_write=None, reconcile_only=False, manual_free=False):
    inbounds = await api.inbounds()
    if any(not isinstance(item, dict) for item in inbounds):
        raise XUIError("Invalid inbound data.")
    matches = [item for item in inbounds if str(item.get("id")) == str(inbound_id)]
    if len(matches) != 1 or (manual_name is not None and matches[0].get("enable") is not True):
        raise InboundUnavailable("The requested inbound is unavailable.")
    inbound = matches[0]
    tag = f"ORDER-{ref}" if quota_bytes is not None else f"{plan.upper()}-{ref}"
    legacy = None
    if manual_name is None:
        old_email, old_id = api.legacy_client_identity(inbound_id, user_id, tag)
        if any(row.get("email") == old_email and row.get("subId") == old_id.hex[:16]
               for row in api.inbound_clients(inbound)):
            legacy = (old_email, str(old_id))
    namespace = "manual" if manual_name is not None else ("free" if is_free else "order")
    occupied = {row["email"] for item in inbounds for row in api.inbound_clients(item)
                if isinstance(row.get("email"), str)}
    email, client_uuid = await asyncio.to_thread(
        reserve_client, int(panel["id"]), inbound_id, user_id, f"{namespace}.{ref}", occupied, legacy, manual_name)
    if manual_name is not None and any(
        item is not inbound and any(str(row.get("email") or "").casefold() == email.casefold()
                                    for row in api.inbound_clients(item))
        for item in inbounds
    ):
        raise XUIError("The assigned client is attached to a different inbound.")
    result = await api.add_client(inbound, user_id, months or 0, devices, tag,
                                  duration_days=duration_days, quota_bytes=quota_bytes,
                                  email=email, client_uuid=client_uuid, before_write=before_write,
                                  reconcile_only=reconcile_only)
    expiry_text = datetime.fromtimestamp(result["expiry_ms"] / 1000, timezone.utc).strftime("%Y-%m-%d %H:%M")
    result.update(expiry_text=expiry_text, panel_name=panel["name"], plan=plan, months=months,
                  days=duration_days, devices=devices, is_free=is_free or manual_free)
    return result


async def send_key(bot, user_id, name, info, quota_bytes):
    term = (message("duration_days", days=info["days"]) if info.get("days") else
            message("duration_months", months=info["months"]))
    details = {
        "customer_name": name, "panel_name": info.get("panel_name"),
        "data_quota": data_display(quota_bytes) if quota_bytes is not None else "အကန့်အသတ်မရှိ",
        "expiry_date": f'{info["expiry_text"]} UTC', "term": term, "devices": info.get("devices"),
        "inbound": info.get("inbound"), "subscription_link": info["subscription_url"],
    }
    key = "free_key_delivery" if info.get("is_free") else "key_delivery"
    await bot.send_message(user_id, detailed_message(key, details, html=True, plan_name=info["plan"].upper()),
                           parse_mode="HTML")
