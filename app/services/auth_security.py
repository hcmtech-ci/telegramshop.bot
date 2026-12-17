"""Transactional TOTP, recovery codes, throttling and session security."""

import base64
from contextlib import closing
import hashlib
import hmac
import os
import re
import secrets
import time
from urllib.parse import quote, urlencode

from cryptography.fernet import Fernet, InvalidToken

from app.database.admin_accounts import connect_admin
from app.services.permissions import ACCOUNT_SECURITY, PERMISSIONS


SESSION_SECONDS = 8 * 60 * 60
RECENT_SECONDS = 5 * 60
ENROLL_SECONDS = 10 * 60
WINDOW_SECONDS = 5 * 60
ACCOUNT_ATTEMPTS = 8
IP_ATTEMPTS = 40


class SecurityError(ValueError):
    pass


class Throttled(SecurityError):
    pass


def timestamp():
    return int(time.time())


def digest(value):
    return hashlib.sha256(value.encode("utf-8")).hexdigest()


def audit(db, account_id, action):
    db.execute("INSERT INTO admin_security_events (account_id, action, created_at) VALUES (?, ?, ?)",
               (account_id, action, timestamp()))


def rate_limit(identity, ip):
    now = timestamp()
    buckets = [(digest("account:" + identity[:64].casefold()), ACCOUNT_ATTEMPTS)]
    if ip is not None:
        buckets.append((digest("ip:" + ip), IP_ATTEMPTS))
    with closing(connect_admin()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        db.execute("DELETE FROM admin_auth_limits WHERE until <= ?", (now,))
        for key, limit in buckets:
            row = db.execute("SELECT attempts FROM admin_auth_limits WHERE bucket = ?", (key,)).fetchone()
            if row is not None and row["attempts"] >= limit:
                raise Throttled("Try again shortly.")
        for key, _ in buckets:
            db.execute("""INSERT INTO admin_auth_limits (bucket, until, attempts) VALUES (?, ?, 1)
                       ON CONFLICT(bucket) DO UPDATE SET attempts = attempts + 1""", (key, now + WINDOW_SECONDS))


def account(db, field, value):
    if field not in ("username", "id"):
        raise ValueError("Invalid account lookup.")
    return db.execute(f"""SELECT a.*, {ACCOUNT_SECURITY} FROM admin_accounts a
                         WHERE a.{field} = ? AND a.active = 1""", (value,)).fetchone()


def password_valid(row, password):
    from app.services.admin_auth import derive_password

    if not 1 <= len(password) <= 128:
        return False
    try:
        scheme, salt, expected = (row["password_hash"] if row else
                                   "scrypt-v1:" + "00" * 16 + ":" + "00" * 32).split(":")
        actual = derive_password(password, bytes.fromhex(salt))
        return bool(hmac.compare_digest(actual, bytes.fromhex(expected)) and row and scheme == "scrypt-v1")
    except (ValueError, UnicodeError):
        return False


def cipher():
    try:
        return Fernet(os.environ.get("FERNET_KEY", "").strip().encode("ascii"))
    except (ValueError, UnicodeError):
        raise SecurityError("Factor encryption is unavailable.") from None


def totp(secret, counter):
    key = base64.b32decode(secret)
    mac = hmac.digest(key, counter.to_bytes(8, "big"), "sha1")
    offset = mac[-1] & 15
    return f"{(int.from_bytes(mac[offset:offset+4], 'big') & 0x7fffffff) % 1_000_000:06d}"


def match_counter(secret, value, last, now):
    if re.fullmatch(r"[0-9]{6}", value):
        step = now // 30
        for counter in (step, step - 1, step + 1):
            if counter > last and hmac.compare_digest(totp(secret, counter), value):
                return counter
    return None


def factor_valid(db, row, code, now):
    if not row["has_totp"]:
        return not row["totp_required"]
    factor = db.execute("SELECT * FROM account_factors WHERE account_id = ?", (row["id"],)).fetchone()
    if factor is None:
        return False
    if re.fullmatch(r"[a-fA-F0-9]{6}(?:-[a-fA-F0-9]{6}){3}", code):
        used = db.execute("DELETE FROM account_recovery_codes WHERE account_id = ? AND code_hash = ?",
                          (row["id"], digest(code.lower())))
        if used.rowcount:
            audit(db, row["id"], "recovery_code_used")
            return True
        return False
    try:
        secret = cipher().decrypt(factor["secret_enc"].encode("ascii")).decode("ascii")
        counter = match_counter(secret, code, factor["last_counter"], now)
    except (InvalidToken, ValueError, UnicodeError):
        return False
    if counter is None:
        return False
    return db.execute("UPDATE account_factors SET last_counter = ? WHERE account_id = ? AND last_counter < ?",
                      (counter, row["id"], counter)).rowcount == 1


def mint(db, account_id, now, verified, expiry=None):
    token = secrets.token_urlsafe(32)
    db.execute("DELETE FROM admin_sessions WHERE expires_at <= ?", (now,))
    db.execute("INSERT INTO admin_sessions VALUES (?, ?, ?)",
               (digest(token), account_id, expiry if expiry is not None else now + SESSION_SECONDS))
    db.execute("INSERT INTO admin_session_security VALUES (?, ?, ?)", (digest(token), now, verified))
    return token


def live_session(db, token, now):
    return db.execute("""SELECT a.id, a.username, a.role, a.telegram_id, s.expires_at,
                                coalesce(m.verified_at, 0) AS verified_at, {security}
                         FROM admin_sessions s JOIN admin_accounts a ON a.id = s.account_id
                         LEFT JOIN admin_session_security m ON m.token_hash = s.token_hash
                         WHERE s.token_hash = ? AND s.expires_at > ? AND a.active = 1
                      """.format(security=ACCOUNT_SECURITY), (digest(token), now)).fetchone()


def login(username, password, code="", ip=None):
    rate_limit(username, ip)
    with closing(connect_admin()) as db:
        row = account(db, "username", username) if len(username) <= 64 else None
        valid = password_valid(row, password)
        with db:
            db.execute("BEGIN IMMEDIATE")
            current = account(db, "id", row["id"]) if row else None
            now = timestamp()
            if not valid or current is None or current["password_hash"] != row["password_hash"] or (
                    current["has_totp"] and not factor_valid(db, current, code, now)):
                audit(db, row["id"] if row else None, "login_failed")
                return None
            audit(db, current["id"], "login_succeeded")
            verified = now if current["has_totp"] or not current["totp_required"] else 0
            return mint(db, current["id"], now, verified)


def rotate(db, session, token, now, revoke_all=False):
    if revoke_all:
        db.execute("DELETE FROM admin_sessions WHERE account_id = ?", (session["id"],))
    else:
        db.execute("DELETE FROM admin_sessions WHERE token_hash = ?", (digest(token),))
    return mint(db, session["id"], now, now, session["expires_at"])


def credentials(token, password, code, ip, operation):
    # Password hashing runs outside the SQLite write lock.
    with closing(connect_admin()) as db:
        session = live_session(db, token, timestamp())
        if session is None:
            raise SecurityError("Session expired.")
        rate_limit(session["username"], ip)
        row = account(db, "id", session["id"])
        valid = password_valid(row, password)
        with db:
            db.execute("BEGIN IMMEDIATE")
            now = timestamp()
            session = live_session(db, token, now)
            current = account(db, "id", session["id"]) if session else None
            accepted = bool(valid and current and row["password_hash"] == current["password_hash"])
            if accepted and operation != "enroll":
                accepted = factor_valid(db, current, code, now)
            if not accepted:
                audit(db, row["id"] if row else None, "reauthentication_failed")
                return None
            if operation == "enroll":
                if current["has_totp"]:
                    raise SecurityError("Two-factor authentication is already on.")
                secret = base64.b32encode(secrets.token_bytes(20)).decode("ascii")
                encrypted = cipher().encrypt(secret.encode("ascii")).decode("ascii")
                db.execute("""INSERT INTO factor_enrollments VALUES (?, ?, ?)
                           ON CONFLICT(token_hash) DO UPDATE SET secret_enc = excluded.secret_enc,
                           expires_at = excluded.expires_at""", (digest(token), encrypted, now + ENROLL_SECONDS))
                return True
            if operation == "reauthenticate":
                audit(db, session["id"], "reauthenticated")
                return rotate(db, session, token, now)
            if not current["has_totp"]:
                raise SecurityError("Two-factor authentication is off.")
            if operation == "disable":
                if current["totp_required"]:
                    raise SecurityError("The Owner requires two-factor authentication for Admins.")
                remove_factor(db, session["id"])
                audit(db, session["id"], "totp_disabled")
                return rotate(db, session, token, now, revoke_all=True)
            if operation == "regenerate":
                codes = recovery_codes(db, session["id"])
                audit(db, session["id"], "recovery_codes_regenerated")
                return rotate(db, session, token, now, revoke_all=True), codes
            raise SecurityError("Unknown authentication operation.")


def enrollment(db, token, now):
    row = db.execute("""SELECT secret_enc FROM factor_enrollments
                        WHERE token_hash = ? AND expires_at > ?""", (digest(token), now)).fetchone()
    if row is None:
        return None
    try:
        return cipher().decrypt(row["secret_enc"].encode("ascii")).decode("ascii")
    except (InvalidToken, ValueError, UnicodeError):
        return None


def enrollment_key(token):
    with closing(connect_admin()) as db:
        return enrollment(db, token, timestamp())


def provisioning_uri(username, secret):
    return "otpauth://totp/HCM%20Manager:" + quote(username, safe="") + "?" + urlencode({
        "secret": secret, "issuer": "HCM Manager", "algorithm": "SHA1", "digits": 6, "period": 30,
    })


def recovery_codes(db, account_id):
    db.execute("DELETE FROM account_recovery_codes WHERE account_id = ?", (account_id,))
    codes = ["-".join(re.findall(".{6}", secrets.token_hex(12))) for _ in range(8)]
    db.executemany("INSERT INTO account_recovery_codes VALUES (?, ?)",
                   ((account_id, digest(code)) for code in codes))
    return codes


def confirm_enrollment(token, code, ip):
    with closing(connect_admin()) as db:
        session = live_session(db, token, timestamp())
        if session is None:
            raise SecurityError("Session expired.")
        rate_limit(session["username"], ip)
        with db:
            db.execute("BEGIN IMMEDIATE")
            now = timestamp()
            session = live_session(db, token, now)
            if session is None or session["has_totp"]:
                raise SecurityError("Enrollment is no longer available.")
            secret = enrollment(db, token, now)
            counter = match_counter(secret, code, -1, now) if secret else None
            if counter is None:
                audit(db, session["id"], "totp_enrollment_failed")
                return None
            encrypted = cipher().encrypt(secret.encode("ascii")).decode("ascii")
            db.execute("INSERT INTO account_factors VALUES (?, ?, ?)", (session["id"], encrypted, counter))
            codes = recovery_codes(db, session["id"])
            audit(db, session["id"], "totp_enabled")
            return rotate(db, session, token, now, revoke_all=True), codes


def remove_factor(db, account_id):
    db.execute("DELETE FROM account_factors WHERE account_id = ?", (account_id,))
    db.execute("DELETE FROM account_recovery_codes WHERE account_id = ?", (account_id,))


def cancel_enrollment(token):
    with closing(connect_admin()) as db, db:
        db.execute("DELETE FROM factor_enrollments WHERE token_hash = ?", (digest(token),))


def sessions(token):
    token_hash = digest(token)
    with closing(connect_admin()) as db:
        session = live_session(db, token, timestamp())
        if session is None:
            raise SecurityError("Session expired.")
        return db.execute("""SELECT substr(s.token_hash,1,24) AS reference, s.token_hash = ? AS current,
            coalesce(m.created_at,0) AS created_at, s.expires_at FROM admin_sessions s
            LEFT JOIN admin_session_security m ON s.token_hash = m.token_hash
            WHERE account_id = ? AND expires_at > ? ORDER BY current DESC, created_at DESC""",
                          (token_hash, session["id"], timestamp())).fetchall()


def revoke(token, reference):
    token_hash = digest(token)
    with closing(connect_admin()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        session = live_session(db, token, timestamp())
        if session is None:
            raise SecurityError("Session expired.")
        if reference == "others":
            changed = db.execute("DELETE FROM admin_sessions WHERE account_id = ? AND token_hash <> ?",
                                 (session["id"], token_hash))
        elif re.fullmatch(r"[0-9a-f]{24}", reference):
            changed = db.execute("DELETE FROM admin_sessions WHERE account_id = ? AND substr(token_hash,1,24) = ?",
                                 (session["id"], reference))
        else:
            raise SecurityError("Invalid session.")
        if changed.rowcount:
            audit(db, session["id"], "sessions_revoked")
        return session["id"] if live_session(db, token, timestamp()) else None


def enforcement():
    with closing(connect_admin()) as db:
        row = db.execute("SELECT require_admin_totp FROM admin_security_policy WHERE id = 1").fetchone()
        return bool(row and row[0])


def set_enforcement(actor_id, enabled):
    with closing(connect_admin()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        actor = account(db, "id", actor_id)
        if actor is None or actor["role"] != "owner":
            raise SecurityError("Owner access required.")
        current = db.execute("SELECT require_admin_totp FROM admin_security_policy WHERE id = 1").fetchone()
        if bool(current and current[0]) == enabled:
            return
        db.execute("""INSERT INTO admin_security_policy VALUES (1, ?)
                   ON CONFLICT(id) DO UPDATE SET require_admin_totp = excluded.require_admin_totp""", (enabled,))
        db.execute("DELETE FROM admin_sessions WHERE account_id IN (SELECT id FROM admin_accounts WHERE role = 'admin')")
        audit(db, actor_id, "admin_totp_policy_changed")


def set_permissions(actor_id, target, enabled):
    if not set(enabled) <= PERMISSIONS.keys():
        raise SecurityError("Invalid permission.")
    with closing(connect_admin()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        actor, admin = account(db, "id", actor_id), account(db, "id", target)
        if actor is None or actor["role"] != "owner" or admin is None or admin["role"] != "admin":
            raise SecurityError("An active Admin and Owner are required.")
        denied = set(PERMISSIONS) - set(enabled)
        old = set((admin["denied_permissions"] or "").split(",")) - {""}
        if old != denied:
            db.execute("DELETE FROM admin_denied_permissions WHERE account_id = ?", (target,))
            db.executemany("INSERT INTO admin_denied_permissions VALUES (?, ?)", ((target, p) for p in sorted(denied)))
            db.execute("DELETE FROM admin_sessions WHERE account_id = ?", (target,))
            audit(db, target, "admin_permissions_changed")
            audit(db, actor_id, "owner_permissions_updated")


def reset_admin_factor(actor_id, target):
    with closing(connect_admin()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        actor, admin = account(db, "id", actor_id), account(db, "id", target)
        if actor is None or actor["role"] != "owner" or admin is None or admin["role"] != "admin":
            raise SecurityError("An active Admin and Owner are required.")
        remove_factor(db, target)
        db.execute("DELETE FROM admin_sessions WHERE account_id = ?", (target,))
        audit(db, target, "admin_factor_reset")
        audit(db, actor_id, "owner_reset_admin_factor")


def recent_events():
    with closing(connect_admin()) as db:
        return db.execute("""SELECT account_id, action, created_at FROM admin_security_events
                             ORDER BY id DESC LIMIT 30""").fetchall()


def security_alert_slot():
    """Claim a single Owner alert slot for a burst of failed verifications."""
    now = timestamp()
    with closing(connect_admin()) as db, db:
        db.execute("BEGIN IMMEDIATE")
        failures = db.execute("""SELECT count(*) FROM admin_security_events WHERE created_at >= ?
            AND action IN ('login_failed', 'reauthentication_failed', 'totp_enrollment_failed')""",
                              (now - WINDOW_SECONDS,)).fetchone()[0]
        if failures < 5 or db.execute("""SELECT 1 FROM admin_security_events
                WHERE action = 'owner_security_alert' AND created_at >= ? LIMIT 1""", (now - 900,)).fetchone():
            return None
        owner = db.execute("SELECT id, telegram_id FROM admin_accounts WHERE role = 'owner' AND active = 1").fetchone()
        if owner and owner["telegram_id"]:
            audit(db, owner["id"], "owner_security_alert")
            return owner["telegram_id"]
