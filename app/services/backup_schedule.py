"""Scheduled backup delivery and bounded local and Telegram retention."""

import asyncio
from contextlib import closing, suppress
from datetime import datetime, timezone
import logging
import os
import re
import sqlite3
import time

from aiogram import Bot
from aiogram.client.session.aiohttp import AiohttpSession
from aiogram.exceptions import TelegramBadRequest
from aiogram.types import FSInputFile, InputMediaDocument

from app.database.backup_runtime import BackupError, backup_directory, local_lock, private_connection, write_encrypted
from app.services.backup_archive import backup_cipher, create_archive, validated_snapshots
from app.services.message_templates import message as bot_message
from app.services.monitoring import owner_telegram_id


SCHEDULES = {"interval": (15 * 60, 3), "daily": (24 * 60 * 60, 7)}


def backup_kind_label(kind):
    return bot_message("backup_kind_daily" if kind == "daily" else "backup_kind_short")
ARCHIVE_NAME = re.compile(r"backup-(interval|daily)-[0-9]+\.backup\.enc")
log = logging.getLogger(__name__)


def initialize_catalog(db):
    db.execute("""
        CREATE TABLE IF NOT EXISTS deliveries (
            owner_id INTEGER NOT NULL,
            kind TEXT NOT NULL,
            slot INTEGER NOT NULL,
            message_id INTEGER NOT NULL,
            bucket INTEGER,
            filename TEXT,
            PRIMARY KEY (owner_id, kind, slot)
        )
    """)


def candidate(directory, filename, cipher, kind):
    path = directory / filename
    if path.exists():
        try:
            with validated_snapshots(path.read_bytes(), cipher):
                return path
        except BackupError:
            pass
    write_encrypted(path, create_archive(cipher, kind))
    return path


def prune_local(db, directory, kind, filename):
    known = {row[0] for row in db.execute("SELECT filename FROM deliveries WHERE filename IS NOT NULL")}
    for path in directory.glob(f"backup-{kind}-*.backup.enc"):
        if ARCHIVE_NAME.fullmatch(path.name) and path.name not in known and path.name != filename:
            path.unlink(missing_ok=True)


async def create_slot(bot, db, owner, kind, slot):
    if await asyncio.to_thread(owner_telegram_id) != owner:
        raise BackupError("The configured Owner changed before delivery.")
    # Persist a message ID before uploading any archive. Retried uploads always
    # target the same slot, even if Telegram accepted an earlier timed-out edit.
    message = await bot.send_message(owner, bot_message("backup_slot", backup_kind=backup_kind_label(kind), slot=slot + 1),
                                     protect_content=True)
    with db:
        db.execute("""
            INSERT INTO deliveries (owner_id, kind, slot, message_id) VALUES (?, ?, ?, ?)
            ON CONFLICT (owner_id, kind, slot) DO UPDATE SET message_id = excluded.message_id
        """, (owner, kind, slot, message.message_id))
    return message.message_id


async def edit_slot(bot, owner, message_id, path, caption):
    try:
        await bot.edit_message_media(
            chat_id=owner, message_id=message_id,
            media=InputMediaDocument(media=FSInputFile(path), caption=caption),
        )
    except TelegramBadRequest as error:
        detail = error.message.lower()
        if "message is not modified" in detail:
            return True
        if "message to edit not found" in detail:
            return False
        raise
    return True


async def deliver(bot, db, directory, owner, kind, bucket, capacity, cipher):
    rows = db.execute("""
        SELECT slot, message_id, bucket, filename FROM deliveries
        WHERE owner_id = ? AND kind = ? ORDER BY bucket, slot
    """, (owner, kind)).fetchall()
    if any(row[2] is not None and row[2] >= bucket for row in rows):
        prune_local(db, directory, kind, "")
        return

    filename = f"backup-{kind}-{bucket}.backup.enc"
    prune_local(db, directory, kind, filename)
    path = await asyncio.to_thread(candidate, directory, filename, cipher, kind)
    old = next((row for row in rows if row[2] is None), None)
    if old is None and len(rows) >= capacity:
        old = rows[0]
    if old is None:
        occupied = {row[0] for row in rows}
        slot = next(index for index in range(capacity) if index not in occupied)
        message_id = await create_slot(bot, db, owner, kind, slot)
    else:
        slot, message_id, _, _ = old

    if await asyncio.to_thread(owner_telegram_id) != owner:
        raise BackupError("The configured Owner changed before delivery.")
    date = datetime.fromtimestamp(bucket * SCHEDULES[kind][0], timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
    caption = bot_message("backup_caption", backup_kind=backup_kind_label(kind), timestamp=date, slot=slot + 1, capacity=capacity)
    if not await edit_slot(bot, owner, message_id, path, caption):
        # The Owner deleted the slot. Replace it only after Telegram confirms it no longer exists.
        message_id = await create_slot(bot, db, owner, kind, slot)
        if not await edit_slot(bot, owner, message_id, path, caption):
            raise BackupError("Telegram did not retain the replacement message.")

    with db:
        db.execute("UPDATE deliveries SET bucket = ?, filename = ? WHERE owner_id = ? AND kind = ? AND slot = ?",
                   (bucket, filename, owner, kind, slot))
    # Never prune an older file until the replacement passed validation and Telegram confirmed delivery.
    prune_local(db, directory, kind, filename)


async def notify_failures(bot, owner, pending, failures):
    for key in list(pending):
        recipient, kind = key
        if recipient != owner:
            continue
        now = time.monotonic()
        if now - failures.get(key, float("-inf")) < 15 * 60:
            continue
        try:
            if await asyncio.to_thread(owner_telegram_id) != owner:
                return
            await bot.send_message(owner, bot_message("backup_failed", backup_kind=backup_kind_label(kind)))
        except Exception:
            # Retry after Telegram recovers, even if the next backup succeeds.
            continue
        failures[key] = now
        pending.remove(key)


async def scheduler(bot, stop):
    failures = {}
    pending_failures = set()
    while not stop.is_set():
        owner = None
        try:
            owner = await asyncio.to_thread(owner_telegram_id)
            if owner is not None:
                directory = backup_directory()
                cipher = backup_cipher()
                # Only one web process can operate the Telegram slots at a time.
                with local_lock(directory / ".scheduler.sqlite3", exclusive=True), closing(
                    private_connection(directory / "delivery-state.sqlite3", timeout=5)
                ) as db:
                    db.execute("PRAGMA synchronous = FULL")
                    initialize_catalog(db)
                    for kind, (period, capacity) in SCHEDULES.items():
                        if stop.is_set():
                            break
                        try:
                            await deliver(bot, db, directory, owner, kind, int(time.time()) // period,
                                          capacity, cipher)
                        except Exception:
                            log.warning("The scheduled %s backup did not complete.", kind)
                            pending_failures.add((owner, kind))
        except (OSError, sqlite3.Error, BackupError):
            log.warning("Encrypted backups are not ready.")
            if owner is not None:
                pending_failures.add((owner, "scheduled"))
        if owner is not None:
            await notify_failures(bot, owner, pending_failures, failures)
        with suppress(asyncio.TimeoutError):
            await asyncio.wait_for(stop.wait(), timeout=60)


async def backup_context(app):
    token = os.getenv("BOT_TOKEN", "").strip()
    if (os.getenv("BACKUP_SCHEDULER_ENABLED", "1") != "1"
            or not os.getenv("BACKUP_ENCRYPTION_KEY", "").strip()
            or not re.fullmatch(r"[0-9]+:[A-Za-z0-9_-]+", token)):
        yield
        return

    stop = asyncio.Event()
    bot = Bot(token, session=AiohttpSession(timeout=75))
    try:
        task = asyncio.create_task(scheduler(bot, stop), name="encrypted-backup-scheduler")
        try:
            yield
        finally:
            stop.set()
            # Finish any ongoing SQLite snapshot/delivery before releasing the app's data lock.
            await task
    finally:
        await bot.session.close()
