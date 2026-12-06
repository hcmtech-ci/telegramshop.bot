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


def describe_inbounds(inbounds, online, password):
    rosters = [client_roster(row) for row in inbounds]
    unknown_roster = any(roster is None for roster in rosters)
    memberships = Counter(email for roster in rosters if roster is not None for email in roster)
    now_ms = int(time() * 1000)
    overview = []
    for row, roster in zip(inbounds, rosters):
        current = None
        if online is not None and roster is not None:
            matches = online.intersection(roster)
            if not matches or (not unknown_roster and all(memberships[email] == 1 for email in matches)):
                current = len(matches)
        overview.append({
            "id": row.get("id") if type(row.get("id")) is int else None,
            "name": safe_label(row.get("remark"), password),
            "protocol": safe_label(row.get("protocol"), password),
            "active": active_count(row, roster, now_ms),
            "online": current,
        })
    return overview


async def live_overview(row, semaphore):
    async def fetch():
        async with semaphore:
            cipher = credential_cipher()
            password = decrypt_password(cipher, row)
            async with panel_client(row["base_url"], row["username"], password) as api:
                inbounds = await read_inbounds(api)
                try:
                    online = await asyncio.wait_for(api.online_clients(), timeout=3)
                except (XUIError, asyncio.TimeoutError):
                    online = None
                return "Connected", describe_inbounds(inbounds, online, password)

    try:
        return await asyncio.wait_for(fetch(), timeout=15)
    except PanelInputError as error:
        return str(error), None
    except asyncio.TimeoutError:
        return "Connection check timed out", None
    except (XUIError, OSError):
        return "Connection check failed", None
