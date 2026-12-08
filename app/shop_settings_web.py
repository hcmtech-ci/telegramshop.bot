"""Protected KBZPay and plan pages and form handlers."""

import asyncio
from decimal import Decimal
from html import escape
from io import BytesIO
import re
import sqlite3

from aiohttp import web
from PIL import Image

from app.admin_forms import active_actor, csrf_input, input_field, read_simple_form, text_value, verify_csrf
from app.admin_layout import edit_page, page, record_menu, remove_confirmation
from app.database import shop_settings as store
from app.database.customer_shop import validate_validity


routes = web.RouteTableDef()
QR_LIMIT = 1024 * 1024
SETTINGS = {
    "kbzpay": ("KBZPay ဆက်တင်များ", "kbzpay_accounts", "ငွေလက်ခံ အကောင့်"),
    "plans": ("ပလန် စီမံရန်", "shop_plans", "ပလန်"),
}


def textarea(row, key, label, limit, attributes=""):
    return (f'<label>{label}<textarea name="{key}" rows="3" maxlength="{limit}" {attributes}>'
            f'{escape(str(row.get(key, "")))}</textarea></label>')


def edit_form(request, kind, row):
    suffix = f'/{row["id"]}' if row.get("id") else ""
    label = "အကောင့်အမည်" if kind == "kbzpay" else "ပလန်အမည်"
    fields = input_field(row, "name", label, 'required maxlength="100"')
    if kind == "kbzpay":
        fields += input_field(row, "account_number", "ဖုန်း သို့မဟုတ် အကောင့်နံပါတ်",
                              'required type="tel" maxlength="40"')
        fields += textarea(row, "instructions", "ငွေပေးချေရန် လမ်းညွှန်ချက်", 1600, "required")
        fields += ('<label>QR ပုံ (ထည့်လိုပါက)<input type="file" name="qr" '
                   'accept="image/png,image/jpeg"></label>')
        if row.get("has_qr"):
            checked = " checked" if row.get("remove_qr") else ""
            fields += (f'<label class="check"><input type="checkbox" name="remove_qr" value="1"{checked}> '
                       'လက်ရှိ QR ပုံ ဖယ်ရန်</label>')
    else:
        fields += input_field(row, "quota_gb", "ဒေတာပမာဏ (GB)", 'required inputmode="decimal" maxlength="12"')
        fields += input_field(row, "validity_days", "သက်တမ်း (ရက်)", 'required inputmode="numeric" pattern="[0-9]+"')
        fields += input_field(row, "price_mmk", "ဈေးနှုန်း (MMK)", 'required inputmode="numeric" pattern="[0-9]+"')
        fields += input_field(row, "device_limit", "စက် အရေအတွက် ကန့်သတ်ချက်", 'required inputmode="numeric" pattern="[0-9]+"')
        fields += textarea(row, "description", "ဖော်ပြချက် (ထည့်လိုပါက)", 1000)
    encoding = ' enctype="multipart/form-data"' if kind == "kbzpay" else ""
    return f"""<form class="fields" method="post" action="/{kind}{suffix}"{encoding}>
{csrf_input(request)}{fields}
<div><button class="primary">{"ပြောင်းလဲမှု သိမ်းရန်" if suffix else "ထည့်ရန်"}</button></div></form>"""


def entry_card(request, kind, row):
    item_id = row["id"]
    status = "ဖွင့်ထားသည်" if row["active"] else "ပိတ်ထားသည်"
    action = "disable" if row["active"] else "enable"
    token = csrf_input(request)
    if kind == "kbzpay":
        qr = f'<a href="/kbzpay/{item_id}/qr">QR ပုံ ကြည့်ရန်</a>' if row.get("has_qr") else ""
        summary = f'<p>{escape(row["account_number"])}</p><p class="message-body record-description">{escape(row["instructions"])}</p>{qr}'
    else:
        summary = (f'<p>{row["price_mmk"]:,} MMK · {escape(str(row["quota_gb"]))} GB'
                   f' · {row["validity_days"]} ရက် · စက် {row["device_limit"]} လုံး</p>')
    toggle = (f'<form method="post" action="/{kind}/{item_id}/{action}">{token}'
              f'<button>{"ပိတ်ရန်" if row["active"] else "ဖွင့်ရန်"}</button></form>')
    menu = record_menu(toggle + remove_confirmation(
        f"/{kind}/{item_id}/remove", token, "ဤစာရင်းကို ဖယ်ရှားမည်။ အတည်ပြုပါ။"))
    return f"""<article class="card record-card"><h2>{escape(row["name"])}</h2>
<p><span class="chip{'' if row["active"] else ' off'}">{status}</span></p>{summary}
<div class="actions"><a class="control" href="/{kind}?edit={item_id}">ပြင်ရန်</a>{menu}</div></article>"""


def editor(request, kind, row, message="", status=200):
    item = SETTINGS[kind][2]
    action = "ပြင်ရန်" if row.get("id") else "ထည့်ရန်"
    return edit_page(f"{item} {action}", edit_form(request, kind, row), f"/{kind}", message, status)


@routes.get(r"/{kind:kbzpay|plans}")
async def index(request):
    kind = request.match_info["kind"]
    title, entity, item = SETTINGS[kind]
    selection = request.query.get("edit")
    if selection == "new":
        return editor(request, kind, {})
    rows = await asyncio.to_thread(store.entries, entity)
    if selection is not None:
        selected = next((row for row in rows if str(row["id"]) == selection), None)
        if selected is None:
            raise web.HTTPNotFound()
        return editor(request, kind, dict(selected))
    cards = "".join(entry_card(request, kind, dict(row)) for row in rows)
    return page(title, f"""<div class="actions record-bar">
<a class="control primary" href="/{kind}?edit=new">+ ထည့်ရန်</a></div>
<section class="grid record-grid">{cards or f"<p>{item} မထည့်ရသေးပါ။</p>"}</section>""")


async def bounded_field(part, limit):
    data = bytearray()
    while chunk := await part.read_chunk(8192):
        if len(data) + len(chunk) > limit:
            raise web.HTTPRequestEntityTooLarge(max_size=limit, actual_size=len(data) + len(chunk))
        data.extend(chunk)
    return bytes(data)


async def read_payment_form(request):
    if request.content_type != "multipart/form-data":
        raise web.HTTPUnsupportedMediaType()
    limits = {"csrf": 64, "name": 400, "account_number": 160, "instructions": 6400,
              "remove_qr": 1, "qr": QR_LIMIT}
    form = {}
    try:
        reader = await request.multipart()
        async for part in reader:
            if part.name not in limits or part.name in form:
                raise ValueError("Unexpected or duplicate form field.")
            data = await bounded_field(part, limits[part.name])
            form[part.name] = data if part.name == "qr" else data.decode("utf-8")
    except (AttributeError, AssertionError, ValueError) as error:
        raise web.HTTPBadRequest(text="Invalid payment form.") from error
    return form


def clean_qr(data):
    try:
        with Image.open(BytesIO(data), formats=("PNG", "JPEG")) as image:
            if max(image.size) > 1024 or getattr(image, "n_frames", 1) != 1:
                raise ValueError("Use a single image up to 1024 × 1024 pixels.")
            pixels = image.convert("RGBA")
            pixels.info.clear()
            output = BytesIO()
            pixels.save(output, format="PNG")
    except (OSError, Image.DecompressionBombError) as error:
        raise ValueError("Upload a valid PNG or JPEG QR image.") from error
    if output.tell() > QR_LIMIT:
        raise ValueError("Use a QR image that encodes to 1 MiB or less.")
    return output.getvalue()


def integer(form, key, minimum):
    value = form.get(key, "")
    if not re.fullmatch(r"[0-9]{1,12}", value) or int(value) < minimum:
        raise ValueError(f"Enter a whole number of at least {minimum} for {key.replace('_', ' ')}.")
    return int(value)


def payment_values(form):
    number = text_value(form, "account_number", 40, required=True)
    if not re.fullmatch(r"\+?[0-9][0-9 ()-]*", number):
        raise ValueError("Enter a valid phone or account number.")
    return (text_value(form, "name", 100, required=True), number,
            text_value(form, "instructions", 1600, required=True))


def plan_values(form):
    quota = form.get("quota_gb", "")
    if not re.fullmatch(r"[0-9]{1,8}(?:\.[0-9]{1,3})?", quota) or Decimal(quota) <= 0:
        raise ValueError("Enter a positive GB quota with up to three decimal places.")
    return (text_value(form, "name", 100, required=True), format(Decimal(quota).normalize(), "f"),
            validate_validity(integer(form, "validity_days", 1)), integer(form, "price_mmk", 0),
            integer(form, "device_limit", 1), text_value(form, "description", 1000))


def record_id(request):
    value = request.match_info.get("record_id")
    if value is None:
        return None
    record = int(value)
    if not 0 < record < 2**63:
        raise web.HTTPNotFound()
    return record


@routes.post(r"/{kind:kbzpay|plans}")
@routes.post(r"/{kind:kbzpay|plans}/{record_id:[0-9]{1,19}}")
async def save(request):
    kind = request.match_info["kind"]
    item_id = record_id(request)
    title, entity, _ = SETTINGS[kind]
    form = await (read_payment_form(request) if kind == "kbzpay" else read_simple_form(request))
    verify_csrf(request, form)
    try:
        qr, remove = None, False
        if kind == "kbzpay":
            values = payment_values(form)
            remove = form.get("remove_qr") == "1"
            if form.get("qr"):
                if remove:
                    raise ValueError("Choose either a replacement QR image or removal.")
                qr = await asyncio.to_thread(clean_qr, form["qr"])
        else:
            values = plan_values(form)
        actor = await active_actor(request)
        result = await asyncio.to_thread(store.save, entity, item_id, values, actor, qr, remove)
    except (ValueError, sqlite3.IntegrityError) as error:
        if isinstance(error, sqlite3.IntegrityError) and not str(error).startswith("CHECK constraint failed:"):
            raise
        submitted = {key: form.get(key, "") for key in store.COLUMNS[entity]}
        if item_id is not None:
            rows = await asyncio.to_thread(store.entries, entity)
            saved = next((row for row in rows if row["id"] == item_id), None)
            if saved is None:
                raise web.HTTPNotFound()
            submitted.update(dict(saved) | submitted)
        message = ("ပလန်၏ ဒေတာ၊ သက်တမ်း၊ ဈေးနှုန်းနှင့် စက်အရေအတွက်ကို စစ်ဆေးပါ။"
                   if isinstance(error, sqlite3.IntegrityError) else str(error))
        if kind == "kbzpay" and form.get("qr"):
            message += " QR ပုံကို ပြန်ရွေးပါ။"
        submitted["remove_qr"] = form.get("remove_qr") == "1"
        return editor(request, kind, submitted, message, 400)
    if not result:
        raise web.HTTPNotFound()
    raise web.HTTPSeeOther(f"/{kind}")


@routes.post(r"/{kind:kbzpay|plans}/{record_id:[0-9]{1,19}}/{action:enable|disable|remove}")
async def change(request):
    kind = request.match_info["kind"]
    _, entity, _ = SETTINGS[kind]
    form = await read_simple_form(request)
    verify_csrf(request, form)
    actor = await active_actor(request)
    if not await asyncio.to_thread(store.change, entity, record_id(request),
                                   request.match_info["action"], actor):
        raise web.HTTPNotFound()
    raise web.HTTPSeeOther(f"/{kind}")


@routes.get(r"/kbzpay/{record_id:[0-9]{1,19}}/qr")
async def qr_image(request):
    image = await asyncio.to_thread(store.payment_qr, record_id(request))
    if image is None:
        raise web.HTTPNotFound()
    return web.Response(body=image, content_type="image/png")
