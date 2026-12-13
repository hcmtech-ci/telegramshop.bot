"""Only creates a new synthetic fixture directory; never loads a checkout .env."""
from contextlib import closing
from datetime import datetime, timezone
import gc
import hashlib
import io
import json
import os
from pathlib import Path
import sys
from zipfile import ZipFile

from cryptography.fernet import Fernet
import dotenv


def main():
    root = Path(sys.argv[1]).resolve()
    root.mkdir()
    dotenv.load_dotenv = lambda *a, **kw: False
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
    key, backup_key = Fernet.generate_key(), Fernet.generate_key()
    os.environ.update(DB_PATH=str(root / "shop.sqlite3"), ADMIN_DB_PATH=str(root / "admin.sqlite3"),
                      BOT_TOKEN="1234567:synthetic-phase-b", OWNER_USERNAME="fixture-owner",
                      OWNER_PASSWORD="fixture-only-owner", OWNER_TELEGRAM_ID="901",
                      FERNET_KEY=key.decode(), BACKUP_DIR=str(root / "backups"))
    from app import legacy_bot
    from app.database.connection import connect
    from app.database.admin_accounts import connect_admin
    from app.database.support import record_incoming
    from app.services import admin_auth, auth_security, backup_archive

    stamp = datetime.now(timezone.utc).isoformat()
    legacy_bot.init_db()
    legacy_bot.init_db()
    admin_auth.initialize()
    admin_auth.initialize()
    admin_auth.create_admin("fixture-admin", "902", "fixture-only-admin")
    crypto = Fernet(key)
    def encrypt(value):
        return crypto.encrypt(value.encode()).decode()
    with closing(connect()) as db, db:
        db.execute("INSERT INTO users(id,name,username,balance,created) VALUES(41,'Fixture Customer','sample_customer',6000,?)", (stamp,))
        db.execute("INSERT INTO ledger(user_id,delta,note,created) VALUES(41,6000,'sample',?)", (stamp,))
        db.execute("INSERT INTO topups(user_id,amount,status,created) VALUES(41,6000,'approved',?)", (stamp,))
        db.execute("INSERT INTO panels(id,name,base_url,username,password_enc,share_host,created) VALUES(7,'Fixture Panel','https://panel.invalid','sample',?,'vpn.invalid',?)",
                   (encrypt("synthetic-panel-password"), stamp))
        db.execute("""INSERT INTO panel_monitoring(
                       panel_id,endpoint,token_enc,token_hash,alerts_enabled,cpu_limit,memory_limit,disk_limit,
                       cooldown_minutes,version,poll_interval_sec,failure_threshold)
                   VALUES(7,'https://monitor.invalid',?,?,0,90,90,90,30,1,20,3)""",
                   (encrypt("synthetic-monitor-token"), hashlib.sha256(b"synthetic-monitor-token").hexdigest()))
        db.execute("INSERT INTO shop_plans(id,name,quota_gb,validity_days,price_mmk,device_limit) VALUES(9,'Fixture Plan','12',30,3000,2)")
        db.execute("INSERT INTO kbzpay_accounts(name,account_number,instructions,qr_png) VALUES('Fixture KBZPay','000000000','sample',?)", (b"synthetic-qr-bytes",))
        info = json.dumps({"email":"fixture-client","uuid":"00000000-0000-4000-8000-000000000001","sub_id":"fixture-sub","uri":"vless://synthetic"})
        db.execute("""INSERT INTO orders(id,user_id,plan,status,amount,panel_id,inbound_id,client_info,created,plan_id)
                      VALUES(11,41,'Fixture Plan','completed',3000,7,13,?,?,9)""", (info, stamp))
        db.execute("""INSERT INTO key_renewals(key_kind,key_id,user_id,panel_id,inbound_id,client_email,plan_id,
                      plan_name,purchased_bytes,duration_days,price_mmk,created_at)
                      VALUES('o',11,41,7,13,'fixture-client',9,'Fixture Plan',12884901888,30,3000,?)""", (stamp,))
    record_incoming(41, 101, stamp, "photo", "sample attachment", "synthetic-file-id")
    recovery_code = "111111-222222-333333-444444"
    with closing(connect_admin()) as db, db:
        admin = db.execute("SELECT id FROM admin_accounts WHERE role='admin'").fetchone()[0]
        db.execute("INSERT INTO account_factors VALUES(?,?,-1)", (admin, encrypt("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ")))
        db.execute("INSERT INTO account_recovery_codes VALUES(?,?)", (admin, auth_security.digest(recovery_code)))
        db.execute("INSERT INTO admin_denied_permissions VALUES(?,'wallet')", (admin,))
    archive_cipher = Fernet(backup_key)
    blob = backup_archive.create_archive(archive_cipher, "interval")
    (root / "backup.enc").write_bytes(blob)
    with ZipFile(io.BytesIO(archive_cipher.decrypt(blob))) as archive:
        metadata = json.loads(archive.read("manifest.json"))
    hostile = io.BytesIO()
    with ZipFile(hostile, "w") as archive:
        archive.writestr("../outside", "synthetic")
        archive.writestr("manifest.json", json.dumps(metadata))
        archive.writestr("shop.sqlite3", "invalid")
    (root / "hostile.enc").write_bytes(archive_cipher.encrypt(hostile.getvalue()))
    (root / "phaseb.json").write_text(json.dumps({
        "key": key.decode(), "backup_key": backup_key.decode(), "recovery_code": recovery_code,
        "schemas": {name: record["schema"] for name, record in metadata["databases"].items()},
    }), encoding="utf-8")
    with closing(connect()) as db, db:
        db.execute("UPDATE users SET balance=17 WHERE id=41")
    gc.collect()  # Release connections held by completed legacy migration cursors before offline restore.
    with backup_archive.validated_snapshots(blob, archive_cipher) as snapshots:
        owner = backup_archive.validate_recovery(snapshots)
        backup_archive.restore_data(snapshots, owner)
    with closing(connect()) as db:
        assert db.execute("SELECT balance FROM users WHERE id=41").fetchone()[0] == 6000
        assert db.execute("SELECT delta FROM ledger WHERE user_id=41").fetchone()[0] == 6000
        assert db.execute("SELECT panel_id,inbound_id FROM orders WHERE id=11").fetchone()[:] == (7, 13)
    # Restore intentionally clears the archived Admin recovery codes. Recreate the fixture code
    # for the later Go single-use test without changing the encrypted archive.
    with closing(connect_admin()) as db, db:
        db.execute("INSERT INTO account_recovery_codes VALUES(?,?)", (admin, auth_security.digest(recovery_code)))
        db.execute("UPDATE account_factors SET last_counter=-1 WHERE account_id=?", (admin,))
    print("PASS Python-schema encrypted backup and isolated restore rehearsal")


if __name__ == "__main__":
    main()
