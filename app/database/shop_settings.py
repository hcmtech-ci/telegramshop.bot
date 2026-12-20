"""Additive schema and storage for shop configuration managed on the web."""

from contextlib import closing

from app.database.connection import connect


def migrate_shop_settings(db):
    db.executescript("""
        BEGIN;
        CREATE TABLE IF NOT EXISTS kbzpay_accounts (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            name TEXT NOT NULL,
            account_number TEXT NOT NULL,
            instructions TEXT NOT NULL,
            qr_png BLOB,
            active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))
        );
        CREATE TABLE IF NOT EXISTS shop_plans (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            name TEXT NOT NULL,
            quota_gb TEXT NOT NULL,
            validity_days INTEGER NOT NULL CHECK (validity_days > 0),
            price_mmk INTEGER NOT NULL CHECK (price_mmk > 0),
            device_limit INTEGER NOT NULL CHECK (device_limit > 0),
            description TEXT NOT NULL DEFAULT '',
            active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))
        );
        CREATE TABLE IF NOT EXISTS shop_settings_audit (
            id INTEGER PRIMARY KEY,
            actor_account_id INTEGER NOT NULL,
            actor_username TEXT NOT NULL,
            actor_role TEXT NOT NULL CHECK (actor_role IN ('owner', 'admin')),
            entity TEXT NOT NULL CHECK (entity IN ('kbzpay_accounts', 'shop_plans')),
            entity_id INTEGER NOT NULL,
            action TEXT NOT NULL CHECK (action IN ('create', 'edit', 'enable', 'disable', 'remove')),
            created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
        );
        COMMIT;
    """)


# Only server-defined resource keys determine SQL identifiers.
COLUMNS = {
    "kbzpay_accounts": ("name", "account_number", "instructions"),
    "shop_plans": ("name", "quota_gb", "validity_days", "price_mmk", "device_limit", "description"),
}


def entries(entity):
    fields = ", ".join(COLUMNS[entity])
    if entity == "kbzpay_accounts":
        fields += ", qr_png IS NOT NULL AS has_qr"
    with closing(connect()) as db:
        return db.execute(f"SELECT id, active, {fields} FROM {entity} ORDER BY id").fetchall()


def payment_qr(account_id):
    with closing(connect()) as db:
        row = db.execute("SELECT qr_png FROM kbzpay_accounts WHERE id = ?", (account_id,)).fetchone()
        return row["qr_png"] if row else None


def audit(db, actor, entity, item_id, action):
    db.execute("""
        INSERT INTO shop_settings_audit
            (actor_account_id, actor_username, actor_role, entity, entity_id, action)
        VALUES (?, ?, ?, ?, ?, ?)
    """, (actor["id"], actor["username"], actor["role"], entity, item_id, action))


def save(entity, item_id, values, actor, qr=None, remove_qr=False):
    fields = COLUMNS[entity]
    if entity == "kbzpay_accounts" and (item_id is None or qr is not None or remove_qr):
        fields += ("qr_png",)
        values += (qr,)
    with closing(connect()) as db, db:
        if item_id is None:
            placeholders = ", ".join("?" for _ in fields)
            result = db.execute(f"INSERT INTO {entity} ({', '.join(fields)}) VALUES ({placeholders})", values)
            audit(db, actor, entity, result.lastrowid, "create")
        else:
            assignments = ", ".join(f"{field} = ?" for field in fields)
            result = db.execute(f"UPDATE {entity} SET {assignments} WHERE id = ?", (*values, item_id))
            if not result.rowcount:
                return False
            audit(db, actor, entity, item_id, "edit")
        return True


def change(entity, item_id, action, actor):
    # Validate the resource against the same server-side allowlist used by save().
    if entity not in COLUMNS:
        raise ValueError("Invalid settings resource.")
    with closing(connect()) as db, db:
        if action == "remove":
            result = db.execute(f"DELETE FROM {entity} WHERE id = ?", (item_id,))
        else:
            active = {"enable": 1, "disable": 0}[action]
            result = db.execute(f"UPDATE {entity} SET active = ? WHERE id = ? AND active != ?",
                                (active, item_id, active))
        if result.rowcount:
            audit(db, actor, entity, item_id, action)
            return True
        return db.execute(f"SELECT 1 FROM {entity} WHERE id = ?", (item_id,)).fetchone() is not None
