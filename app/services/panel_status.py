"""Web-only panel validation, encrypted credentials and live inbound counts."""

import asyncio
from collections import Counter
import ipaddress
import os
import re
from time import time
from urllib.parse import urlsplit

from aiohttp.resolver import ThreadedResolver
from cryptography.fernet import Fernet, InvalidToken

from app.integrations.xui.client import XUIError, XUIPanel, _dict


class PanelInputError(ValueError):
    pass


def host_value(value):
    if not value or "%" in value or len(value) > 253:
        raise PanelInputError("Enter a valid DNS name or IP address.")
    address_text = value[1:-1] if value.startswith("[") and value.endswith("]") else value
    try:
        return ipaddress.ip_address(address_text)
    except ValueError:
        if re.fullmatch(r"[0-9.]+", value):
            raise PanelInputError("Enter a valid DNS name or IP address.") from None
        try:
            labels = value.rstrip(".").encode("idna").decode("ascii").split(".")
        except UnicodeError:
            raise PanelInputError("Enter a valid DNS name or IP address.") from None
        if not all(re.fullmatch(r"[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?", label)
                   for label in labels):
            raise PanelInputError("Enter a valid DNS name or IP address.") from None
        return None


def management_address_allowed(address):
    if isinstance(address, ipaddress.IPv6Address) and address.ipv4_mapped:
        address = address.ipv4_mapped
    return not (address.is_loopback or address.is_link_local or address.is_multicast
                or address.is_unspecified or address.is_reserved)


def management_url(value):
    try:
        parsed = urlsplit(value)
        if (not value.startswith("https://") or not parsed.hostname or parsed.username is not None
                or "?" in value or "#" in value or "\\" in value
                or any(ch.isspace() or ord(ch) < 32 for ch in value)
                or parsed.port == 0):
            raise ValueError
        address = host_value(parsed.hostname)
    except ValueError:
        raise PanelInputError("Enter an HTTPS management URL without credentials, query or fragment.") from None
    if parsed.hostname.removesuffix(".").lower().split(".")[-1] == "localhost" or (
        address is not None and not management_address_allowed(address)
    ):
        raise PanelInputError("The management URL must use a reachable panel address.")
    return value.rstrip("/")


class PanelResolver(ThreadedResolver):
    async def resolve(self, *args, **kwargs):
        records = await super().resolve(*args, **kwargs)
        if not records or any(not management_address_allowed(ipaddress.ip_address(row["host"].split("%")[0]))
                              for row in records):
            raise OSError("Panel hostname resolved to an unsupported address.")
        return records


def credential_cipher():
    try:
        return Fernet(os.environ.get("FERNET_KEY", "").strip().encode("utf-8"))
    except ValueError:
        raise PanelInputError("Configure the same valid FERNET_KEY used by the bot.") from None


def decrypt_password(cipher, row):
    try:
        return cipher.decrypt((row["password_enc"] or "").encode("utf-8")).decode("utf-8")
    except (InvalidToken, ValueError):
        raise PanelInputError("The stored panel password could not be decrypted.") from None


def panel_client(url, username, password):
    return XUIPanel(management_url(url), username, password, strict=True, resolver=PanelResolver())


async def read_inbounds(api):
    inbounds = await api.inbounds()
    if any(not isinstance(item, dict) for item in inbounds):
        raise XUIError("Invalid inbound list.")
    return inbounds


async def probe(url, username, password):
    async with panel_client(url, username, password) as api:
        return len(await read_inbounds(api))


def client_roster(inbound):
    settings = _dict(inbound.get("settings"))
    clients = settings.get("clients") if isinstance(settings, dict) else None
    if not isinstance(clients, list):
        return None
    roster = {}
    for client in clients:
        email = client.get("email") if isinstance(client, dict) else None
        if not isinstance(email, str) or not email.strip():
            return None
        identity = email.strip().casefold()
        if identity in roster:
            return None
        roster[identity] = client
    return roster


def is_active(client, stats, now_ms):
    enabled = client.get("enable")
    if enabled is False or stats.get("enable") is False:
        return False
    if enabled is not True:
        return None
    expiry = client.get("expiryTime", stats.get("expiryTime"))
    if type(expiry) is not int:
        return None
    if 0 < expiry <= now_ms:
        return False
    quota = client.get("totalGB", stats.get("total"))
    if type(quota) is not int or quota < 0:
        return None
    if quota == 0:
        return True
    upload, download = stats.get("up"), stats.get("down")
    if any(type(value) is not int or value < 0 for value in (upload, download)):
        return None
    return upload + download < quota


def active_count(inbound, roster, now_ms):
    if inbound.get("enable") is False or roster == {}:
        return 0
    if inbound.get("enable") is not True or roster is None:
        return None
    stats = inbound.get("clientStats")
    by_identity = {}
    if isinstance(stats, list):
        for item in stats:
            if isinstance(item, dict) and isinstance(item.get("email"), str):
                by_identity[item["email"].strip().casefold()] = item
    states = [is_active(client, by_identity.get(email, {}), now_ms) for email, client in roster.items()]
    return None if None in states else sum(states)


def safe_label(value, password):
    if not isinstance(value, str):
        return ""
    return value.replace(password, "[redacted]") if password else value


def inbound_node(row):
    guid = row.get("originNodeGuid")
    if isinstance(guid, str) and guid:
        return guid
    node = row.get("nodeId")
    return f"node:{node}" if type(node) is int else None


def online_counts(inbounds, rosters, online, by_node, activity):
    # One online identity can belong to several inbounds. Keep all plausible
    # rows as candidates, even when a row lacks enough evidence to show a count.
    pending = []
    memberships = Counter()
    unknown_rosters = Counter()
    for row, roster in zip(inbounds, rosters):
        node = inbound_node(row)
        scoped = node is not None and by_node is not None and node in by_node
        identities = by_node[node] if scoped else online
        tags = activity.get(node) if activity is not None else None
        tag = row.get("tag")
        has_tag = isinstance(tag, str) and bool(tag)
        confirmed_idle = tags is not None and (
            not tags or (has_tag and "\0" not in tags and tag not in tags)
        )
        scope = node if scoped else None
        countable = (scoped or by_node is None) and (
            tags is None or (has_tag and tag in tags)
        )
        if confirmed_idle or (identities is not None and not identities):
            pending.append((scope, set(), True))
        elif roster is None or identities is None:
            pending.append((scope, None, False))
            unknown_rosters[scope] += 1
        else:
            matches = identities.intersection(client["email"] for client in roster.values())
            pending.append((scope, matches, countable))
            memberships.update((scope, email) for email in matches)

    totals = Counter()
    for (_, email), count in memberships.items():
        totals[email] += count
    unknown_total = sum(unknown_rosters.values())
    counts = []
    for scope, matches, countable in pending:
        if matches is None or (matches and not countable):
            counts.append(None)
        elif not matches:
            counts.append(0)
        else:
            unknown = unknown_total if scope is None else unknown_rosters[scope] + unknown_rosters[None]
            ambiguous = any(
                (totals[email] if scope is None else memberships[scope, email] + memberships[None, email]) != 1
                for email in matches
            )
            counts.append(None if unknown or ambiguous else len(matches))
    return counts


def describe_inbounds(inbounds, online, password, by_node=None, activity=None):
    rosters = [client_roster(row) for row in inbounds]
    now_ms = int(time() * 1000)
    overview = []
    counts = online_counts(inbounds, rosters, online, by_node, activity)
    for row, roster, current in zip(inbounds, rosters, counts):
        overview.append({
            "id": row.get("id") if type(row.get("id")) is int else None,
            "name": safe_label(row.get("remark"), password),
            "protocol": safe_label(row.get("protocol"), password),
            "active": active_count(row, roster, now_ms),
            "online": current,
        })
    return overview


async def live_overview(row, semaphore):
    async def read_online(request):
        try:
            return await asyncio.wait_for(request(), timeout=3)
        except (XUIError, asyncio.TimeoutError):
            return None

    async def fetch():
        async with semaphore:
            cipher = credential_cipher()
            password = decrypt_password(cipher, row)
            async with panel_client(row["base_url"], row["username"], password) as api:
                inbounds = await read_inbounds(api)
                online, by_node, activity = await asyncio.gather(
                    read_online(api.online_clients),
                    read_online(api.online_clients_by_node),
                    read_online(api.active_inbound_tags_by_node),
                )
                total = len(online) if online is not None else None
                return "Connected", describe_inbounds(inbounds, online, password, by_node, activity), total

    try:
        return await asyncio.wait_for(fetch(), timeout=15)
    except PanelInputError as error:
        return str(error), None, None
    except asyncio.TimeoutError:
        return "Connection check timed out", None, None
    except (XUIError, OSError):
        return "Connection check failed", None, None
