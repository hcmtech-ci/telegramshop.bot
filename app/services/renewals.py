"""Renew an existing client with frozen limits and a recoverable wallet reservation."""

import asyncio
from contextlib import asynccontextmanager
from datetime import datetime, timezone
import hashlib
import json
import time

import aiohttp

from app.database import renewals as store
from app.database.customer_shop import MAX_SQLITE_INTEGER
from app.integrations.xui.client import RenewalWriteUnsupported, XUIError, XUIPanel
from app.services.message_templates import detailed_message
from app.services.panel_status import PanelInputError, PanelResolver, credential_cipher, decrypt_password, management_url


DAY_MS = 86_400_000
MAX_EXPIRY = 253402300799000
POLICIES = ("add", "replace")
REMOTE_ERRORS = (XUIError, PanelInputError, OSError, asyncio.TimeoutError)
READ_ERRORS = (*REMOTE_ERRORS, store.RenewalError)


def now_ms():
    return time.time_ns() // 1_000_000


def remaining(snapshot):
    if snapshot["quota"] == 0:
        return None
    return max(0, snapshot["quota"] - snapshot["up"] - snapshot["down"])


def calculate(row, snapshot, data_policy, time_policy, current_time):
    if data_policy not in POLICIES or time_policy not in POLICIES:
        raise store.RenewalError("Choose both a data policy and a time policy.")
    available = remaining(snapshot)
    if data_policy == "add" and available is None:
        raise store.RenewalError("An unlimited key has no finite remainder. Choose Replace remaining data.")
    added = available if data_policy == "add" else 0
    used = snapshot["up"] + snapshot["down"]
    quota = used + row["purchased_bytes"] + added
    start = max(snapshot["expiry"], current_time) if time_policy == "add" else current_time
    expiry = start + row["duration_days"] * DAY_MS
    if quota <= used or quota > MAX_SQLITE_INTEGER or not current_time < expiry <= MAX_EXPIRY:
        raise store.RenewalError("The resulting limits are outside the supported range.")
    return {"quota": quota, "expiry": expiry}


def baseline(snapshot):
    return {field: snapshot[field] for field in (
        "quota", "expiry", "inbound_quota", "inbound_expiry", "identity", "endpoint",
        "enabled", "inbound_enabled",
    )}


def counters_preserved(snapshot, before):
    lifetime = before.get("all_time")
    observed = snapshot.get("all_time")
    return (snapshot["up"] >= before["up"] and snapshot["down"] >= before["down"]
            and (lifetime is None or observed is not None and observed >= lifetime))


def same_client(snapshot, before):
    return all(snapshot[field] == before[field] for field in (
        "identity", "endpoint", "enabled", "inbound_enabled",
    ))


def has_limits(snapshot, target):
    return (snapshot["quota"] == snapshot["inbound_quota"] == target["quota"]
            and snapshot["expiry"] == snapshot["inbound_expiry"] == target["expiry"])


@asynccontextmanager
async def remote(row):
    _, saved, panel = await asyncio.to_thread(store.target_config, row)
    endpoint = management_url(panel["base_url"])
    digest = hashlib.sha256(endpoint.encode("utf-8")).hexdigest()
    password = decrypt_password(credential_cipher(), panel)
    async with XUIPanel(endpoint, panel["username"], password, strict=True,
                        resolver=PanelResolver(), timeout=aiohttp.ClientTimeout(total=7)) as api:
        yield api, saved, digest


async def read_state(api, row, saved, endpoint):
    state = await api.renewal_state(row["inbound_id"], saved)
    state[0]["endpoint"] = endpoint
    return state


async def preview(row, data_policy, time_policy):
    async with remote(row) as (api, saved, endpoint):
        current, *_ = await read_state(api, row, saved, endpoint)
    if not has_limits(current, current) or current["enabled"] != current["inbound_enabled"]:
        raise store.RenewalError("The panel and inbound disagree about the current limits.")
    return current, calculate(row, current, data_policy, time_policy, now_ms())


async def reverse(row, actor, reason, no_write_confirmed=False):
    if await asyncio.to_thread(store.refund, row["id"], actor, actor["telegram_id"], reason, no_write_confirmed):
        return "refunded"
    return await recovery(row, actor, reason)


async def recovery(row, actor, reason):
    await asyncio.to_thread(store.mark_recovery, row["id"], actor, reason)
    return "recovery"


async def apply_frozen(row, actor, api, saved, endpoint, state):
    before, target = json.loads(row["before_json"]), json.loads(row["target_json"])
    current = state[0]
    if (not same_client(current, before) or not counters_preserved(current, before)
            or current["enabled"] != current["inbound_enabled"]):
        return await reverse(row, actor, "The original client or its traffic counters changed.")
    if row["write_ack"] and has_limits(current, target):
        return await finish(row, actor, target)

    recoverable = (
        all(current[field] in (before[field], target["quota"]) for field in ("quota", "inbound_quota"))
        and all(current[field] in (before[field], target["expiry"]) for field in ("expiry", "inbound_expiry"))
    )
    if not recoverable or target["expiry"] <= now_ms() or target["quota"] <= current["up"] + current["down"]:
        return await reverse(row, actor, "The frozen limits are stale or the panel has unrelated changes.")

    await asyncio.to_thread(store.record_attempt, row["id"], actor)
    try:
        await api.set_renewal_limits(row["inbound_id"], row["client_email"], state,
                                     target["quota"], target["expiry"])
    except RenewalWriteUnsupported:
        # A first attempt to a missing/method-not-allowed route can be reversed only
        # after a fresh read confirms the original limits and original client.
        if row["attempts"] == 0:
            try:
                reread, *_ = await read_state(api, row, saved, endpoint)
                if baseline(reread) == baseline(before):
                    return await reverse(row, actor, "The update route was unavailable; original limits verified.",
                                         no_write_confirmed=True)
            except REMOTE_ERRORS:
                pass
        return await recovery(row, actor, "The panel update route is unavailable.")
    except REMOTE_ERRORS:
        return await recovery(row, actor, "The result of the panel update is unconfirmed.")

    await asyncio.to_thread(store.record_ack, row["id"], actor)
    try:
        verified, *_ = await read_state(api, row, saved, endpoint)
    except REMOTE_ERRORS:
        return await recovery(row, actor, "The panel acknowledged the update but read-back failed.")
    if not (same_client(verified, before) and counters_preserved(verified, before) and has_limits(verified, target)):
        return await recovery(row, actor, "Read-back did not verify the frozen limits and original client.")
    return await finish(row, actor, target)


async def finish(row, actor, target):
    try:
        if await asyncio.to_thread(store.complete, row["id"], actor, target):
            return "complete"
    except store.RenewalError:
        return await recovery(row, actor, "The local key record changed before completion.")
    return "already processed"


async def approve(row, expected, data_policy, time_policy, actor_loader):
    with store.key_operation(row["key_kind"], row["key_id"]):
        row = await asyncio.to_thread(store.renewal_row, row["id"])
        if row["status"] != "pending":
            return "already processed"
        async with remote(row) as (api, saved, endpoint):
            state = await read_state(api, row, saved, endpoint)
            current = state[0]
            if baseline(current) != baseline(expected) or not counters_preserved(current, expected):
                raise store.RenewalError("The client changed since preview. Review the new limits again.")
            if not has_limits(current, current) or current["enabled"] != current["inbound_enabled"]:
                raise store.RenewalError("The panel and inbound disagree about the current limits.")
            actor = await actor_loader()
            target = calculate(row, current, data_policy, time_policy, now_ms())
            await asyncio.to_thread(store.reserve, row, actor, actor["telegram_id"],
                                    data_policy, time_policy, current, target)
            reserved = await asyncio.to_thread(store.renewal_row, row["id"])
            return await apply_frozen(reserved, actor, api, saved, endpoint, state)


async def reconcile(row, actor_loader):
    with store.key_operation(row["key_kind"], row["key_id"]):
        row = await asyncio.to_thread(store.renewal_row, row["id"])
        if row["status"] not in ("reserved", "recovery"):
            return "already processed"
        actor = await actor_loader()
        try:
            async with remote(row) as (api, saved, endpoint):
                state = await read_state(api, row, saved, endpoint)
                actor = await actor_loader()
                return await apply_frozen(row, actor, api, saved, endpoint, state)
        except READ_ERRORS:
            actor = await actor_loader()
            return await reverse(row, actor, "The original panel client could not be read during reconciliation.")


def expiry_display(value):
    if value == 0:
        return "No expiry"
    if value < 0:
        return "Starts on first use"
    return datetime.fromtimestamp(value / 1000, timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC")


def data_display(value):
    if value is None:
        return "Unlimited"
    return f"{value / (1024**3):,.3f} GB ({value:,} bytes)"


def receipt_details(row):
    old, target = json.loads(row["before_json"]), json.loads(row["target_json"])
    key = ("Order" if row["key_kind"] == "o" else "Free key") + f" #{row['key_id']}"
    return {
        "customer_name": row["customer_name"], "panel_name": row["panel_name"],
        "expiry_date": expiry_display(target["expiry"]),
        "data_quota": data_display(target["quota"] - old["up"] - old["down"]),
        "renewal_id": row["id"], "key_reference": key, "plan_name": row["plan_name"],
        "amount": f'{row["price_mmk"]:,} MMK',
    }


async def send_receipts(bot):
    for row in await asyncio.to_thread(store.pending_receipts):
        await asyncio.to_thread(store.record_receipt_attempt, row["id"])
        details = receipt_details(row)
        try:
            await bot.send_message(row["user_id"], detailed_message("renewal_receipt", details))
        except Exception:
            continue
        await asyncio.to_thread(store.record_receipt, row["id"])
