"""Storage for web accounts and live Telegram administrator bindings."""

from contextlib import closing
import os
from pathlib import Path
import sqlite3

from app.config.database import DB_PATH, PROJECT_ROOT
from app.database.security_schema import migrate_security
from app.services.permissions import ACCOUNT_SECURITY


def separate_admin_path():
    path = Path(os.getenv("ADMIN_DB_PATH") or PROJECT_ROOT / "database" / "admin.sqlite3")
    path = path.expanduser().resolve()
    bot_path = Path(DB_PATH).resolve()
    if path == bot_path or (path.exists() and bot_path.exists() and path.samefile(bot_path)):
        raise RuntimeError("The web admin database must be separate from the bot database.")
    return path


def connect_admin():
    path = separate_admin_path()
    if path.suffix != ".sqlite3":
        raise RuntimeError("ADMIN_DB_PATH must use the .sqlite3 extension.")
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    try:
        fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    except FileExistsError:
        pass
    else:
        os.close(fd)
    connection = sqlite3.connect(path, timeout=10)
    connection.row_factory = sqlite3.Row
    connection.execute("PRAGMA foreign_keys = ON")
    return connection


def migrate_admin(connection):
    # SQLite requires a table rebuild to drop NOT NULL. Keep account IDs and
    # session rows intact, and create the same schema on new and upgraded VPSs.
    connection.execute("PRAGMA foreign_keys = OFF")
    try:
        with connection:
            connection.execute("BEGIN IMMEDIATE")
            telegram_column = next((row for row in connection.execute("PRAGMA table_info(admin_accounts)")
                                    if row["name"] == "telegram_id"), None)
            if telegram_column is None or telegram_column["notnull"]:
                connection.execute("""
        CREATE TABLE admin_accounts_linkable (
            id INTEGER PRIMARY KEY,
            username TEXT NOT NULL UNIQUE COLLATE NOCASE,
            password_hash TEXT NOT NULL,
            telegram_id INTEGER UNIQUE CHECK (telegram_id > 0),
            role TEXT NOT NULL CHECK (role IN ('owner', 'admin')),
            active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
            created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
            updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
            CHECK (role <> 'owner' OR telegram_id IS NOT NULL)
        )""")
                if telegram_column is not None:
                    connection.execute("""
                        INSERT INTO admin_accounts_linkable
                            (id, username, password_hash, telegram_id, role, active, created_at, updated_at)
                        SELECT id, username, password_hash, telegram_id, role, active, created_at, updated_at
                        FROM admin_accounts
                    """)
                    connection.execute("DROP TABLE admin_accounts")
                connection.execute("ALTER TABLE admin_accounts_linkable RENAME TO admin_accounts")
            connection.execute("""
        CREATE UNIQUE INDEX IF NOT EXISTS single_web_owner
            ON admin_accounts(role) WHERE role = 'owner'
            """)
            connection.execute("""
        CREATE TABLE IF NOT EXISTS admin_sessions (
            token_hash TEXT PRIMARY KEY,
            account_id INTEGER NOT NULL REFERENCES admin_accounts(id) ON DELETE CASCADE,
            expires_at INTEGER NOT NULL
        )
            """)
            connection.execute("CREATE INDEX IF NOT EXISTS admin_sessions_account ON admin_sessions(account_id)")
            migrate_security(connection)
            if connection.execute("PRAGMA foreign_key_check").fetchone():
                raise sqlite3.IntegrityError("Admin account migration would invalidate an existing session.")
    finally:
        connection.execute("PRAGMA foreign_keys = ON")


def read_admins(telegram_id=None):
    # The polling bot must never create a configuration database or grant
    # permissions from cached state if its read-only lookup fails.
    try:
        path = separate_admin_path()
        with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=1)) as connection:
            connection.row_factory = sqlite3.Row
            rows = connection.execute(f"""
                SELECT a.id, a.username, a.role, a.telegram_id, {ACCOUNT_SECURITY}
                FROM admin_accounts a
                WHERE a.active = 1 AND a.telegram_id IS NOT NULL
                    AND (? IS NULL OR a.telegram_id = ?)
                ORDER BY a.telegram_id
            """, (telegram_id, telegram_id)).fetchall()
            usable = [row for row in rows if not row["totp_required"] or row["has_totp"]]
            return usable if telegram_id is None else next(iter(usable), None)
    except (sqlite3.Error, OSError, RuntimeError):
        return [] if telegram_id is None else None


def telegram_admin(telegram_id):
    if type(telegram_id) is not int or not 0 < telegram_id < 2**63:
        return None
    return read_admins(telegram_id)


def telegram_admin_ids():
    return tuple(row["telegram_id"] for row in read_admins())
