"""Support conversations, Telegram message metadata, and audited replies."""

from contextlib import closing
from datetime import datetime, timedelta, timezone

from app.database.connection import connect


THREAD_PAGE = 30
MESSAGE_PAGE = 50
MEDIA_TYPES = ("photo", "document", "video", "voice")


class SupportConflict(ValueError):
    pass


def timestamp(moment=None):
    return (moment or datetime.now(timezone.utc)).astimezone(timezone.utc).isoformat()


def migrate_support(db):
    db.executescript("""
        BEGIN;
        CREATE TABLE IF NOT EXISTS support_conversations (
            customer_id INTEGER PRIMARY KEY CHECK (customer_id > 0),
            created_at TEXT NOT NULL,
            last_message_id INTEGER NOT NULL DEFAULT 0,
            last_incoming_id INTEGER NOT NULL DEFAULT 0,
            read_through_id INTEGER NOT NULL DEFAULT 0,
            claimed_by INTEGER,
            claimed_username TEXT
        );
        CREATE TABLE IF NOT EXISTS support_messages (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            customer_id INTEGER NOT NULL REFERENCES support_conversations(customer_id),
            direction TEXT NOT NULL CHECK (direction IN ('incoming', 'outgoing')),
            kind TEXT NOT NULL CHECK (kind IN ('text', 'photo', 'document', 'video', 'voice')),
            body TEXT NOT NULL,
            telegram_file_id TEXT,
            file_name TEXT,
            file_size INTEGER,
            telegram_message_id INTEGER,
            created_at TEXT NOT NULL,
            delivery TEXT NOT NULL CHECK (delivery IN ('received', 'sending', 'sent', 'failed', 'unconfirmed')),
            reply_nonce TEXT UNIQUE,
            actor_id INTEGER,
            actor_username TEXT,
            actor_role TEXT,
            seen_incoming_id INTEGER,
            UNIQUE (customer_id, telegram_message_id)
        );
        CREATE INDEX IF NOT EXISTS support_messages_by_customer ON support_messages(customer_id, id);
        CREATE UNIQUE INDEX IF NOT EXISTS support_one_pending_send
            ON support_messages(customer_id) WHERE delivery = 'sending';
        CREATE TABLE IF NOT EXISTS support_events (
            id INTEGER PRIMARY KEY,
            customer_id INTEGER NOT NULL REFERENCES support_conversations(customer_id),
            message_id INTEGER REFERENCES support_messages(id),
            action TEXT NOT NULL,
            actor_id INTEGER NOT NULL,
            actor_username TEXT NOT NULL,
            actor_role TEXT NOT NULL,
            created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS support_events_by_customer ON support_events(customer_id, id);
        COMMIT;
    """)


def ensure_thread(db, customer_id, created_at):
    db.execute("""
        INSERT INTO support_conversations (customer_id, created_at) VALUES (?, ?)
        ON CONFLICT (customer_id) DO NOTHING
    """, (customer_id, created_at))


def record_incoming(customer_id, telegram_id, created_at, kind, body, file_id=None, name=None, size=None):
    with closing(connect()) as db, db:
        ensure_thread(db, customer_id, created_at)
        inserted = db.execute("""
            INSERT INTO support_messages
                (customer_id, direction, kind, body, telegram_file_id, file_name, file_size,
                 telegram_message_id, created_at, delivery)
            VALUES (?, 'incoming', ?, ?, ?, ?, ?, ?, ?, 'received')
            ON CONFLICT (customer_id, telegram_message_id) DO NOTHING
        """, (customer_id, kind, body, file_id, name, size, telegram_id, created_at))
        if inserted.rowcount:
            db.execute("""
                UPDATE support_conversations SET last_message_id = ?, last_incoming_id = ?
                WHERE customer_id = ?
            """, (inserted.lastrowid, inserted.lastrowid, customer_id))
        return inserted.rowcount == 1


def conversation_page(offset):
    with closing(connect()) as db:
        return db.execute("""
            SELECT c.*, u.name, u.username, m.created_at AS last_at
            FROM support_conversations c
            LEFT JOIN users u ON u.id = c.customer_id
            LEFT JOIN support_messages m ON m.id = c.last_message_id
            ORDER BY (c.last_incoming_id > c.read_through_id) DESC, c.last_message_id DESC
            LIMIT ? OFFSET ?
        """, (THREAD_PAGE + 1, offset)).fetchall()


def conversation(customer_id, before):
    with closing(connect()) as db, db:
        # A read transaction keeps the thread watermark and displayed messages consistent.
        db.execute("BEGIN")
        thread = db.execute("""
            SELECT c.*, u.name, u.username FROM support_conversations c
            LEFT JOIN users u ON u.id = c.customer_id WHERE c.customer_id = ?
        """, (customer_id,)).fetchone()
        messages = db.execute("""
            SELECT id, direction, kind, body, file_name, created_at, delivery, actor_username
            FROM support_messages WHERE customer_id = ? AND (? IS NULL OR id < ?)
            ORDER BY id DESC LIMIT ?
        """, (customer_id, before, before, MESSAGE_PAGE + 1)).fetchall()
        return thread, messages


def media(customer_id, message_id):
    with closing(connect()) as db:
        return db.execute("""
            SELECT kind, telegram_file_id, file_name, file_size
            FROM support_messages
            WHERE customer_id = ? AND id = ? AND direction = 'incoming' AND telegram_file_id IS NOT NULL
        """, (customer_id, message_id)).fetchone()


def event(db, customer_id, action, actor, message_id=None):
    db.execute("""
        INSERT INTO support_events
            (customer_id, message_id, action, actor_id, actor_username, actor_role, created_at)
        VALUES (?, ?, ?, ?, ?, ?, ?)
    """, (customer_id, message_id, action, actor["id"], actor["username"], actor["role"], timestamp()))


def change_status(customer_id, action, actor, seen_id=None):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        thread = db.execute("SELECT * FROM support_conversations WHERE customer_id = ?", (customer_id,)).fetchone()
        if thread is None:
            raise SupportConflict("Conversation not found.")
        if action in ("read", "unread"):
            if not thread["last_incoming_id"]:
                return
            seen = max(thread["read_through_id"], min(seen_id, thread["last_incoming_id"])) if action == "read" else 0
            if seen == thread["read_through_id"]:
                return
            db.execute("UPDATE support_conversations SET read_through_id = ? WHERE customer_id = ?",
                       (seen, customer_id))
        elif action == "claim":
            if thread["claimed_by"] == actor["id"]:
                return
            if thread["claimed_by"] is not None:
                raise SupportConflict("Another administrator has claimed this conversation.")
            db.execute("UPDATE support_conversations SET claimed_by = ?, claimed_username = ? WHERE customer_id = ?",
                       (actor["id"], actor["username"], customer_id))
        elif action == "release":
            if thread["claimed_by"] is None:
                return
            if thread["claimed_by"] != actor["id"] and actor["role"] != "owner":
                raise SupportConflict("Only the claimant or Owner can release this conversation.")
            db.execute("UPDATE support_conversations SET claimed_by = NULL, claimed_username = NULL WHERE customer_id = ?",
                       (customer_id,))
        else:
            raise ValueError("Unknown conversation status action.")
        event(db, customer_id, action, actor)


def reserve_reply(customer_id, body, actor, nonce, expected_latest=None):
    with closing(connect()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        duplicate = db.execute("SELECT * FROM support_messages WHERE reply_nonce = ?", (nonce,)).fetchone()
        if duplicate is not None:
            if duplicate["customer_id"] != customer_id or duplicate["actor_id"] != actor["id"]:
                raise SupportConflict("Reload the conversation and try again.")
            return duplicate, False
        if expected_latest is None:
            # The existing Telegram /reply command also works by customer ID.
            ensure_thread(db, customer_id, timestamp())
        thread = db.execute("SELECT * FROM support_conversations WHERE customer_id = ?", (customer_id,)).fetchone()
        if thread is None or (expected_latest is not None and thread["last_message_id"] != expected_latest):
            raise SupportConflict("New activity in this conversation. Reload it before replying.")
        if thread["claimed_by"] not in (None, actor["id"]):
            raise SupportConflict("Another administrator has claimed this conversation.")
        sending = db.execute("""
            SELECT * FROM support_messages WHERE customer_id = ? AND delivery = 'sending'
        """, (customer_id,)).fetchone()
        if sending is not None:
            if sending["created_at"] >= timestamp(datetime.now(timezone.utc) - timedelta(minutes=2)):
                raise SupportConflict("A reply is already being sent.")
            db.execute("UPDATE support_messages SET delivery = 'unconfirmed' WHERE id = ?", (sending["id"],))
            previous_actor = {"id": sending["actor_id"], "username": sending["actor_username"],
                              "role": sending["actor_role"]}
            event(db, customer_id, "reply unconfirmed", previous_actor, sending["id"])
        queued = db.execute("""
            INSERT INTO support_messages
                (customer_id, direction, kind, body, created_at, delivery, reply_nonce,
                 actor_id, actor_username, actor_role, seen_incoming_id)
            VALUES (?, 'outgoing', 'text', ?, ?, 'sending', ?, ?, ?, ?, ?)
        """, (customer_id, body, timestamp(), nonce, actor["id"], actor["username"], actor["role"],
              thread["last_incoming_id"]))
        db.execute("UPDATE support_conversations SET last_message_id = ? WHERE customer_id = ?",
                   (queued.lastrowid, customer_id))
        event(db, customer_id, "reply queued", actor, queued.lastrowid)
        return db.execute("SELECT * FROM support_messages WHERE id = ?", (queued.lastrowid,)).fetchone(), True


def finish_reply(row, status, telegram_id=None, delivered_at=None):
    actor = {"id": row["actor_id"], "username": row["actor_username"], "role": row["actor_role"]}
    with closing(connect()) as db, db:
        updated = db.execute("""
            UPDATE support_messages SET delivery = ?, telegram_message_id = ?,
                created_at = COALESCE(?, created_at)
            WHERE id = ? AND (delivery = 'sending' OR (delivery = 'unconfirmed' AND ? = 'sent'))
        """, (status, telegram_id, delivered_at, row["id"], status))
        if not updated.rowcount:
            return
        event(db, row["customer_id"], f"reply {status}", actor, row["id"])
        if status == "sent":
            read = db.execute("""
                UPDATE support_conversations SET read_through_id = ?
                WHERE customer_id = ? AND read_through_id < ?
            """, (row["seen_incoming_id"], row["customer_id"], row["seen_incoming_id"]))
            if read.rowcount:
                event(db, row["customer_id"], "read", actor, row["id"])


def recent_events(customer_id):
    with closing(connect()) as db:
        return db.execute("""
            SELECT action, actor_username, message_id, created_at
            FROM support_events WHERE customer_id = ? ORDER BY id DESC LIMIT 25
        """, (customer_id,)).fetchall()
