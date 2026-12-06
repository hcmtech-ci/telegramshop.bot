"""Validate Telegram Mini App launch data before using any identity fields."""

import hmac
import json
import re
from time import time
from urllib.parse import parse_qsl


MAX_AGE_SECONDS = 600


def telegram_customer(init_data, bot_token):
    if not bot_token or not init_data or len(init_data) > 8192:
        raise ValueError("Missing Mini App credentials.")
    fields = parse_qsl(init_data, strict_parsing=True, keep_blank_values=True, errors="strict", max_num_fields=24)
    values = dict(fields)
    if len(fields) != len(values) or any(not re.fullmatch(r"[a-z_][a-z0-9_]*", key)
                                         or "\n" in value or "\r" in value for key, value in fields):
        raise ValueError("Malformed Mini App credentials.")
    provided = values.pop("hash", "")
    if not re.fullmatch(r"[a-f0-9]{64}", provided):
        raise ValueError("Invalid Mini App signature.")
    check = "\n".join(f"{key}={value}" for key, value in sorted(values.items())).encode()
    secret = hmac.digest(b"WebAppData", bot_token.encode(), "sha256")
    if not hmac.compare_digest(hmac.digest(secret, check, "sha256").hex(), provided):
        raise ValueError("Invalid Mini App signature.")
    issued = values.get("auth_date", "")
    if not re.fullmatch(r"[0-9]{1,12}", issued) or not -30 <= time() - int(issued) <= MAX_AGE_SECONDS:
        raise ValueError("Expired Mini App credentials.")
    user = json.loads(values.get("user", "null"))
    user_id = user.get("id") if isinstance(user, dict) else None
    if type(user_id) is not int or not 0 < user_id < 2**52 or user.get("is_bot"):
        raise ValueError("Invalid Telegram customer.")
    return user
