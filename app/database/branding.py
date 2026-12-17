"""Display names stored in the shop settings table."""

from contextlib import closing
import sqlite3
import unicodedata

from app.database.connection import connect


DEFAULT_NAMES = {
    "shop_name": "HCM Manager",
    "admin_name": "HCM Manager",
    "mini_app_name": "HCM VPN Servise",
}
MAX_NAME_LENGTH = 80


def defaults(db):
    db.executemany(
        "INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO NOTHING",
        ((f"branding.{field}", value) for field, value in DEFAULT_NAMES.items()),
    )


def read_names():
    names = DEFAULT_NAMES.copy()
    with closing(connect()) as db:
        rows = db.execute("SELECT key, value FROM settings WHERE key IN (?, ?, ?)",
                          tuple(f"branding.{field}" for field in names))
        names.update((row["key"].removeprefix("branding."), row["value"]) for row in rows)
    return names


def display_names():
    try:
        return read_names()
    except (OSError, sqlite3.Error):
        # Login and public branding can render before the shop database is initialized.
        return DEFAULT_NAMES.copy()


def save_name(field, value):
    if field not in DEFAULT_NAMES:
        raise ValueError("Invalid branding field.")
    name = value.strip()
    if (not name or len(name) > MAX_NAME_LENGTH
            or any(unicodedata.category(char) in ("Cc", "Cs", "Zl", "Zp")
                   or unicodedata.bidirectional(char) in ("LRE", "RLE", "LRO", "RLO", "PDF", "LRI", "RLI", "FSI", "PDI")
                   for char in value)):
        raise ValueError("Enter a single-line display name of 1–80 characters.")
    with closing(connect()) as db, db:
        db.execute("""
            INSERT INTO settings (key, value) VALUES (?, ?)
            ON CONFLICT(key) DO UPDATE SET value = excluded.value
        """, (f"branding.{field}", name))
