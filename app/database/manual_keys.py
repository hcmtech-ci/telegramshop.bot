"""Customer administration and durable manual key issuance in the shop database."""

from contextlib import closing
from datetime import datetime, timezone
import json

from app.database.connection import connect
from app.database.customer_shop import MAX_SQLITE_INTEGER


class IssueError(ValueError):
    pass


def timestamp():
    return datetime.now(timezone.utc).isoformat()


def migrate(db):
    db.executescript("""
        CREATE TABLE IF NOT EXISTS manual_key_issues (
            id INTEGER PRIMARY KEY,
            nonce TEXT NOT NULL UNIQUE,
            actor_id INTEGER NOT NULL,
            quote TEXT NOT NULL,
            status TEXT NOT NULL DEFAULT 'draft'
                CHECK (status IN ('draft', 'reserved', 'uncertain', 'issued', 'cancelled')),
            order_id INTEGER UNIQUE,
            delivered_at TEXT,
            created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS manual_key_issue_audit (
            id INTEGER PRIMARY KEY,
            issue_id INTEGER NOT NULL REFERENCES manual_key_issues(id),
            actor_id INTEGER NOT NULL,
            actor_role TEXT NOT NULL,
            actor_username TEXT NOT NULL,
            action TEXT NOT NULL,
            created_at TEXT NOT NULL
        );
    """)


def customer(user_id):
    with closing(connect()) as db:
        return db.execute("SELECT id, name, username, balance FROM users WHERE id = ?", (user_id,)).fetchone()


# Filter and count issued keys through the same ownership columns used by My Keys.
KEYS = """
    SELECT 'o' AS kind, id, user_id, plan, panel_id, inbound_id, client_info, key_enabled FROM orders
    WHERE status = 'completed' AND deleted_at IS NULL AND client_info IS NOT NULL
    UNION ALL
    SELECT 'f', id, user_id, plan, panel_id, inbound_id, client_info, key_enabled FROM free_keys
    WHERE deleted_at IS NULL AND client_info IS NOT NULL
"""


def customer_page(search, with_keys, with_balance, offset, limit=24):
    # instr treats entered wildcard characters as literal search terms.
    with closing(connect()) as db:
        return db.execute(f"""
            WITH issued AS ({KEYS}), counts AS (SELECT user_id, count(*) AS total FROM issued GROUP BY user_id)
            SELECT u.id, u.name, u.username, u.balance, coalesce(c.total, 0) AS keys
            FROM users u LEFT JOIN counts c ON c.user_id = u.id
            WHERE (? = '' OR instr(lower(u.name), lower(?)) OR instr(lower(coalesce(u.username, '')), lower(?))
                   OR instr(CAST(u.id AS TEXT), ?))
              AND (NOT ? OR c.total > 0) AND (NOT ? OR u.balance > 0)
            ORDER BY u.id DESC LIMIT ? OFFSET ?
        """, (search, search, search, search, with_keys, with_balance, limit + 1, offset)).fetchall()


def customer_history(user_id, offset, limit=20):
    with closing(connect()) as db:
        keys = db.execute(f"""
            WITH issued AS ({KEYS}) SELECT i.*, p.name AS panel_name FROM issued i
            LEFT JOIN panels p ON p.id = i.panel_id
            WHERE i.user_id = ? ORDER BY i.id DESC, i.kind LIMIT ? OFFSET ?
        """, (user_id, limit + 1, offset)).fetchall()
        queries = {
            "topups": "SELECT id, amount, status, created FROM topups WHERE user_id = ?",
            "purchases": "SELECT id, plan, amount, status, created FROM orders WHERE user_id = ?",
            "renewals": "SELECT id, plan_name AS plan, price_mmk AS amount, status, created_at AS created FROM key_renewals WHERE user_id = ?",
        }
        results = {name: db.execute(query + " ORDER BY id DESC LIMIT ? OFFSET ?",
                                    (user_id, limit + 1, offset)).fetchall() for name, query in queries.items()}
    return {"keys": keys, **results}


def audit(db, issue_id, actor, action):
    db.execute("""
        INSERT INTO manual_key_issue_audit (issue_id, actor_id, actor_role, actor_username, action, created_at)
        VALUES (?, ?, ?, ?, ?, ?)
    """, (issue_id, actor["id"], actor["role"], actor["username"], action, timestamp()))


def draft(nonce, quote, actor):
    payload = json.dumps(quote, sort_keys=True, ensure_ascii=False)
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute("SELECT * FROM manual_key_issues WHERE nonce = ?", (nonce,)).fetchone()
        if row:
            if row["actor_id"] != actor["id"] or row["quote"] != payload:
                raise IssueError("This preview has changed. Open a new issuance form.")
            return row["id"]
        cursor = db.execute("INSERT INTO manual_key_issues (nonce, actor_id, quote, created_at) VALUES (?, ?, ?, ?)",
                            (nonce, actor["id"], payload, timestamp()))
        audit(db, cursor.lastrowid, actor, "previewed")
        return cursor.lastrowid


def read(issue_id):
    with closing(connect()) as db:
        row = db.execute("SELECT * FROM manual_key_issues WHERE id = ?", (issue_id,)).fetchone()
        return ({**dict(row), "quote": json.loads(row["quote"])} if row else None)


def recovery_queue():
    with closing(connect()) as db:
        return db.execute("""
            SELECT id, status FROM manual_key_issues WHERE status IN ('reserved', 'uncertain')
            ORDER BY id DESC LIMIT 30
        """).fetchall()


def reserve(issue, actor):
    issue_id, quote = issue["id"], issue["quote"]
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        if db.execute("SELECT status FROM manual_key_issues WHERE id = ?", (issue_id,)).fetchone()["status"] != "draft":
            raise IssueError("Reload and check the existing issuance.")
        db.execute("""
            INSERT INTO users (id, name, username, created) VALUES (?, ?, ?, ?)
            ON CONFLICT(id) DO NOTHING
        """, (quote["user_id"], quote["name"], quote["username"], timestamp()))
        if quote["amount"]:
            debit = db.execute("UPDATE users SET balance = balance - ? WHERE id = ? AND balance >= ?",
                               (quote["amount"], quote["user_id"], quote["amount"]))
            if debit.rowcount != 1:
                raise IssueError("လက်ကျန်ငွေ မလုံလောက်ပါ။")
            db.execute("INSERT INTO ledger (user_id, delta, note, admin_id, created) VALUES (?, ?, ?, ?, ?)",
                       (quote["user_id"], -quote["amount"], f"Manual key #{issue_id} reserved",
                        actor["telegram_id"], timestamp()))
        db.execute("UPDATE manual_key_issues SET status = 'reserved' WHERE id = ?", (issue_id,))
        audit(db, issue_id, actor, "reserved")


def attempting(issue_id, actor):
    with closing(connect()) as db, db:
        updated = db.execute("UPDATE manual_key_issues SET status = 'uncertain' WHERE id = ? AND status = 'reserved'",
                             (issue_id,))
        if updated.rowcount != 1:
            raise IssueError("Reload and check the existing issuance.")
        audit(db, issue_id, actor, "panel_write_attempted")


def finish(issue, info, actor):
    quote, issue_id = issue["quote"], issue["id"]
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        current = db.execute("SELECT status FROM manual_key_issues WHERE id = ?", (issue_id,)).fetchone()
        if current["status"] not in ("reserved", "uncertain"):
            raise IssueError("Reload and check the existing issuance.")
        order = db.execute("""
            INSERT INTO orders (user_id, plan, months, devices, amount, status, created,
                                plan_id, quota_gb, validity_days, price_mmk, device_limit,
                                panel_id, inbound_id, client_info, connection_notified)
            VALUES (?, ?, 0, ?, ?, 'completed', ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
        """, (quote["user_id"], quote["plan"], quote["devices"], quote["amount"], timestamp(),
              quote["plan_id"], quote["quota_gb"], quote["days"], quote["amount"], quote["devices"],
              quote["panel_id"], quote["inbound_id"], json.dumps(info, ensure_ascii=False)))
        db.execute("UPDATE manual_key_issues SET status = 'issued', order_id = ? WHERE id = ?",
                   (order.lastrowid, issue_id))
        audit(db, issue_id, actor, "issued")


def cancel(issue, actor):
    quote, issue_id = issue["quote"], issue["id"]
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        updated = db.execute("UPDATE manual_key_issues SET status = 'cancelled' WHERE id = ? AND status = 'reserved'",
                             (issue_id,))
        if updated.rowcount != 1:
            raise IssueError("Only a reservation with no panel write can be cancelled.")
        if quote["amount"]:
            credit = db.execute("UPDATE users SET balance = balance + ? WHERE id = ? AND balance <= ?",
                                (quote["amount"], quote["user_id"], MAX_SQLITE_INTEGER - quote["amount"]))
            if credit.rowcount != 1:
                raise IssueError("Wallet သို့ ငွေပြန်မအမ်းနိုင်ပါ။")
            db.execute("INSERT INTO ledger (user_id, delta, note, admin_id, created) VALUES (?, ?, ?, ?, ?)",
                       (quote["user_id"], quote["amount"], f"Manual key #{issue_id} refunded",
                        actor["telegram_id"], timestamp()))
        audit(db, issue_id, actor, "cancelled")


def delivery(issue_id, actor, sent):
    with closing(connect()) as db, db:
        if sent:
            db.execute("UPDATE manual_key_issues SET delivered_at = ? WHERE id = ? AND delivered_at IS NULL",
                       (timestamp(), issue_id))
        audit(db, issue_id, actor, "delivered" if sent else "delivery_pending")
