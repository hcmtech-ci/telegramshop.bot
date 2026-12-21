#!/usr/bin/env python3
"""Run the bot, shop settings and web admin database initializers."""

from contextlib import closing

from app.database.admin_accounts import connect_admin, migrate_admin
from app.database.backup_runtime import live_data_lock
from app.legacy_bot import init_db


if __name__ == "__main__":
    with live_data_lock():
        with closing(connect_admin()) as connection:
            migrate_admin(connection)
        init_db()
    print("Database migration completed.")
