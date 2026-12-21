"""Catalog reads and transactional checkout against the existing shop database."""

from contextlib import closing
from datetime import datetime, timezone
from decimal import Decimal, DecimalException, ROUND_HALF_UP
import hashlib
import json

from app.database.connection import connect


MAX_SQLITE_INTEGER = 2**63 - 1
CATALOG_PAGE_SIZE = 8

# The table and column names come only from these server-defined queries.
PLAN_FIELDS = "id, name, quota_gb, validity_days, price_mmk, device_limit"
PAYMENT_FIELDS = "id, name, account_number, instructions, qr_png"


def migrate_customer_shop(db):
    changes = {
        "orders": {
            "plan_id": "INTEGER",
            "quota_gb": "TEXT",
            "validity_days": "INTEGER",
            "price_mmk": "INTEGER",
            "device_limit": "INTEGER",
            "checkout_token": "TEXT",
        },
        "topups": {
            "payment_account_id": "INTEGER",
            "payment_account_name": "TEXT",
            "payment_account_number": "TEXT",
            "checkout_token": "TEXT",
        },
    }
    # Serialize schema inspection and ALTERs across simultaneous bot startups.
    with db:
        db.execute("BEGIN IMMEDIATE")
        for table, fields in changes.items():
            existing = {row["name"] for row in db.execute(f"PRAGMA table_info({table})")}
            for field, definition in fields.items():
                if field not in existing:
                    db.execute(f"ALTER TABLE {table} ADD COLUMN {field} {definition}")
            db.execute(f"CREATE UNIQUE INDEX IF NOT EXISTS idx_{table}_checkout_token "
                       f"ON {table}(checkout_token) WHERE checkout_token IS NOT NULL")


def catalog_page(kind, offset):
    if kind == "buy":
        query = f"SELECT {PLAN_FIELDS} FROM shop_plans"
    else:
        query = "SELECT id, name FROM kbzpay_accounts"
    with closing(connect()) as db:
        return db.execute(query + " WHERE active = 1 ORDER BY id LIMIT ? OFFSET ?",
                          (CATALOG_PAGE_SIZE + 1, offset)).fetchall()


def active_plan(db, plan_id):
    return db.execute(f"SELECT {PLAN_FIELDS} FROM shop_plans WHERE id = ? AND active = 1",
                      (plan_id,)).fetchone()


def plan_quote(plan_id):
    with closing(connect()) as db:
        row = active_plan(db, plan_id)
        return dict(row) if row else None


def active_payment(db, account_id):
    return db.execute(f"SELECT {PAYMENT_FIELDS} FROM kbzpay_accounts WHERE id = ? AND active = 1",
                      (account_id,)).fetchone()


def payment_quote(account_id):
    with closing(connect()) as db:
        return active_payment(db, account_id)


def payment_revision(account):
    fields = [account[field] for field in ("id", "name", "account_number", "instructions")]
    qr_digest = hashlib.sha256(account["qr_png"] or b"").hexdigest()
    return hashlib.sha256(json.dumps([*fields, qr_digest]).encode("utf-8")).hexdigest()


def quota_bytes(quota_gb):
    # 3x-UI calls the API field totalGB, but expects bytes in binary GB units.
    try:
        quota = Decimal(quota_gb)
        if not quota.is_finite() or not 0 < quota <= Decimal(MAX_SQLITE_INTEGER) / (1024**3):
            raise ValueError("Quota is outside the supported range.")
        size = int((quota * (1024**3)).to_integral_value(rounding=ROUND_HALF_UP))
    except (DecimalException, TypeError) as error:
        raise ValueError("Invalid plan quota.") from error
    if not 0 < size <= MAX_SQLITE_INTEGER:
        raise ValueError("Quota is outside the supported range.")
    return size


def validate_validity(days):
    max_days = datetime.max.toordinal() - datetime.now(timezone.utc).toordinal()
    if not 0 < days <= max_days:
        raise ValueError("Validity exceeds the supported calendar range.")
    return days


def create_order(user_id, quote, token, admin_free, timestamp):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        if db.execute("SELECT 1 FROM orders WHERE checkout_token = ?", (token,)).fetchone():
            return "duplicate", None
        plan = active_plan(db, quote["id"])
        if plan is None or dict(plan) != quote:
            return "changed", None
        quota_bytes(plan["quota_gb"])
        validate_validity(plan["validity_days"])
        amount = 0 if admin_free else plan["price_mmk"]
        if amount:
            debit = db.execute("UPDATE users SET balance = balance - ? WHERE id = ? AND balance >= ?",
                               (amount, user_id, amount))
            if debit.rowcount != 1:
                return "insufficient", None
        order = db.execute("""
            INSERT INTO orders (user_id, plan, months, devices, amount, status, created,
                                plan_id, quota_gb, validity_days, price_mmk, device_limit, checkout_token)
            VALUES (?, ?, 0, ?, ?, 'awaiting_admin', ?, ?, ?, ?, ?, ?, ?)
        """, (user_id, plan["name"], plan["device_limit"], amount, timestamp, plan["id"], plan["quota_gb"],
              plan["validity_days"], plan["price_mmk"], plan["device_limit"], token))
        if amount:
            db.execute("INSERT INTO ledger (user_id, delta, note, created) VALUES (?, ?, ?, ?)",
                       (user_id, -amount, f"Order #{order.lastrowid} reserved", timestamp))
        return "created", order.lastrowid


def create_topup(user_id, account_id, revision, token, amount, proof_file, timestamp):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        if db.execute("SELECT 1 FROM topups WHERE checkout_token = ?", (token,)).fetchone():
            return "duplicate", None, None
        account = active_payment(db, account_id)
        if account is None or payment_revision(account) != revision:
            return "changed", None, None
        topup = db.execute("""
            INSERT INTO topups (user_id, amount, proof_file, created, payment_account_id,
                                payment_account_name, payment_account_number, checkout_token)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?)
        """, (user_id, amount, proof_file, timestamp, account_id, account["name"], account["account_number"], token))
        return "created", topup.lastrowid, account


def resolve_topup(topup_id, approved, admin_id, timestamp):
    with closing(connect()) as db, db:
        # The conditional write claims the pending top-up before any wallet mutation.
        claimed = db.execute("UPDATE topups SET status = ? WHERE id = ? AND status = 'pending'",
                             ("approved" if approved else "rejected", topup_id))
        if claimed.rowcount != 1:
            return None
        topup = db.execute("SELECT user_id, amount FROM topups WHERE id = ?", (topup_id,)).fetchone()
        if approved:
            amount = topup["amount"]
            credit = db.execute("UPDATE users SET balance = balance + ? WHERE id = ? AND balance <= ?",
                                (amount, topup["user_id"], MAX_SQLITE_INTEGER - amount))
            if credit.rowcount != 1:
                raise ValueError("Cannot credit the wallet. The top-up is still pending.")
            db.execute("INSERT INTO ledger (user_id, delta, note, admin_id, created) VALUES (?, ?, ?, ?, ?)",
                       (topup["user_id"], amount, f"Topup #{topup_id}", admin_id, timestamp))
        return topup
