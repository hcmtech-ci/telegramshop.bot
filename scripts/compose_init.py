"""Initialize the Compose databases once the runtime services are stopped."""

from contextlib import closing
import os
import re

from cryptography.fernet import Fernet

from app.admin_web import create_app
from app.database.admin_accounts import connect_admin, migrate_admin
from app.database.backup_runtime import live_data_lock
from app.legacy_bot import init_db
from app.services import admin_auth


def main():
    try:
        if not re.fullmatch(r"[0-9]+:[A-Za-z0-9_-]{20,100}", os.getenv("BOT_TOKEN", "")):
            raise ValueError("Set BOT_TOKEN in .env.compose.")
        for name in ("FERNET_KEY", "BACKUP_ENCRYPTION_KEY"):
            try:
                Fernet(os.getenv(name, "").encode("ascii"))
            except (UnicodeError, ValueError):
                raise ValueError(f"Set a valid {name} in .env.compose.") from None
        create_app(os.getenv("ADMIN_WEB_ORIGIN", ""))
        with live_data_lock(exclusive=True):
            with closing(connect_admin()) as db:
                migrate_admin(db)
            admin_auth.initialize()
            init_db()
    except ValueError as error:
        raise SystemExit(str(error)) from None
    print("Compose database and Owner initialization complete.")


if __name__ == "__main__":
    main()
