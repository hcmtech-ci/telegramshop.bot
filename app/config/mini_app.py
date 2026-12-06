"""Customer Mini App settings, independent of admin sessions."""

from dataclasses import dataclass
import os
import re
from urllib.parse import urlsplit


@dataclass(frozen=True)
class MiniAppConfig:
    origin: str
    bot_username: str

    @property
    def host(self):
        return urlsplit(self.origin).netloc


def mini_app_config(admin_origin):
    origin = os.getenv("MINI_APP_ORIGIN", "").strip()
    username = os.getenv("MINI_APP_BOT_USERNAME", "").strip()
    if not origin and not username:
        return None
    parsed = urlsplit(origin)
    if (not re.fullmatch(r"https://[a-z0-9]+(?:[a-z0-9.-]*[a-z0-9])?", origin)
            or "." not in parsed.netloc or parsed.netloc == urlsplit(admin_origin).netloc
            or not re.fullmatch(r"[A-Za-z0-9_]{5,32}", username)):
        raise ValueError("Set MINI_APP_ORIGIN to a separate HTTPS hostname and MINI_APP_BOT_USERNAME to the bot username.")
    return MiniAppConfig(origin, username)
