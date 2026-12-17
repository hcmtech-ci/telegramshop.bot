"""Phase 1 regression checks. All database paths and external services are isolated."""

import asyncio
import hashlib
import os
from pathlib import Path
import sqlite3
import tempfile
import unittest
from contextlib import closing
from types import SimpleNamespace
from unittest.mock import patch

from aiohttp.test_utils import TestClient, TestServer
from cryptography.fernet import Fernet
from multidict import CIMultiDict

# Loading application modules must never read an operator's .env.
with patch("dotenv.load_dotenv", return_value=False):
    from app import admin_web, mini_app_web, security_web
    from app.admin_forms import csrf_token
    from app.database import admin_accounts, backup_runtime, connection
    from app.database.security_schema import SECURITY_OBJECTS
    from app.services import admin_auth as auth, auth_security as security, backup_archive
    from app.services.permissions import allows


OWNER_PASSWORD = "test-only-owner-password"
ADMIN_PASSWORD = "test-only-admin-password"
ORIGIN = "https://admin.example.test"
PRODUCTION_DERIVE = auth.derive_password


class SecurityTests(unittest.TestCase):
    def test_runtime_refuses_unresolved_go_restore(self):
        marker = self.root / ".shop-restore-in-progress"
        marker.write_text("fixture-operation", encoding="ascii")
        for exclusive in (False, True):
            with self.assertRaisesRegex(backup_runtime.BackupError, "offline recovery"):
                with backup_runtime.guarded_runtime(self.root, exclusive):
                    self.fail("unresolved restore allowed database access")
        marker.unlink()
        with backup_runtime.guarded_runtime(self.root, False):
            self.assertFalse(marker.exists())

    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        db_path = str(self.root / "shop.sqlite3")
        env = {
            "DB_PATH": db_path, "ADMIN_DB_PATH": str(self.root / "admin.sqlite3"),
            "OWNER_USERNAME": "fixture-owner", "OWNER_PASSWORD": OWNER_PASSWORD,
            "OWNER_TELEGRAM_ID": "201", "FERNET_KEY": Fernet.generate_key().decode("ascii"),
        }
        for manager in (
            patch.dict(os.environ, env, clear=True), patch.object(admin_accounts, "DB_PATH", db_path),
            patch.object(connection, "DB_PATH", db_path), patch.object(backup_runtime, "DB_PATH", db_path),
            patch.object(security, "timestamp", side_effect=lambda: self.now),
        ):
            manager.start()
            self.addCleanup(manager.stop)
        self.now = 1_800_000_000
        # One dedicated check exercises production scrypt. Other cases isolate state transitions.
        manager = patch.object(auth, "derive_password", side_effect=lambda p, salt: hashlib.sha256(salt + p.encode()).digest())
        manager.start()
        self.addCleanup(manager.stop)
        with closing(sqlite3.connect(db_path)) as db:
            db.execute("CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT)")
        auth.initialize()
        auth.create_admin("fixture-admin", "202", ADMIN_PASSWORD)

    def signin(self, owner=False, code=""):
        return auth.sign_in("fixture-owner" if owner else "fixture-admin",
                            OWNER_PASSWORD if owner else ADMIN_PASSWORD, code)

    def enroll(self, token, owner=False):
        password = OWNER_PASSWORD if owner else ADMIN_PASSWORD
        self.assertTrue(security.credentials(token, password, "", None, "enroll"))
        secret = security.enrollment_key(token)
        code = security.totp(secret, self.now // 30)
        rotated, codes = security.confirm_enrollment(token, code, None)
        return secret, rotated, codes

    def reader(self, sql, params=()):
        with closing(admin_accounts.connect_admin()) as db:
            return db.execute(sql, params).fetchall()

    def test_password_hash_and_password_only_login(self):
        self.assertIsNotNone(self.signin())
        self.assertIsNotNone(self.signin(owner=True))
        self.assertIsNone(auth.sign_in("fixture-admin", "wrong-password"))
        with patch.object(auth, "derive_password", PRODUCTION_DERIVE):
            auth.reset_owner_password(OWNER_PASSWORD)
            self.assertIsNotNone(self.signin(owner=True))
            self.assertIsNone(auth.sign_in("fixture-owner", "wrong-password"))

    def test_repeat_migration_keeps_accounts_and_password_only_sessions(self):
        token = self.signin()
        with closing(admin_accounts.connect_admin()) as db:
            # Emulate the schema preceding this phase with an existing active session.
            for row in db.execute("SELECT type,name FROM sqlite_schema ORDER BY type").fetchall():
                if row["name"] in SECURITY_OBJECTS:
                    db.execute(f'DROP {row["type"]} IF EXISTS "{row["name"]}"')
            db.commit()
        auth.initialize()
        auth.initialize()
        self.assertEqual(auth.session_account(token)["telegram_id"], 202)
        self.assertFalse(auth.session_account(token)["has_totp"])

    def test_totp_enrollment_verification_and_replay(self):
        original = self.signin()
        self.assertIsNone(security.credentials(original, "wrong", "", None, "enroll"))
        secret, token, _ = self.enroll(original)
        self.assertIsNone(auth.session_account(original))
        self.assertIsNone(security.enrollment_key(token))
        self.assertNotIn(secret, self.reader("SELECT secret_enc FROM account_factors")[0][0])
        self.assertIsNone(self.signin())
        self.assertIsNone(self.signin(code=security.totp(secret, self.now // 30)))
        self.now += 30
        code = security.totp(secret, self.now // 30)
        self.assertIsNotNone(self.signin(code=code))
        self.assertIsNone(self.signin(code=code))

    def test_rfc_totp_vector(self):
        self.assertEqual(security.totp("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", 1), "287082")

    def test_recovery_codes_single_use_and_regeneration(self):
        secret, token, codes = self.enroll(self.signin())
        hashes = {row[0] for row in self.reader("SELECT code_hash FROM account_recovery_codes")}
        self.assertTrue(set(codes).isdisjoint(hashes))
        self.assertIsNotNone(self.signin(code=codes[0]))
        self.assertIsNone(self.signin(code=codes[0]))
        self.now += 30
        rotated, new_codes = security.credentials(token, ADMIN_PASSWORD, security.totp(secret, self.now // 30),
                                                  None, "regenerate")
        self.assertIsNone(auth.session_account(token))
        self.assertIsNone(self.signin(code=codes[1]))
        self.assertIsNotNone(self.signin(code=new_codes[0]))
        self.assertIsNotNone(auth.session_account(rotated))

    def test_disable_requires_password_and_factor(self):
        _, token, codes = self.enroll(self.signin())
        self.assertIsNone(security.credentials(token, "wrong", codes[0], None, "disable"))
        self.assertIsNone(security.credentials(token, ADMIN_PASSWORD, "", None, "disable"))
        rotated = security.credentials(token, ADMIN_PASSWORD, codes[0], None, "disable")
        self.assertIsNone(auth.session_account(token))
        self.assertFalse(auth.session_account(rotated)["has_totp"])
        self.assertIsNotNone(self.signin())

    def test_account_and_ip_throttle_expire(self):
        for _ in range(security.ACCOUNT_ATTEMPTS):
            self.assertIsNone(auth.sign_in("unknown", "wrong", "", "203.0.113.1"))
        with self.assertRaises(security.Throttled):
            auth.sign_in("UNKNOWN", "wrong", "", "203.0.113.2")
        for i in range(security.IP_ATTEMPTS):
            security.rate_limit(f"user-{i}", "203.0.113.3")
        with self.assertRaises(security.Throttled):
            security.rate_limit("different", "203.0.113.3")
        self.now += security.WINDOW_SECONDS
        self.assertIsNone(auth.sign_in("unknown", "wrong", "", "203.0.113.1"))

    def test_proxy_addresses_require_explicit_trust(self):
        request = SimpleNamespace(remote="127.0.0.1", headers=CIMultiDict({"X-Forwarded-For": "203.0.113.1"}))
        self.assertEqual(security_web.peer_ip(request), "127.0.0.1")
        with patch.dict(os.environ, {"ADMIN_TRUSTED_PROXY_IPS": "127.0.0.1"}):
            self.assertEqual(security_web.peer_ip(request), "203.0.113.1")
            request.headers.add("X-Forwarded-For", "203.0.113.2")
            self.assertEqual(security_web.peer_ip(request), "127.0.0.1")

    def test_rotation_revocation_and_expiration(self):
        token, other = self.signin(), self.signin()
        rotated = security.credentials(token, ADMIN_PASSWORD, "", None, "reauthenticate")
        self.assertIsNone(auth.session_account(token))
        self.assertEqual(len(security.sessions(rotated)), 2)
        reference = next(row["reference"] for row in security.sessions(rotated) if not row["current"])
        security.revoke(rotated, reference)
        self.assertIsNone(auth.session_account(other))
        another = self.signin()
        security.revoke(rotated, "others")
        self.assertIsNone(auth.session_account(another))
        self.now += security.SESSION_SECONDS
        self.assertIsNone(auth.session_account(rotated))

    def test_telegram_unlink_deactivation_and_permissions(self):
        owner, token = self.signin(owner=True), self.signin()
        target = auth.session_account(token)["id"]
        owner_id = auth.session_account(owner)["id"]
        self.assertTrue(allows(admin_accounts.telegram_admin(202), "keys"))
        security.set_permissions(owner_id, target, ["support"])
        self.assertIsNone(auth.session_account(token))
        self.assertFalse(allows(admin_accounts.telegram_admin(202), "keys"))
        self.assertTrue(allows(admin_accounts.telegram_admin(202), "support"))
        token = self.signin()
        self.assertTrue(auth.update_admin_telegram(target, ""))
        self.assertIsNone(admin_accounts.telegram_admin(202))
        self.assertIsNotNone(auth.session_account(token))
        auth.update_admin_telegram(target, "202")
        auth.update_admin(target)
        self.assertIsNone(admin_accounts.telegram_admin(202))
        self.assertIsNone(auth.session_account(token))

    def test_optional_owner_policy_restricts_admin_until_enrollment(self):
        owner, admin = self.signin(owner=True), self.signin()
        with self.assertRaises(security.SecurityError):
            security.set_enforcement(auth.session_account(admin)["id"], True)
        security.set_enforcement(auth.session_account(owner)["id"], True)
        self.assertIsNone(auth.session_account(admin))
        token = self.signin()
        self.assertTrue(auth.session_account(token)["totp_required"])
        self.assertFalse(allows(auth.session_account(token), "support"))
        self.assertIsNone(admin_accounts.telegram_admin(202))
        _, rotated, codes = self.enroll(token)
        self.assertTrue(allows(auth.session_account(rotated), "support"))
        self.assertTrue(allows(admin_accounts.telegram_admin(202), "support"))
        with self.assertRaises(security.SecurityError):
            security.credentials(rotated, ADMIN_PASSWORD, codes[0], None, "disable")

    def test_telegram_and_mini_app_share_the_live_permission_policy(self):
        with patch.dict(os.environ, {"BOT_TOKEN": "1234567:synthetic-test-only"}):
            from app import legacy_bot
        owner, admin = self.signin(owner=True), self.signin()
        target = auth.session_account(admin)["id"]
        actor = auth.session_account(owner)["id"]
        event = SimpleNamespace(from_user=SimpleNamespace(id=202))
        self.assertTrue(legacy_bot.callback_admin(event, "payments"))
        security.set_permissions(actor, target, ["support"])
        self.assertFalse(legacy_bot.callback_admin(event, "payments"))
        self.assertTrue(legacy_bot.callback_admin(event, "support"))
        with patch.object(mini_app_web.store, "access_state", return_value=(None, None)):
            self.assertFalse(mini_app_web.customer_state(202)[2])
            self.assertTrue(mini_app_web.customer_state(201)[2])

    def test_security_alert_goes_to_owner_with_cooldown(self):
        for _ in range(5):
            self.assertIsNone(auth.sign_in("unrecognized", "wrong-password"))
        self.assertEqual(security.security_alert_slot(), 201)
        self.assertIsNone(security.security_alert_slot())

    def test_emergency_owner_recovery_revokes_sessions_and_codes(self):
        _, token, codes = self.enroll(self.signin(owner=True), owner=True)
        auth.emergency_owner_recovery()
        self.assertIsNone(auth.session_account(token))
        self.assertFalse(auth.session_account(self.signin(owner=True))["has_totp"])
        self.assertFalse(self.reader("SELECT 1 FROM account_recovery_codes WHERE code_hash = ?", (security.digest(codes[0]),)))
        self.assertTrue(self.reader("SELECT 1 FROM admin_security_events WHERE action='owner_factor_emergency_reset'"))

    def test_direct_http_permissions_csrf_and_recent_factor(self):
        async def checks():
            owner, admin = self.signin(owner=True), self.signin()
            target = auth.session_account(admin)["id"]
            admin_id = auth.session_account(owner)["id"]
            security.set_permissions(admin_id, target, ["support"])
            admin = self.signin()
            app = admin_web.create_app(ORIGIN)
            app.cleanup_ctx.clear()
            async with TestClient(TestServer(app)) as client:
                def headers(token):
                    return {"Cookie": f"{admin_web.COOKIE}={token}", "Origin": ORIGIN}
                async def post(path, token, **fields):
                    return await client.post(path, data=fields, headers=headers(token), allow_redirects=False)
                result = await client.post("/login", headers={"Origin": ORIGIN},
                                           data={"username": "fixture-admin", "password": ADMIN_PASSWORD},
                                           allow_redirects=False)
                self.assertEqual(result.status, 303)
                self.assertTrue(result.cookies[admin_web.COOKIE]["secure"])
                for path in ("/customers", "/customers/issue", "/plans", "/overview", "/accounts", "/restore"):
                    self.assertEqual((await client.get(path, headers=headers(admin))).status, 403)
                self.assertEqual((await post(f"/accounts/{target}/permissions", admin,
                                             csrf=csrf_token({"token": admin}))).status, 403)
                self.assertEqual((await post("/sessions/revoke", admin, csrf="0"*64, session="others")).status, 403)
                result = await client.get("/security", headers=headers(admin))
                self.assertEqual(result.status, 200)
                self.assertEqual(result.headers["Cache-Control"], "no-store")
                csrf = csrf_token({"token": owner})
                result = await post("/security/enroll", owner, csrf=csrf, password=OWNER_PASSWORD)
                self.assertEqual(result.status, 303)
                qr = await client.get("/security/qr", headers=headers(owner))
                self.assertEqual(qr.content_type, "image/png")
                self.assertTrue((await qr.read()).startswith(b"\x89PNG"))
                secret = security.enrollment_key(owner)
                code = security.totp(secret, self.now // 30)
                completed = await post("/security/confirm", owner, csrf=csrf, factor=code)
                self.assertEqual(completed.status, 200)
                owner = completed.cookies[admin_web.COOKIE].value
                self.now += security.RECENT_SECONDS + 30
                self.assertEqual((await post("/security/policy", owner, csrf=csrf_token({"token": owner}),
                                             required="1")).status, 403)
                result = await post("/security/reauthenticate", owner, csrf=csrf_token({"token": owner}),
                                    password=OWNER_PASSWORD, factor=security.totp(secret, self.now // 30))
                self.assertEqual(result.status, 303)
                rotated = result.cookies[admin_web.COOKIE].value
                self.assertIsNone(auth.session_account(owner))
                self.assertEqual((await post("/security/policy", rotated, csrf=csrf_token({"token": rotated}),
                                             required="1")).status, 303)
                self.assertIsNone(auth.session_account(admin))
        asyncio.run(checks())

    def test_pre_factor_backup_can_be_validated_after_migration(self):
        with closing(admin_accounts.connect_admin()) as db:
            for row in db.execute("SELECT type,name FROM sqlite_schema ORDER BY type").fetchall():
                if row["name"] in SECURITY_OBJECTS:
                    db.execute(f'DROP {row["type"]} IF EXISTS "{row["name"]}"')
            db.commit()
        cipher = Fernet(Fernet.generate_key())
        content = backup_archive.create_archive(cipher, "interval")
        auth.initialize()
        with backup_archive.validated_snapshots(content, cipher) as snapshots:
            with closing(sqlite3.connect(snapshots["admin.sqlite3"])) as db:
                self.assertEqual(db.execute("SELECT count(*) FROM account_factors").fetchone()[0], 0)

    def test_restore_keeps_recovery_owner_factor_without_reviving_admin_codes(self):
        _, admin, _ = self.enroll(self.signin())
        _, owner, owner_codes = self.enroll(self.signin(owner=True), owner=True)
        cipher = Fernet(Fernet.generate_key())
        content = backup_archive.create_archive(cipher, "interval")
        fields = "username,password_hash,telegram_id,active,created_at,updated_at"
        owner_row = self.reader(f"SELECT {fields} FROM admin_accounts WHERE role='owner'")[0]
        with backup_archive.validated_snapshots(content, cipher) as snapshots:
            backup_archive.restore_data(snapshots, tuple(owner_row))
        self.assertIsNone(auth.session_account(admin))
        self.assertIsNone(auth.session_account(owner))
        rows = self.reader("""SELECT a.role, c.code_hash FROM account_recovery_codes c
                              JOIN admin_accounts a ON a.id=c.account_id""")
        self.assertEqual(set(tuple(row) for row in rows), {("owner", security.digest(code)) for code in owner_codes})
        self.assertEqual(self.reader("SELECT count(*) FROM account_factors")[0][0], 2)


if __name__ == "__main__":
    unittest.main()
