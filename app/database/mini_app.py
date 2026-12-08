"""Read-only customer projections for the Mini App."""

from contextlib import closing
from datetime import datetime, timezone
import hashlib
import json

from app.database.connection import connect
from app.database import customer_shop as shop, renewals
from app.services.renewals import expiry_display, receipt_details


PAGE = 8


def quote_revision(plan):
    return hashlib.sha256(json.dumps(dict(plan), sort_keys=True).encode()).hexdigest()


def submitted_order(user_id, token):
    with closing(connect()) as db:
        row = db.execute("SELECT id FROM orders WHERE user_id = ? AND checkout_token = ?", (user_id, token)).fetchone()
    return str(row["id"]) if row else None


def access_state(user_id, is_admin):
    with closing(connect()) as db:
        user = db.execute("SELECT name, balance, blocked_until FROM users WHERE id = ?", (user_id,)).fetchone()
        flag = db.execute("SELECT value FROM settings WHERE key = 'maintenance_mode'").fetchone()
    if not is_admin:
        if flag and flag["value"] == "1":
            return user, "maintenance"
        if user and user["blocked_until"]:
            try:
                until = datetime.fromisoformat(user["blocked_until"])
                if until.tzinfo and until > datetime.now(timezone.utc):
                    return user, "paused"
            except ValueError:
                pass
    return user, None


def keyed(row):
    # Keep SQLite IDs and wallet amounts exact in JavaScript.
    return {field: str(value) if value is not None and (field == "id" or field.endswith("_mmk"))
            else value for field, value in dict(row).items()}


def payment_page(offset):
    with closing(connect()) as db:
        return db.execute("""
            SELECT id, name, account_number, instructions, qr_png IS NOT NULL AS has_qr
            FROM kbzpay_accounts WHERE active = 1 ORDER BY id LIMIT ? OFFSET ?
        """, (PAGE + 1, offset)).fetchall()


def key_details(user_id, key, name):
    row = renewals.customer_key(user_id, key["kind"], key["id"])
    if row is None:
        return None
    with closing(connect()) as db:
        panel = db.execute("SELECT name FROM panels WHERE id = ?", (row["panel_id"],)).fetchone()
        latest = db.execute("""
            SELECT r.*, u.name AS customer_name, p.name AS panel_name
            FROM key_renewals AS r
            LEFT JOIN users AS u ON u.id = r.user_id
            LEFT JOIN panels AS p ON p.id = r.panel_id
            WHERE r.user_id = ? AND r.key_kind = ? AND r.key_id = ? AND r.status = 'complete'
            ORDER BY r.id DESC LIMIT 1
        """, (user_id, key["kind"], key["id"])).fetchone()
    receipt = None
    try:
        info = json.loads(row["client_info"])
        if not isinstance(info, dict):
            return None
        expiry = info.get("expiry_ms")
        expiry = expiry_display(expiry) if type(expiry) is int else info.get("expiry_text")
        quota = row["quota_gb"] if key["kind"] == "o" else None
    except (TypeError, ValueError, KeyError, OverflowError, OSError):
        return None
    if latest:
        receipt = stored_receipt(latest)
        expiry = receipt["expiry_date"] or expiry
    panel_name = receipt["panel_name"] if receipt else None
    return {
        **keyed(key), "customer_name": name, "panel_name": panel_name or info.get("panel_name") or (panel["name"] if panel else None),
        "data_quota": f"{quota} GB" if quota is not None else "အကန့်အသတ်မရှိ",
        "renewal_quota": receipt["data_quota"] if receipt else None, "expiry_date": expiry,
        "enabled": bool(row["key_enabled"]), "subscription": info.get("subscription_url"),
        "config_uri": info.get("uri"),
    }


def history(db, section, user_id, offset):
    if section == "orders":
        return db.execute("""
            SELECT id, plan, quota_gb, validity_days, months, devices, amount AS price_mmk, status, created,
                   deleted_at IS NOT NULL AS deleted FROM orders
            WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?
        """, (user_id, PAGE + 1, offset)).fetchall()
    return db.execute("""
        SELECT r.id, r.plan_name, r.price_mmk, r.status, r.created_at, r.key_kind, r.key_id,
               r.data_policy, r.time_policy, r.before_json, r.target_json,
               u.name AS customer_name, p.name AS panel_name
        FROM key_renewals AS r
        LEFT JOIN users AS u ON u.id = r.user_id
        LEFT JOIN panels AS p ON p.id = r.panel_id
        WHERE r.user_id = ? ORDER BY r.id DESC LIMIT ? OFFSET ?
    """, (user_id, PAGE + 1, offset)).fetchall()


def stored_receipt(row):
    try:
        return receipt_details(row)
    except (TypeError, ValueError, KeyError, OverflowError, OSError):
        return {"customer_name": row["customer_name"], "panel_name": row["panel_name"],
                "data_quota": None, "expiry_date": None}


def section_data(section, user_id, user_name, offset):
    if section == "plans":
        rows = shop.catalog_page("buy", offset)
        return [{**keyed(row), "revision": quote_revision(row)} for row in rows[:PAGE]], len(rows) > PAGE
    if section == "payments":
        rows = payment_page(offset)
        return [keyed(row) for row in rows[:PAGE]], len(rows) > PAGE
    if section == "keys":
        rows = renewals.customer_keys(user_id, offset)
        keys = (key_details(user_id, row, user_name) for row in rows[:PAGE])
        return [key for key in keys if key is not None], len(rows) > PAGE
    if section == "support":
        # Browser history includes delivered text/captions; chat remains the media surface.
        with closing(connect()) as db:
            rows = db.execute("""
                SELECT direction, kind, body, created_at FROM support_messages
                WHERE customer_id = ? AND delivery IN ('received', 'sent')
                ORDER BY id DESC LIMIT ? OFFSET ?
            """, (user_id, PAGE + 1, offset)).fetchall()
        return [dict(row) for row in rows[:PAGE]], len(rows) > PAGE
    with closing(connect()) as db:
        rows = history(db, section, user_id, offset)
    items = []
    for row in rows[:PAGE]:
        item = keyed(row)
        if section == "renewals":
            item.pop("before_json")
            item.pop("target_json")
            item["receipt"] = stored_receipt(row) if row["status"] == "complete" else None
            item["key_id"] = str(item["key_id"])
        items.append(item)
    return items, len(rows) > PAGE
