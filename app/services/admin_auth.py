"""Password, account and session operations for the Admin Web App."""

from contextlib import closing
import hashlib
import os
import re
import secrets
import sqlite3

from app.database.admin_accounts import connect_admin, migrate_admin


from app.services import auth_security as security


SESSION_SECONDS = security.SESSION_SECONDS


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
    return security.digest(token)


def sign_in(username, password, factor="", ip=None):
    return security.login(username, password, factor, ip)


def session_account(token):
    with closing(connect_admin()) as db:
        return security.live_session(db, token, security.timestamp())


def sign_out(token):
    with closing(connect_admin()) as db, db:
        row = db.execute("SELECT account_id FROM admin_sessions WHERE token_hash = ?",
                         (token_digest(token),)).fetchone()
        if row:
            db.execute("DELETE FROM admin_sessions WHERE token_hash = ?", (token_digest(token),))
            security.audit(db, row["account_id"], "session_signed_out")


def list_admins():
    with closing(connect_admin()) as db:
        return db.execute("""
            SELECT id, username, telegram_id, active,
                   (SELECT group_concat(permission, ',') FROM admin_denied_permissions
                    WHERE account_id = admin_accounts.id) AS denied_permissions
            FROM admin_accounts WHERE role = 'admin' ORDER BY username
        """).fetchall()


def create_admin(username, telegram_id, password, actor_id=None):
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
        security.audit(db, account_id, "admin_deactivated" if password is None else "admin_password_reset")
        return True


def update_admin_telegram(account_id, value):
    telegram_id = parse_telegram_id(value) if value else None
    try:
        with closing(connect_admin()) as db, db:
            updated = db.execute("""
                UPDATE admin_accounts SET telegram_id = ?, updated_at = CURRENT_TIMESTAMP
                WHERE id = ? AND role = 'admin'
            """, (telegram_id, account_id))
            if updated.rowcount:
                security.audit(db, account_id, "telegram_unlinked" if telegram_id is None else "telegram_linked")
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
        owner = db.execute("SELECT id FROM admin_accounts WHERE role = 'owner'").fetchone()
        security.audit(db, owner["id"], "owner_password_reset")
        db.execute("""
            DELETE FROM admin_sessions WHERE account_id IN (
                SELECT id FROM admin_accounts WHERE role = 'owner'
            )
        """)


def emergency_owner_recovery():
    with closing(connect_admin()) as db, db:
        migrate_admin(db)
        db.execute("BEGIN IMMEDIATE")
        owner = db.execute("SELECT id FROM admin_accounts WHERE role = 'owner' AND active = 1").fetchone()
        if owner is None:
            raise ValueError("An active Owner account is required.")
        security.remove_factor(db, owner["id"])
        db.execute("DELETE FROM admin_sessions WHERE account_id = ?", (owner["id"],))
        security.audit(db, owner["id"], "owner_factor_emergency_reset")


def main():
    from app.database.backup_runtime import live_data_lock
    from getpass import getpass
    import sys

    if not sys.stdin.isatty() or sys.argv[1:] not in (["reset-owner-password"], ["recover-owner-2fa"]):
        raise SystemExit("Use reset-owner-password or recover-owner-2fa from a private SSH terminal.")
    if sys.argv[1:] == ["recover-owner-2fa"]:
        try:
            if input("Type RESET OWNER 2FA to revoke all Owner sessions and reset 2FA: ") != "RESET OWNER 2FA":
                raise SystemExit("Recovery cancelled.")
            with live_data_lock(exclusive=True):
                emergency_owner_recovery()
        except (EOFError, KeyboardInterrupt):
            raise SystemExit("Recovery cancelled.") from None
        except ValueError as error:
            raise SystemExit(str(error)) from None
        print("Owner 2FA and recovery codes were reset. Sign in with the Owner password.")
        return
    try:
        password = getpass("New Owner password (6–128 characters): ")
        if password != getpass("Confirm Owner password: "):
            raise ValueError("The passwords do not match.")
        with live_data_lock(exclusive=True):
            reset_owner_password(password)
    except (EOFError, KeyboardInterrupt):
        raise SystemExit("Password reset cancelled.") from None
    except ValueError as error:
        raise SystemExit(str(error)) from None
    print("Owner password reset. Existing Owner sessions were revoked.")


if __name__ == "__main__":
    main()
