"""Renewal requests, durable wallet reservations, and local completion."""

from contextlib import closing, contextmanager
from datetime import datetime, timedelta, timezone
import hashlib
import json
from pathlib import Path

from app.config.database import DB_PATH
from app.database.backup_runtime import BackupError, local_lock
from app.database.connection import connect
from app.database.customer_shop import MAX_SQLITE_INTEGER, active_plan, quota_bytes, validate_validity


TABLES = {"o": "orders", "f": "free_keys"}
PAGE_SIZE = 8


class RenewalError(ValueError):
    pass


def timestamp():
    return datetime.now(timezone.utc).isoformat()


def migrate_renewals(db):
    db.executescript("""
        BEGIN;
        CREATE TABLE IF NOT EXISTS key_renewals (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            key_kind TEXT NOT NULL CHECK (key_kind IN ('o', 'f')),
            key_id INTEGER NOT NULL,
            user_id INTEGER NOT NULL,
            panel_id INTEGER NOT NULL,
            inbound_id INTEGER NOT NULL,
            client_email TEXT NOT NULL,
            plan_id INTEGER NOT NULL,
            plan_name TEXT NOT NULL,
            purchased_bytes INTEGER NOT NULL CHECK (purchased_bytes > 0),
            duration_days INTEGER NOT NULL CHECK (duration_days > 0),
            price_mmk INTEGER NOT NULL CHECK (price_mmk >= 0),
            status TEXT NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'reserved', 'recovery', 'complete', 'refunded', 'declined')),
            data_policy TEXT CHECK (data_policy IN ('add', 'replace')),
            time_policy TEXT CHECK (time_policy IN ('add', 'replace')),
            before_json TEXT,
            target_json TEXT,
            approved_by INTEGER,
            attempts INTEGER NOT NULL DEFAULT 0,
            write_ack INTEGER NOT NULL DEFAULT 0 CHECK (write_ack IN (0, 1)),
            created_at TEXT NOT NULL,
            approved_at TEXT,
            completed_at TEXT,
            resolved_at TEXT,
            receipt_attempt_at TEXT,
            receipt_sent_at TEXT
        );
        CREATE UNIQUE INDEX IF NOT EXISTS open_key_renewal
            ON key_renewals(key_kind, key_id) WHERE status IN ('pending', 'reserved', 'recovery');
        CREATE UNIQUE INDEX IF NOT EXISTS open_client_renewal
            ON key_renewals(panel_id, client_email COLLATE NOCASE) WHERE status IN ('pending', 'reserved', 'recovery');
        CREATE TABLE IF NOT EXISTS key_renewal_events (
            id INTEGER PRIMARY KEY,
            renewal_id INTEGER NOT NULL REFERENCES key_renewals(id),
            action TEXT NOT NULL,
            actor_account_id INTEGER,
            actor_username TEXT,
            actor_role TEXT,
            detail TEXT,
            created_at TEXT NOT NULL
        );
        COMMIT;
    """)


def customer_keys(user_id, offset):
    with closing(connect()) as db:
        return db.execute("""
            SELECT 'o' AS kind, id, plan FROM orders
            WHERE user_id = ? AND status = 'completed' AND deleted_at IS NULL
              AND client_info IS NOT NULL AND panel_id IS NOT NULL AND inbound_id IS NOT NULL
            UNION ALL
            SELECT 'f' AS kind, id, plan FROM free_keys
            WHERE user_id = ? AND deleted_at IS NULL AND client_info IS NOT NULL
              AND panel_id IS NOT NULL AND inbound_id IS NOT NULL
            ORDER BY kind DESC, id DESC LIMIT ? OFFSET ?
        """, (user_id, user_id, PAGE_SIZE + 1, offset)).fetchall()


def key_row(db, kind, key_id, user_id):
    table = TABLES[kind]
    paid_clause = "AND status = 'completed'" if kind == "o" else ""
    return db.execute(f"""
        SELECT * FROM {table}
        WHERE id = ? AND user_id = ? AND deleted_at IS NULL AND client_info IS NOT NULL
          AND panel_id IS NOT NULL AND inbound_id IS NOT NULL {paid_clause}
    """, (key_id, user_id)).fetchone()


def customer_key(user_id, kind, key_id):
    with closing(connect()) as db:
        return key_row(db, kind, key_id, user_id)


def client_info(key):
    try:
        data = json.loads(key["client_info"])
    except (TypeError, ValueError):
        raise RenewalError("The original key identity could not be verified.") from None
    if not isinstance(data, dict) or not all(isinstance(data.get(field), str) and data[field]
                                              for field in ("email", "sub_id")):
        raise RenewalError("The original key identity could not be verified.")
    return data


def event(db, renewal_id, action, actor=None, detail=None):
    identity = (actor["id"], actor["username"], actor["role"]) if actor is not None else (None, None, None)
    db.execute("""
        INSERT INTO key_renewal_events
            (renewal_id, action, actor_account_id, actor_username, actor_role, detail, created_at)
        VALUES (?, ?, ?, ?, ?, ?, ?)
    """, (renewal_id, action, *identity, detail, timestamp()))


def request_renewal(user_id, kind, key_id, quote):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        key = key_row(db, kind, key_id, user_id)
        if key is None:
            raise RenewalError("The key is no longer available.")
        info = client_info(key)
        plan = active_plan(db, quote["id"])
        if plan is None or dict(plan) != quote:
            raise RenewalError("The plan changed. Choose the plan again.")
        existing = db.execute("""
            SELECT id, user_id FROM key_renewals
            WHERE status IN ('pending', 'reserved', 'recovery')
              AND ((key_kind = ? AND key_id = ?) OR (panel_id = ? AND client_email = ? COLLATE NOCASE))
        """, (kind, key_id, key["panel_id"], info["email"])).fetchone()
        if existing is not None:
            if existing["user_id"] != user_id:
                raise RenewalError("An existing renewal must finish before another request.")
            return existing["id"], False
        result = db.execute("""
            INSERT INTO key_renewals
                (key_kind, key_id, user_id, panel_id, inbound_id, client_email, plan_id,
                 plan_name, purchased_bytes, duration_days, price_mmk, created_at)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        """, (kind, key_id, user_id, key["panel_id"], key["inbound_id"], info["email"], plan["id"],
              plan["name"], quota_bytes(plan["quota_gb"]), validate_validity(plan["validity_days"]),
              plan["price_mmk"], timestamp()))
        event(db, result.lastrowid, "requested")
        return result.lastrowid, True


def renewal_row(renewal_id):
    with closing(connect()) as db:
        return db.execute("SELECT * FROM key_renewals WHERE id = ?", (renewal_id,)).fetchone()


def renewal_page(offset):
    with closing(connect()) as db:
        return db.execute("""
            SELECT id, key_kind, key_id, plan_name, status, created_at FROM key_renewals
            ORDER BY CASE status WHEN 'recovery' THEN 0 WHEN 'reserved' THEN 1 WHEN 'pending' THEN 2 ELSE 3 END,
                     id DESC LIMIT 31 OFFSET ?
        """, (offset,)).fetchall()


def events(renewal_id):
    with closing(connect()) as db:
        return db.execute("""
            SELECT action, actor_account_id, actor_username, actor_role, detail, created_at
            FROM key_renewal_events WHERE renewal_id = ? ORDER BY id
        """, (renewal_id,)).fetchall()


def linked_key(db, row):
    key = key_row(db, row["key_kind"], row["key_id"], row["user_id"])
    if key is None or key["panel_id"] != row["panel_id"] or key["inbound_id"] != row["inbound_id"]:
        raise RenewalError("The original panel, inbound, or key record changed.")
    info = client_info(key)
    if info["email"] != row["client_email"]:
        raise RenewalError("The original key identity changed.")
    return key, info


def target_config(row):
    with closing(connect()) as db:
        key, info = linked_key(db, row)
        panel = db.execute("SELECT * FROM panels WHERE id = ?", (row["panel_id"],)).fetchone()
        if panel is None:
            raise RenewalError("The original panel is missing.")
        return key, info, panel


def reserve(row, actor, actor_telegram_id, data_policy, time_policy, before, target):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        current = db.execute("SELECT status FROM key_renewals WHERE id = ?", (row["id"],)).fetchone()
        if current is None or current["status"] != "pending":
            raise RenewalError("This request has already been processed.")
        linked_key(db, row)
        amount = row["price_mmk"]
        debit = db.execute("UPDATE users SET balance = balance - ? WHERE id = ? AND balance >= ?",
                           (amount, row["user_id"], amount))
        if debit.rowcount != 1:
            raise RenewalError("The customer wallet balance is insufficient.")
        stamp = timestamp()
        if amount:
            db.execute("INSERT INTO ledger (user_id, delta, note, admin_id, created) VALUES (?, ?, ?, ?, ?)",
                       (row["user_id"], -amount, f"Renewal #{row['id']} reserved", actor_telegram_id, stamp))
        db.execute("""
            UPDATE key_renewals SET status = 'reserved', data_policy = ?, time_policy = ?,
                before_json = ?, target_json = ?, approved_by = ?, approved_at = ? WHERE id = ?
        """, (data_policy, time_policy, json.dumps(before), json.dumps(target), actor["id"], stamp, row["id"]))
        event(db, row["id"], "wallet reserved", actor)


def record_attempt(renewal_id, actor):
    with closing(connect()) as db, db:
        db.execute("UPDATE key_renewals SET attempts = attempts + 1 WHERE id = ?", (renewal_id,))
        event(db, renewal_id, "absolute limits submitted", actor)


def record_ack(renewal_id, actor):
    with closing(connect()) as db, db:
        db.execute("UPDATE key_renewals SET write_ack = 1 WHERE id = ?", (renewal_id,))
        event(db, renewal_id, "panel acknowledged update", actor)


def mark_recovery(renewal_id, actor, detail):
    with closing(connect()) as db, db:
        db.execute("UPDATE key_renewals SET status = 'recovery' WHERE id = ? AND status IN ('reserved', 'recovery')",
                   (renewal_id,))
        event(db, renewal_id, "recovery required", actor, detail)


def refund(renewal_id, actor, actor_telegram_id, detail, no_write_confirmed=False):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute("SELECT * FROM key_renewals WHERE id = ?", (renewal_id,)).fetchone()
        if (row["status"] not in ("reserved", "recovery") or row["write_ack"]
                or (row["attempts"] > 0 and not (no_write_confirmed and row["attempts"] == 1))):
            return False
        amount = row["price_mmk"]
        credit = db.execute("UPDATE users SET balance = balance + ? WHERE id = ? AND balance <= ?",
                            (amount, row["user_id"], MAX_SQLITE_INTEGER - amount))
        if credit.rowcount != 1:
            raise RenewalError("The wallet reservation could not be credited back.")
        stamp = timestamp()
        if amount:
            db.execute("INSERT INTO ledger (user_id, delta, note, admin_id, created) VALUES (?, ?, ?, ?, ?)",
                       (row["user_id"], amount, f"Renewal #{renewal_id} refunded", actor_telegram_id, stamp))
        db.execute("UPDATE key_renewals SET status = 'refunded', resolved_at = ? WHERE id = ?", (stamp, renewal_id))
        event(db, renewal_id, "wallet reservation reversed", actor, detail)
        return True


def decline(renewal_id, actor):
    with closing(connect()) as db, db:
        matched = db.execute("UPDATE key_renewals SET status = 'declined', resolved_at = ? "
                             "WHERE id = ? AND status = 'pending'", (timestamp(), renewal_id))
        if matched.rowcount:
            event(db, renewal_id, "declined", actor)
        return matched.rowcount == 1


def complete(renewal_id, actor, target):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute("SELECT * FROM key_renewals WHERE id = ?", (renewal_id,)).fetchone()
        if row["status"] not in ("reserved", "recovery") or not row["write_ack"]:
            return False
        key, info = linked_key(db, row)
        info["expiry_ms"] = target["expiry"]
        info["expiry_text"] = datetime.fromtimestamp(target["expiry"] / 1000, timezone.utc).strftime("%Y-%m-%d %H:%M")
        info["quota_bytes"] = target["quota"]
        db.execute(f"""UPDATE {TABLES[row["key_kind"]]} SET client_info = ?,
                    expiry_reminder_sent = 0, expiry_reminder_at = NULL WHERE id = ?""",
                   (json.dumps(info, ensure_ascii=False), key["id"]))
        stamp = timestamp()
        db.execute("UPDATE key_renewals SET status = 'complete', completed_at = ?, resolved_at = ? WHERE id = ?",
                   (stamp, stamp, renewal_id))
        event(db, renewal_id, "completed", actor)
        return True


@contextmanager
def key_operation(kind, key_id, legacy=False):
    # Keep fixed lock files rather than unlinking a live lock or growing one file per key.
    stripe = hashlib.sha256(f"{kind}:{key_id}".encode("ascii")).digest()[0] % 16
    path = Path(DB_PATH).resolve().parent / f".renewal-{stripe}.sqlite3"
    try:
        with local_lock(path, exclusive=True):
            if legacy:
                with closing(connect()) as db:
                    if db.execute("""
                        SELECT 1 FROM key_renewals WHERE key_kind = ? AND key_id = ?
                        AND status IN ('reserved', 'recovery')
                    """, (kind, key_id)).fetchone():
                        raise RenewalError("Finish reconciling this key's renewal first.")
            yield
    except BackupError:
        raise RenewalError("The key is busy. Try again shortly.") from None


def pending_receipts():
    with closing(connect()) as db:
        return db.execute("""
            SELECT r.id, r.key_kind, r.key_id, r.user_id, r.plan_name, r.price_mmk, r.before_json, r.target_json,
                   u.name AS customer_name, p.name AS panel_name
            FROM key_renewals r
            LEFT JOIN users u ON u.id = r.user_id
            LEFT JOIN panels p ON p.id = r.panel_id
            WHERE r.status = 'complete' AND r.receipt_sent_at IS NULL
              AND (r.receipt_attempt_at IS NULL OR r.receipt_attempt_at < ?)
            ORDER BY r.receipt_attempt_at, r.id LIMIT 25
        """, ((datetime.now(timezone.utc) - timedelta(minutes=5)).isoformat(),)).fetchall()


def record_receipt_attempt(renewal_id):
    with closing(connect()) as db, db:
        db.execute("UPDATE key_renewals SET receipt_attempt_at = ? WHERE id = ?", (timestamp(), renewal_id))


def record_receipt(renewal_id):
    with closing(connect()) as db, db:
        db.execute("UPDATE key_renewals SET receipt_sent_at = ? WHERE id = ? AND receipt_sent_at IS NULL",
                   (timestamp(), renewal_id))
