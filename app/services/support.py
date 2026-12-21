"""Shared Telegram reply formatting, delivery and private attachment retrieval."""

import asyncio
import re
from urllib.parse import quote

import aiohttp
from aiogram.exceptions import TelegramAPIError, TelegramBadRequest, TelegramForbiddenError, TelegramNotFound, TelegramRetryAfter

from app.database import support as store
from app.services.message_templates import plain_message


FILE_LIMIT = 20 * 1024 * 1024
FILE_PART = re.compile(r"[A-Za-z0-9_][A-Za-z0-9_.-]*")


class AttachmentUnavailable(ValueError):
    pass


def reply_limit():
    return 4096 - 2 - len(plain_message("support_reply_footer"))


def outgoing_text(text):
    footer = plain_message("support_reply_footer")
    limit = 4096 - 2 - len(footer)
    if not text.strip() or len(text) > limit:
        raise store.SupportConflict(f"Enter a reply of 1–{limit} characters.")
    return text + "\n\n" + footer


async def capture_message(message, kind):
    # A support reply always goes to the private customer chat, never a group.
    if message.chat.type != "private" or message.chat.id != message.from_user.id:
        return True
    attachment = None
    if kind == "photo":
        attachment = message.photo[-1]
    elif kind != "text":
        attachment = getattr(message, kind)
    return await asyncio.to_thread(
        store.record_incoming, message.from_user.id, message.message_id, store.timestamp(message.date),
        kind, (message.text if kind == "text" else message.caption) or "",
        attachment.file_id if attachment else None,
        getattr(attachment, "file_name", None), getattr(attachment, "file_size", None),
    )


async def deliver_reply(bot, row):
    # Telegram has no sendMessage idempotency key. Never automatically repeat
    # a request whose HTTP result is uncertain.
    try:
        message = await bot.send_message(row["customer_id"], row["body"])
    except (TelegramBadRequest, TelegramForbiddenError, TelegramNotFound, TelegramRetryAfter):
        await asyncio.to_thread(store.finish_reply, row, "failed")
        return "failed"
    except (TelegramAPIError, OSError, asyncio.TimeoutError):
        await asyncio.to_thread(store.finish_reply, row, "unconfirmed")
        return "unconfirmed"
    except asyncio.CancelledError:
        await asyncio.to_thread(store.finish_reply, row, "unconfirmed")
        raise
    await asyncio.to_thread(store.finish_reply, row, "sent", message.message_id or None, store.timestamp(message.date))
    return "sent"


async def fetch_attachment(bot, session, row):
    if row["kind"] not in store.MEDIA_TYPES or (row["file_size"] is not None and row["file_size"] > FILE_LIMIT):
        raise AttachmentUnavailable("This attachment is too large for the Telegram Bot API download.")
    try:
        file = await bot.get_file(row["telegram_file_id"])
        path = file.file_path or ""
        if (not path or len(path) > 512 or any(not FILE_PART.fullmatch(part) for part in path.split("/"))
                or (file.file_size is not None and file.file_size > FILE_LIMIT)):
            raise AttachmentUnavailable("Telegram did not provide an available attachment.")
        url = f"https://api.telegram.org/file/bot{bot.token}/{quote(path, safe='/')}"
        async with session.get(url, allow_redirects=False) as response:
            if response.status != 200:
                raise AttachmentUnavailable("Telegram did not provide an available attachment.")
            if response.content_length is not None and response.content_length > FILE_LIMIT:
                raise AttachmentUnavailable("This attachment exceeds the download limit.")
            data = bytearray()
            async for chunk in response.content.iter_chunked(64 * 1024):
                if len(data) + len(chunk) > FILE_LIMIT:
                    raise AttachmentUnavailable("This attachment exceeds the download limit.")
                data.extend(chunk)
            return bytes(data)
    except (TelegramAPIError, aiohttp.ClientError, OSError, asyncio.TimeoutError):
        # Neither exception text nor the Telegram file URL goes to a caller.
        raise AttachmentUnavailable("Telegram attachment unavailable.") from None
