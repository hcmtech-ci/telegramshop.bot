"""Connections to the existing shop database."""

from pathlib import Path
import sqlite3

from app.config.database import DB_PATH


def connect():
    path = Path(DB_PATH).resolve()
    connection = sqlite3.connect(f"{path.as_uri()}?mode=rw", uri=True, timeout=30)
    connection.row_factory = sqlite3.Row
    connection.execute("PRAGMA foreign_keys = ON")
    return connection
