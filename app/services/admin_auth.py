"""Password, account and session operations for the Admin Web App."""

from contextlib import closing
import hashlib
import hmac
import os
import re
import secrets
import sqlite3
import time

from app.database.admin_accounts import connect_admin, migrate_admin


SESSION_SECONDS = 8 * 60 * 60


def normalize_username(username):
    if not re.fullmatch(r"[A-Za-z0-9_.-]{3,64}", username):
        raise ValueError("Use 3–64 letters, digits, dots, underscores or hyphens for the username.")
    return username.lower()


def parse_telegram_id(value):
    if not re.fullmatch(r"[0-9]{1,19}", value) or not 0 < int(value) < 2**63:
        raise ValueError("Enter a valid positive Telegram ID.")
    return int(value)


def derive_password(password, salt):
    return hashlib.scrypt(password.encode("utf-8"), salt=salt, n=2**17, r=8, p=1,
                          maxmem=160 * 1024 * 1024, dklen=32)


def hash_password(password, *, minimum=15):
    if not minimum <= len(password) <= 128:
        raise ValueError(f"Use a password of {minimum}–128 characters.")
    salt = secrets.token_bytes(16)
    return f"scrypt-v1:{salt.hex()}:{derive_password(password, salt).hex()}"


def initialize():
    with closing(connect_admin()) as db:
        migrate_admin(db)
        if db.execute("SELECT 1 FROM admin_accounts WHERE role = 'owner'").fetchone():
            return
        username = normalize_username(os.getenv("OWNER_USERNAME", ""))
        telegram_id = parse_telegram_id(os.getenv("OWNER_TELEGRAM_ID", ""))
        password_hash = hash_password(os.getenv("OWNER_PASSWORD", ""), minimum=6)
        with db:
            # Concurrent first starts are resolved by the unique owner index.
            db.execute("""
                INSERT INTO admin_accounts (username, password_hash, telegram_id, role)
                VALUES (?, ?, ?, 'owner')
                ON CONFLICT(role) WHERE role = 'owner' DO NOTHING
            """, (username, password_hash, telegram_id))


def token_digest(token):
    return hashlib.sha256(token.encode("utf-8")).hexdigest()


def sign_in(username, password):
    if not 1 <= len(password) <= 128 or len(username) > 64:
        return None
    with closing(connect_admin()) as db:
        account = db.execute("""
            SELECT id, password_hash FROM admin_accounts WHERE username = ? AND active = 1
        """, (username,)).fetchone()
        # Spend comparable work for unknown and inactive accounts.
        scheme, salt, expected = (
            account["password_hash"] if account else "scrypt-v1:" + "00" * 16 + ":" + "00" * 32
        ).split(":")
        actual = derive_password(password, bytes.fromhex(salt))
        if not hmac.compare_digest(actual, bytes.fromhex(expected)) or not account or scheme != "scrypt-v1":
            return None

        now = int(time.time())
        token = secrets.token_urlsafe(32)
        with db:
            db.execute("DELETE FROM admin_sessions WHERE expires_at <= ?", (now,))
            result = db.execute("""
                INSERT INTO admin_sessions (token_hash, account_id, expires_at)
                SELECT ?, id, ? FROM admin_accounts
                WHERE id = ? AND active = 1 AND password_hash = ?
            """, (token_digest(token), now + SESSION_SECONDS, account["id"], account["password_hash"]))
            return token if result.rowcount == 1 else None


def session_account(token):
    with closing(connect_admin()) as db:
        return db.execute("""
            SELECT a.id, a.username, a.role, a.telegram_id FROM admin_sessions s
            JOIN admin_accounts a ON a.id = s.account_id
            WHERE s.token_hash = ? AND s.expires_at > ? AND a.active = 1
        """, (token_digest(token), int(time.time()))).fetchone()


def sign_out(token):
    with closing(connect_admin()) as db, db:
        db.execute("DELETE FROM admin_sessions WHERE token_hash = ?", (token_digest(token),))


def list_admins():
    with closing(connect_admin()) as db:
        return db.execute("""
            SELECT id, username, telegram_id, active FROM admin_accounts
            WHERE role = 'admin' ORDER BY username
        """).fetchall()


def create_admin(username, telegram_id, password):
    username = normalize_username(username)
    telegram_id = parse_telegram_id(telegram_id) if telegram_id else None
    password_hash = hash_password(password)
    try:
        with closing(connect_admin()) as db, db:
            db.execute("""
                INSERT INTO admin_accounts (username, telegram_id, password_hash, role)
                VALUES (?, ?, ?, 'admin')
            """, (username, telegram_id, password_hash))
    except sqlite3.IntegrityError as exc:
        raise ValueError("The username or Telegram ID is already in use.") from exc


def update_admin(account_id, password=None):
    password_hash = hash_password(password) if password is not None else None
    with closing(connect_admin()) as db, db:
        result = db.execute("""
            UPDATE admin_accounts
            SET active = CASE WHEN ? IS NULL THEN 0 ELSE active END,
                password_hash = COALESCE(?, password_hash), updated_at = CURRENT_TIMESTAMP
            WHERE id = ? AND role = 'admin'
        """, (password_hash, password_hash, account_id))
        if not result.rowcount:
            return False
        db.execute("DELETE FROM admin_sessions WHERE account_id = ?", (account_id,))
        return True


def update_admin_telegram(account_id, value):
    telegram_id = parse_telegram_id(value) if value else None
    try:
        with closing(connect_admin()) as db, db:
            updated = db.execute("""
                UPDATE admin_accounts SET telegram_id = ?, updated_at = CURRENT_TIMESTAMP
                WHERE id = ? AND role = 'admin'
            """, (telegram_id, account_id))
            return updated.rowcount == 1
    except sqlite3.IntegrityError:
        raise ValueError("That Telegram ID is already linked to an account.") from None


def reset_owner_password(password):
    password_hash = hash_password(password, minimum=6)
    with closing(connect_admin()) as db, db:
        result = db.execute("""
            UPDATE admin_accounts SET password_hash = ?, updated_at = CURRENT_TIMESTAMP
            WHERE role = 'owner' AND active = 1
        """, (password_hash,))
        if result.rowcount != 1:
            raise ValueError("An active Owner account is required.")
        db.execute("""
            DELETE FROM admin_sessions WHERE account_id IN (
                SELECT id FROM admin_accounts WHERE role = 'owner'
            )
        """)


def main():
    from getpass import getpass
    import sys

    if sys.argv[1:] != ["reset-owner-password"] or not sys.stdin.isatty():
        raise SystemExit("Run python -m app.services.admin_auth reset-owner-password in a private terminal.")
    try:
        password = getpass("New Owner password (6–128 characters): ")
        if password != getpass("Confirm Owner password: "):
            raise ValueError("The passwords do not match.")
        reset_owner_password(password)
    except (EOFError, KeyboardInterrupt):
        raise SystemExit("Password reset cancelled.") from None
    except ValueError as error:
        raise SystemExit(str(error)) from None
    print("Owner password reset. Existing Owner sessions were revoked.")


if __name__ == "__main__":
    main()
