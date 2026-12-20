"""Storage for web-managed panels in the bot's existing shop database."""

from contextlib import closing
from datetime import datetime, timezone
import hashlib
import json

from app.database.connection import connect


PANEL_FIELDS = ("name", "base_url", "username", "password_enc", "share_host")


def migrate_panel_audit(db):
    db.execute("""
        CREATE TABLE IF NOT EXISTS panel_change_audit (
            id INTEGER PRIMARY KEY,
            panel_id INTEGER NOT NULL,
            actor_account_id INTEGER NOT NULL,
            actor_username TEXT NOT NULL,
            actor_role TEXT NOT NULL CHECK (actor_role IN ('owner', 'admin')),
            action TEXT NOT NULL CHECK (action IN ('create', 'edit', 'enable', 'disable', 'remove')),
            created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
        )
    """)


def panel_rows():
    with closing(connect()) as db:
        return db.execute("SELECT * FROM panels ORDER BY name COLLATE NOCASE, id").fetchall()


def panel_row(panel_id):
    with closing(connect()) as db:
        return db.execute("SELECT * FROM panels WHERE id = ?", (panel_id,)).fetchone()


def revision(row):
    # Include ciphertext so credential changes invalidate stale forms.
    config = json.dumps([row["id"], *(row[field] for field in PANEL_FIELDS)])
    return hashlib.sha256(config.encode("utf-8")).hexdigest()


def audit(db, actor, panel_id, action):
    db.execute("""
        INSERT INTO panel_change_audit (panel_id, actor_account_id, actor_username, actor_role, action)
        VALUES (?, ?, ?, ?, ?)
    """, (panel_id, actor["id"], actor["username"], actor["role"], action))


def save(panel_id, expected_revision, config, actor):
    with closing(connect()) as db, db:
        # Compare the revision and write under one lock, after the remote test has finished.
        db.execute("BEGIN IMMEDIATE")
        if panel_id is None:
            result = db.execute("""
                INSERT INTO panels (name, base_url, username, password_enc, share_host, created)
                VALUES (?, ?, ?, ?, ?, ?)
            """, (*config, datetime.now(timezone.utc).isoformat()))
            audit(db, actor, result.lastrowid, "create")
        else:
            current = db.execute("SELECT * FROM panels WHERE id = ?", (panel_id,)).fetchone()
            if current is None or revision(current) != expected_revision:
                return False
            db.execute("""
                UPDATE panels SET name = ?, base_url = ?, username = ?, password_enc = ?, share_host = ?
                WHERE id = ?
            """, (*config, panel_id))
            audit(db, actor, panel_id, "edit")
        return True


def change(panel_id, action, actor):
    with closing(connect()) as db, db:
        if action == "remove":
            result = db.execute("DELETE FROM panels WHERE id = ?", (panel_id,))
        else:
            enabled = {"enable": 1, "disable": 0}[action]
            result = db.execute("UPDATE panels SET enabled = ? WHERE id = ? AND enabled IS NOT ?",
                                (enabled, panel_id, enabled))
        if result.rowcount:
            audit(db, actor, panel_id, action)
            return True
        return db.execute("SELECT 1 FROM panels WHERE id = ?", (panel_id,)).fetchone() is not None
