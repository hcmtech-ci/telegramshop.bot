"""Shared shop database location, independent of Telegram bot credentials."""

import os
from pathlib import Path

from dotenv import load_dotenv


PROJECT_ROOT = Path(__file__).resolve().parents[2]
load_dotenv(PROJECT_ROOT / ".env")
DB_PATH = os.getenv("DB_PATH", str(PROJECT_ROOT / "database" / "shop.sqlite3"))
