"""Stored plain-text Telegram templates, safe substitution, and locked key details."""

from collections import Counter
from contextlib import closing
from datetime import datetime, timezone
from html import escape
import re
import sqlite3

from app.database.connection import connect
from app.services.template_defaults import DEFAULTS, HTML_HEADINGS, LIMITS


FIELD = re.compile(r"\{([a-z][a-z0-9_]*)\}")
NOT_AVAILABLE = "မရရှိပါ"
BUTTON_LIMIT = 128
FIELD_BUDGETS = {"account_number": 64, "account_name": 110, "amount": 56, "balance": 56,
                 "customer_id": 24, "order_id": 24, "topup_id": 24, "renewal_id": 24,
                 "account_id": 24, "key_id": 24, "panel_id": 24, "inbound_id": 24,
                 "admin_id": 24, "number": 24, "redeem_code": 48}
KEY_DETAILS = (
    ("customer_name", "👤 ဖောက်သည်"), ("panel_name", "📡 Panel"),
    ("data_quota", "📊 ဒေတာ"), ("expiry_date", "⏳ သက်တမ်းကုန်မည့်ရက်"),
    ("term", "📆 သက်တမ်း"), ("devices", "📱 Device ကန့်သတ်ချက်"),
    ("inbound", "📡 Inbound"), ("subscription_link", "🔗 Subscription link"),
)
RENEWAL_DETAILS = (
    ("customer_name", "👤 ဖောက်သည်"), ("panel_name", "📡 Panel"),
    ("data_quota", "📊 သက်တမ်းတိုးချိန် ကျန်ဒေတာ"), ("expiry_date", "📅 သက်တမ်းကုန်မည့်ရက်"),
    ("renewal_id", "🧾 တောင်းဆိုမှု"), ("key_reference", "🔑 မူလ Key"),
    ("plan_name", "📦 Plan"), ("amount", "💵 Wallet မှ နှုတ်ယူငွေ"),
)
LOCKED_DETAILS = {"key_delivery": KEY_DETAILS, "free_key_delivery": KEY_DETAILS, "renewal_receipt": RENEWAL_DETAILS}
SAMPLES = {
    "customer_name": "နမူနာဖောက်သည်", "customer_id": "10001", "username": "sample_customer",
    "balance": "၁၀,၀၀၀ ကျပ်", "order_id": "101", "topup_id": "201", "renewal_id": "301",
    "key_id": "401", "panel_id": "501", "account_id": "601", "key_reference": "Order #101",
    "panel_name": "နမူနာ Panel", "plan_name": "နမူနာ Plan", "quota": "10 GB", "data_quota": "10 GB",
    "days": "30", "hours": "36", "amount": "၅,၀၀၀ ကျပ်", "inbound": "နမူနာ Inbound",
    "devices": "2", "term": "30 ရက်", "subscription_link": "https://example.invalid/sub/sample",
    "expiry": "2030-01-02 12:00 UTC", "remaining": "6 GB", "expiry_date": "2030-01-02 12:00 UTC",
    "timestamp": "2030-01-01 12:00 UTC", "plans": "နမူနာ Plan • 10 GB • 30 ရက်",
    "plan": "နမူနာ Plan • 10 GB • 30 ရက်", "details": "နမူနာအချက်အလက်", "payment": "ပေးချေငွေ: ၅,၀၀၀ ကျပ်",
    "text": "နမူနာစာသား", "caption": "နမူနာပုံစာ", "error": "နမူနာအမှား",
    "account_name": "နမူနာငွေလက်ခံသူ", "account_number": "SAMPLE-ACCOUNT",
    "instructions": "ဤစာသားသည် နမူနာသာဖြစ်သည်။", "redeem_code": "SAMPLE-CODE",
    "status": "ဖွင့်", "action": "ထည့်", "icon": "✅", "delivered": "5", "failed": "1",
    "backup_kind": "နေ့စဉ်", "slot": "1", "capacity": "7",
    "service": "Xray", "metric": "CPU", "usage": "92.0", "threshold": "90",
    "count": "5", "limit": "10", "number": "1", "reference": "101", "months": "1",
    "admin_id": "10002", "inbound_id": "701", "port": "443", "protocol": "VLESS",
    "management_url": "https://panel.example.invalid", "client_app": "နမူနာ App",
    "owner": "နမူနာဖောက်သည်", "reason": "သက်တမ်းတိုးမှု", "duration": "၁၀",
}


class InvalidTemplate(ValueError):
    pass


def migrate_templates(db):
    db.executescript("""
        CREATE TABLE IF NOT EXISTS bot_message_templates (
            template_key TEXT PRIMARY KEY,
            body TEXT NOT NULL,
            revision INTEGER NOT NULL DEFAULT 0,
            updated_at TEXT
        );
        CREATE TABLE IF NOT EXISTS bot_template_audit (
            id INTEGER PRIMARY KEY,
            template_key TEXT NOT NULL REFERENCES bot_message_templates(template_key),
            actor_id INTEGER NOT NULL,
            actor_username TEXT NOT NULL,
            actor_role TEXT NOT NULL,
            changed_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS bot_template_audit_key ON bot_template_audit(template_key, id);
    """)
    with db:
        db.executemany("""
            INSERT INTO bot_message_templates (template_key, body) VALUES (?, ?)
            ON CONFLICT(template_key) DO NOTHING
        """, ((key, default) for key, (_, default) in DEFAULTS.items()))


def required_fields(key):
    return tuple(dict.fromkeys(FIELD.findall(DEFAULTS[key][1])))


def size(text):
    # Conservatively count astral characters as two units for Telegram limits.
    return len(text.encode("utf-16-le")) // 2


def truncate(text, units):
    if size(text) <= units:
        return text
    if units <= 0:
        return ""
    return text.encode("utf-16-le")[:max(0, units - 1) * 2].decode("utf-16-le", errors="ignore") + "…"


def delivery_limit(key):
    return BUTTON_LIMIT if key.startswith("button_") else LIMITS.get(key, 4096)


def validate(key, body):
    if not isinstance(body, str) or not body.strip() or len(body) > 4096 or "\x00" in body:
        raise InvalidTemplate("Enter a nonempty message within the Telegram delivery limit.")
    if key.startswith("button_") and body.splitlines() != [body]:
        raise InvalidTemplate("Enter a single-line keyboard label.")
    literal = FIELD.sub("", body)
    if "{" in literal or "}" in literal:
        raise InvalidTemplate("Use named placeholders like {customer_name}. Other brace syntax is unsupported.")
    fields = Counter(FIELD.findall(body))
    required = set(required_fields(key))
    if set(fields) - required:
        raise InvalidTemplate("Unknown placeholders: " + ", ".join(sorted(set(fields) - required)))
    if required - set(fields):
        raise InvalidTemplate("Missing required placeholders: " + ", ".join(sorted(required - set(fields))))
    budget = sum(FIELD_BUDGETS.get(name, 16) * count for name, count in fields.items())
    if size(literal) + budget > delivery_limit(key):
        raise InvalidTemplate("Shorten the message so its placeholders can fit in Telegram.")
    return fields


def fill(key, body, values):
    fields = validate(key, body)
    room = delivery_limit(key) - size(FIELD.sub("", body))
    replacements = {}
    normalized = {name: str(values[name]) if values.get(name) is not None else NOT_AVAILABLE for name in fields}
    if key.startswith("button_"):
        normalized = {name: " ".join(value.splitlines()) for name, value in normalized.items()}
    # Protect payment details and identifiers before making room for free text.
    other_fields = [name for name in fields if name not in FIELD_BUDGETS]
    for name in fields:
        if name not in FIELD_BUDGETS:
            continue
        shortened = truncate(normalized[name], FIELD_BUDGETS[name])
        replacements[name] = shortened
        room -= size(shortened) * fields[name]
    outstanding = sum(fields[name] for name in other_fields)
    for name in sorted(other_fields, key=lambda field: size(normalized[field])):
        shortened = truncate(normalized[name], room // outstanding)
        replacements[name] = shortened
        room -= size(shortened) * fields[name]
        outstanding -= fields[name]
    return FIELD.sub(lambda match: replacements[match[1]], body)


def template_bodies():
    with closing(connect()) as db:
        return dict(db.execute("SELECT template_key, body FROM bot_message_templates").fetchall())


def template_record(key):
    with closing(connect()) as db:
        saved = db.execute("SELECT body, revision FROM bot_message_templates WHERE template_key = ?",
                           (key,)).fetchone()
    return (saved["body"], saved["revision"]) if saved is not None else (DEFAULTS[key][1], 0)


def plain_message(key, **values):
    default = DEFAULTS[key][1]
    try:
        body, _ = template_record(key)
        return fill(key, body, values)
    except (sqlite3.Error, OSError, InvalidTemplate, UnicodeError):
        return fill(key, default, values)


def message(key, **values):
    text = plain_message(key, **values)
    if key not in HTML_HEADINGS:
        return text
    first, separator, rest = text.partition("\n")
    if key == "welcome" and first == DEFAULTS["welcome"][1].partition("\n")[0] and values.get("shop_name"):
        # Apply shop branding to the stock heading while leaving custom headings intact.
        first = f'💎 {values["shop_name"]}'
        rest = truncate(rest, delivery_limit(key) - size(first) - size(separator))
    return f"<b>{escape(first)}</b>{separator}{escape(rest)}" if first else escape(text)


def locked_block(key, values, html=False):
    lines = []
    for field, label in LOCKED_DETAILS[key]:
        value = str(values.get(field) or NOT_AVAILABLE)
        if field == "subscription_link":
            rendered = f"<code>{escape(value)}</code>" if html else value
            lines.append(f"{label}:\n{rendered}")
        else:
            value = truncate(value, 200)
            lines.append(f"{label}: {escape(value) if html else value}")
    return "\n".join(lines)


def detailed_message(key, details, html=False, **values):
    body = plain_message(key, **values)
    block = locked_block(key, details, html=html)
    room = max(0, 4096 - size(locked_block(key, details)) - 2)
    body = truncate(body, room)
    return (escape(body) if html else body) + "\n\n" + block if body else block


def preview(key, body):
    text = fill(key, body, {field: SAMPLES.get(field, "နမူနာတန်ဖိုး") for field in required_fields(key)})
    if key in LOCKED_DETAILS:
        block = locked_block(key, SAMPLES)
        text = truncate(text, 4096 - size(block) - 2)
        return f"{text}\n\n{block}"
    return text


def save_template(key, body, revision, actor):
    validate(key, body)
    # Validate rendering against synthetic values before any write.
    preview(key, body)
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute("SELECT body, revision FROM bot_message_templates WHERE template_key = ?",
                         (key,)).fetchone()
        if revision != (row["revision"] if row else 0):
            raise InvalidTemplate("This template changed while you were editing. Reload it and try again.")
        if row is not None and row["body"] == body:
            return
        stamp = datetime.now(timezone.utc).isoformat()
        db.execute("""
            INSERT INTO bot_message_templates (template_key, body, revision, updated_at) VALUES (?, ?, 1, ?)
            ON CONFLICT(template_key) DO UPDATE SET body = excluded.body,
                revision = bot_message_templates.revision + 1, updated_at = excluded.updated_at
        """, (key, body, stamp))
        db.execute("""
            INSERT INTO bot_template_audit (template_key, actor_id, actor_username, actor_role, changed_at)
            VALUES (?, ?, ?, ?, ?)
        """, (key, actor["id"], actor["username"], actor["role"], stamp))


def history(key):
    with closing(connect()) as db:
        return db.execute("""
            SELECT actor_username, actor_role, changed_at FROM bot_template_audit
            WHERE template_key = ? ORDER BY id DESC LIMIT 20
        """, (key,)).fetchall()
