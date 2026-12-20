"""Owner-only validation and staging for an offline restore."""

import asyncio
from html import escape
import sqlite3

from aiohttp import web

from app.admin_forms import active_actor, csrf_input, read_simple_form, verify_csrf
from app.admin_layout import page
from app.database.backup_runtime import PENDING_RESTORE, BackupError, backup_directory, local_lock, write_encrypted
from app.services.backup_archive import ARCHIVE_LIMIT, backup_cipher, validate_recovery, validated_snapshots


routes = web.RouteTableDef()
RESTORE_UPLOAD = web.AppKey("restore_upload", asyncio.Lock)


def require_owner(account):
    if account["role"] != "owner":
        raise web.HTTPForbidden()


def restore_page(request, pending, status=200, message=""):
    notice = f'<p class="notice{" error" if status >= 400 else ""}">{escape(message)}</p>' if message else ""
    token = csrf_input(request)
    if pending:
        content = f"""
<p>Backup ဖိုင် အဆင်သင့်ဖြစ်ပါပြီ။ Bot နှင့် Web App ကို ရပ်ပြီး server မှာ
<code>python -m scripts.restore_backup</code> run ပါ။ ပြန်ယူရန် key ကို ထပ်ထည့်ပါ။</p>
<form action="/restore/discard" method="post">{token}<button>ပြင်ဆင်ထားသည့် backup ဖယ်ရန်</button></form>"""
    else:
        content = f"""
<p>ဒေတာ ပြန်ယူရန် ကုဒ်ဖြင့် ကာကွယ်ထားသော backup ဖိုင်ကို တင်ပြီး စစ်ဆေးပါ။</p>
<form class="fields" action="/restore" method="post" enctype="multipart/form-data">
{token}
<label>ပြန်ယူရန် key <input type="password" name="recovery_key" autocomplete="off" maxlength="64" required></label>
<label>ကုဒ်ဖြင့် ကာကွယ်ထားသော backup <input type="file" name="archive" accept=".enc" required></label>
<div><button class="primary">စစ်ဆေးပြီး ပြန်ယူရန် ပြင်ဆင်မည်</button></div>
</form>"""
    return page("ဒေတာ ပြန်ယူရန်", notice + f'<section class="card">{content}</section>', status)


@routes.get("/restore")
async def restore_form(request):
    require_owner(request["account"])
    try:
        pending = (backup_directory() / PENDING_RESTORE).exists()
    except (BackupError, OSError):
        return page("ဒေတာ ပြန်ယူရန်", "<p>သီးသန့် backup ဖိုင်တွဲကို အသုံးပြု၍ မရပါ။</p>", 503)
    return restore_page(request, pending)


async def limited_part(part, maximum):
    data = bytearray()
    while chunk := await part.read_chunk(65536):
        if len(data) + len(chunk) > maximum:
            raise web.HTTPRequestEntityTooLarge(max_size=maximum, actual_size=len(data) + len(chunk))
        data.extend(chunk)
    return bytes(data)


async def named_part(reader, name):
    part = await reader.next()
    if getattr(part, "name", None) != name:
        raise web.HTTPBadRequest(text="Invalid restore upload.")
    return part


def validate_upload(content, cipher):
    with validated_snapshots(content, cipher) as snapshots:
        validate_recovery(snapshots)


def stage(content):
    directory = backup_directory()
    with local_lock(directory / ".restore-stage.sqlite3", exclusive=True):
        path = directory / PENDING_RESTORE
        if path.exists():
            raise BackupError("Discard the existing staged archive before staging another one.")
        write_encrypted(path, content)


@routes.post("/restore")
async def upload(request):
    require_owner(request["account"])
    if request.content_type != "multipart/form-data":
        raise web.HTTPUnsupportedMediaType()
    if request.content_length is not None and request.content_length > ARCHIVE_LIMIT + 8192:
        raise web.HTTPRequestEntityTooLarge(max_size=ARCHIVE_LIMIT + 8192, actual_size=request.content_length)
    lock = request.app[RESTORE_UPLOAD]
    if lock.locked():
        raise web.HTTPTooManyRequests(text="Another restore upload is in progress.")
    async with lock:
        try:
            reader = await request.multipart()
            csrf = await limited_part(await named_part(reader, "csrf"), 64)
            verify_csrf(request, {"csrf": csrf.decode("ascii")})
            key = await limited_part(await named_part(reader, "recovery_key"), 64)
            cipher = backup_cipher(key.decode("ascii"))
            content = await limited_part(await named_part(reader, "archive"), ARCHIVE_LIMIT)
            if await reader.next() is not None:
                raise web.HTTPBadRequest(text="Unexpected restore fields.")
            await asyncio.to_thread(validate_upload, content, cipher)
            require_owner(await active_actor(request))
            await asyncio.to_thread(stage, content)
        except BackupError as error:
            try:
                pending = (backup_directory() / PENDING_RESTORE).exists()
            except (BackupError, OSError):
                pending = False
            return restore_page(request, pending, status=400, message=str(error))
        except (OSError, sqlite3.Error):
            return page("ဒေတာ ပြန်ယူရန်", "<p>Could not read or stage the restore archive.</p>", 503)
        except (UnicodeError, ValueError, AssertionError):
            raise web.HTTPBadRequest(text="Invalid restore upload or recovery key.") from None
    raise web.HTTPSeeOther("/restore")


@routes.post("/restore/discard")
async def discard(request):
    require_owner(request["account"])
    form = await read_simple_form(request)
    verify_csrf(request, form)
    require_owner(await active_actor(request))
    try:
        directory = backup_directory()
        with local_lock(directory / ".restore-stage.sqlite3", exclusive=True):
            (directory / PENDING_RESTORE).unlink(missing_ok=True)
    except (BackupError, OSError, sqlite3.Error):
        raise web.HTTPConflict(text="The staged restore is currently in use.") from None
    raise web.HTTPSeeOther("/restore")
