"""Encrypted SQLite snapshots and validated, atomic replacement of app data."""

from contextlib import closing, contextmanager
from datetime import datetime, timezone
import hashlib
import io
import json
import os
import sqlite3
from pathlib import Path
from tempfile import TemporaryDirectory
from time import monotonic
from zipfile import BadZipFile, ZIP_DEFLATED, ZipFile
import zlib

from cryptography.fernet import Fernet, InvalidToken

from app.database.backup_runtime import BackupError, data_paths
from app.database.security_schema import SECURITY_OBJECTS, migrate_security
from app.services.panel_status import PanelInputError, credential_cipher


ARCHIVE_LIMIT = 49_000_000
RAW_LIMIT = 512 * 1024 * 1024
MANIFEST = "manifest.json"
VERSION = 1


def backup_cipher(key=None):
    secret = os.getenv("BACKUP_ENCRYPTION_KEY", "") if key is None else key
    try:
        return Fernet(secret.strip().encode("ascii"))
    except (ValueError, UnicodeError):
        raise BackupError("A valid Fernet backup encryption key is required.") from None


def readonly(path):
    db = sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=5)
    db.execute("PRAGMA trusted_schema = OFF")
    db.execute("PRAGMA query_only = ON")
    return db


def catalog(db):
    return db.execute("""
        SELECT type, name, tbl_name, sql FROM sqlite_schema
        WHERE substr(name, 1, 7) != 'sqlite_' ORDER BY type, name
    """).fetchall()


def schema_id(db):
    objects = catalog(db)
    if not objects or any(kind not in ("table", "index") or
                          (sql and sql.upper().lstrip().startswith("CREATE VIRTUAL"))
                          for kind, _, _, sql in objects):
        raise BackupError("Unsupported database schema objects.")
    return hashlib.sha256(json.dumps(objects, separators=(",", ":")).encode()).hexdigest()


def validate_db(db):
    if db.execute("PRAGMA integrity_check").fetchall() != [("ok",)] or db.execute(
        "PRAGMA foreign_key_check"
    ).fetchone():
        raise BackupError("A database snapshot failed integrity or foreign-key checks.")


def hash_file(path):
    digest = hashlib.sha256()
    with path.open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def snapshot_database(source_path, snapshot_path):
    with closing(readonly(source_path)) as source:
        if source.execute("PRAGMA page_count").fetchone()[0] * source.execute(
            "PRAGMA page_size"
        ).fetchone()[0] > RAW_LIMIT:
            raise BackupError("A database exceeds the snapshot size limit.")
        # Bound repeated SQLITE_BUSY retries and heavily written database copies.
        deadline = monotonic() + 60

        def progress(status, remaining, total):
            if monotonic() > deadline:
                raise BackupError("SQLite could not finish a snapshot within one minute.")

        with closing(sqlite3.connect(snapshot_path)) as snapshot:
            source.backup(snapshot, pages=256, progress=progress, sleep=0.1)
            snapshot.execute("PRAGMA trusted_schema = OFF")
            if snapshot.execute("PRAGMA journal_mode = DELETE").fetchone()[0] != "delete":
                raise BackupError("Could not finalize the standalone database snapshot.")
            validate_db(snapshot)
            return schema_id(snapshot)


def create_archive(cipher, kind):
    with TemporaryDirectory(prefix="shop-snapshot-") as temporary:
        directory = Path(temporary)
        manifest = {"format": VERSION, "kind": kind, "created_at": datetime.now(timezone.utc).isoformat(),
                    "databases": {}}
        compressed = directory / "snapshot.zip"
        with ZipFile(compressed, "w", compression=ZIP_DEFLATED, compresslevel=5) as archive:
            for name, source in data_paths().items():
                snapshot = directory / name
                schema = snapshot_database(source, snapshot)
                manifest["databases"][name] = {"schema": schema, "sha256": hash_file(snapshot)}
                archive.write(snapshot, name)
            archive.writestr(MANIFEST, json.dumps(manifest, sort_keys=True))
        if compressed.stat().st_size > (ARCHIVE_LIMIT // 4 * 3) - 128:
            raise BackupError("The encrypted archive would exceed Telegram’s upload limit.")
        encrypted = cipher.encrypt(compressed.read_bytes())

    # Validate the exact encrypted bytes that are sent or retained.
    with validated_snapshots(encrypted, cipher):
        return encrypted


@contextmanager
def validated_snapshots(encrypted, cipher):
    if not encrypted or len(encrypted) > ARCHIVE_LIMIT:
        raise BackupError("The encrypted archive is empty or too large.")
    try:
        payload = cipher.decrypt(encrypted)
    except InvalidToken:
        raise BackupError("The archive could not be authenticated with the recovery key.") from None

    with TemporaryDirectory(prefix="shop-restore-") as temporary:
        directory = Path(temporary)
        targets = data_paths()
        extracted = {name: directory / name for name in targets}
        try:
            with ZipFile(io.BytesIO(payload)) as archive:
                names = archive.namelist()
                if sorted(names) != sorted([MANIFEST, *targets]):
                    raise BackupError("The archive must contain only the manifest and two database snapshots.")
                if archive.getinfo(MANIFEST).file_size > 8192:
                    raise BackupError("The archive manifest is too large.")
                manifest = json.loads(archive.read(MANIFEST))
                if not isinstance(manifest, dict) or type(manifest.get("format")) is not int or manifest["format"] != VERSION:
                    raise BackupError("Unsupported backup manifest version.")
                if manifest.get("kind") not in ("interval", "daily", "pre-restore"):
                    raise BackupError("Unsupported backup type.")
                stamp = manifest.get("created_at")
                if not isinstance(stamp, str) or datetime.fromisoformat(stamp).utcoffset() is None:
                    raise BackupError("The archive creation time is invalid.")
                records = manifest.get("databases")
                if not isinstance(records, dict) or records.keys() != targets.keys():
                    raise BackupError("The archive manifest is incomplete.")
                for name, restored in extracted.items():
                    if not isinstance(records[name], dict) or archive.getinfo(name).file_size > RAW_LIMIT:
                        raise BackupError("Invalid database snapshot metadata or size.")
                    with archive.open(name) as source, restored.open("wb") as destination:
                        remaining = RAW_LIMIT
                        for chunk in iter(lambda: source.read(1024 * 1024), b""):
                            remaining -= len(chunk)
                            if remaining < 0:
                                raise BackupError("A database snapshot exceeds the restore size limit.")
                            destination.write(chunk)
                    if hash_file(restored) != records[name].get("sha256"):
                        raise BackupError("A database snapshot checksum does not match.")
                    migrate = False
                    with closing(readonly(targets[name])) as current, closing(readonly(restored)) as incoming:
                        expected = schema_id(current)
                        observed = schema_id(incoming)
                        if records[name].get("schema") != observed:
                            raise BackupError("The database schema does not match its manifest.")
                        if observed != expected:
                            baseline = [entry for entry in catalog(current) if entry[1] not in SECURITY_OBJECTS]
                            if name != "admin.sqlite3" or catalog(incoming) != baseline:
                                raise BackupError("Archive schema differs from this installation.")
                            migrate = True
                        validate_db(incoming)
                    if migrate:
                        with closing(sqlite3.connect(restored)) as upgraded, upgraded:
                            migrate_security(upgraded)
                            if schema_id(upgraded) != expected:
                                raise BackupError("The archived Admin schema could not be upgraded.")
                            validate_db(upgraded)
        except BackupError:
            raise
        except (BadZipFile, zlib.error, EOFError, ValueError, RecursionError,
                sqlite3.Error, NotImplementedError, RuntimeError):
            raise BackupError("The archive contains an unreadable snapshot or manifest.") from None
        yield extracted


def validate_recovery(snapshots):
    """Check for an Owner conflict and verify the original panel credential key."""
    targets = data_paths()
    with closing(readonly(targets["admin.sqlite3"])) as current, closing(
        readonly(snapshots["admin.sqlite3"])
    ) as incoming:
        columns = "username, password_hash, telegram_id, active, created_at, updated_at"
        owner = current.execute(f"SELECT {columns} FROM admin_accounts WHERE role = 'owner' AND active = 1").fetchone()
        incoming_owners = incoming.execute("SELECT id FROM admin_accounts WHERE role = 'owner'").fetchall()
        if owner is None or len(incoming_owners) != 1:
            raise BackupError("An active local recovery Owner and one archived Owner are required.")
        if incoming.execute("""
            SELECT 1 FROM admin_accounts WHERE role = 'admin' AND (username = ? OR telegram_id = ?)
        """, (owner[0], owner[2])).fetchone():
            raise BackupError("The local Owner username or Telegram ID conflicts with an archived Admin.")

    with closing(readonly(snapshots["shop.sqlite3"])) as shop, closing(
        readonly(snapshots["admin.sqlite3"])
    ) as accounts:
        try:
            cipher = credential_cipher()
            encrypted = shop.execute("""
                SELECT password_enc FROM panels WHERE password_enc IS NOT NULL
                UNION ALL SELECT token_enc FROM panel_monitoring
            """)
            for (value,) in encrypted:
                cipher.decrypt(value.encode("ascii"))
            for (value,) in accounts.execute("""SELECT f.secret_enc FROM account_factors f
                    JOIN admin_accounts a ON a.id = f.account_id WHERE a.role = 'admin'"""):
                cipher.decrypt(value.encode("ascii"))
        except (PanelInputError, InvalidToken, UnicodeError, AttributeError):
            raise BackupError("Use the original FERNET_KEY to recover encrypted panel, monitoring and Admin factor settings.") from None
    return owner


def identifier(name):
    return '"' + name.replace('"', '""') + '"'


def replace_tables(db, alias, source, omit=()):
    tables = [name for kind, name, _, _ in catalog(source) if kind == "table"]
    if source.execute("SELECT 1 FROM sqlite_schema WHERE name = 'sqlite_sequence'").fetchone():
        tables.append("sqlite_sequence")
    for name in tables:
        table = identifier(name)
        db.execute(f"DELETE FROM {alias}.{table}")
        if name not in omit:
            rows = source.execute(f"SELECT * FROM {table}")
            params = ", ".join("?" for _ in rows.description)
            db.executemany(f"INSERT INTO {alias}.{table} VALUES ({params})", rows)


def restore_data(snapshots, owner):
    targets = data_paths()
    # Both on-disk databases participate in a single rollback-journal transaction.
    with closing(sqlite3.connect(targets["shop.sqlite3"].as_uri() + "?mode=rw",
                                  uri=True, isolation_level=None, timeout=2)) as db:
        db.execute("PRAGMA trusted_schema = OFF")
        db.execute("ATTACH DATABASE ? AS accounts", (targets["admin.sqlite3"].as_uri() + "?mode=rw",))
        for alias in ("main", "accounts"):
            if db.execute(f"PRAGMA {alias}.journal_mode = DELETE").fetchone()[0] != "delete":
                raise BackupError("Could not enter rollback-journal mode. Stop both services and retry.")
            db.execute(f"PRAGMA {alias}.synchronous = FULL")
        db.execute("PRAGMA foreign_keys = OFF")
        with closing(readonly(snapshots["shop.sqlite3"])) as shop, closing(
            readonly(snapshots["admin.sqlite3"])
        ) as accounts, db:
            db.execute("BEGIN EXCLUSIVE")
            replace_tables(db, "main", shop)
            local_factor = db.execute("""SELECT secret_enc, last_counter FROM accounts.account_factors
                WHERE account_id = (SELECT id FROM accounts.admin_accounts WHERE role = 'owner')""").fetchone()
            local_codes = db.execute("""SELECT code_hash FROM accounts.account_recovery_codes
                WHERE account_id = (SELECT id FROM accounts.admin_accounts WHERE role = 'owner')""").fetchall()
            replace_tables(db, "accounts", accounts, omit=("admin_sessions", "admin_session_security",
                 "factor_enrollments", "admin_auth_limits", "account_recovery_codes"))
            db.execute("""
                UPDATE accounts.admin_accounts
                SET username = ?, password_hash = ?, telegram_id = ?, active = ?, created_at = ?, updated_at = ?
                WHERE role = 'owner'
            """, owner)
            owner_id = db.execute("SELECT id FROM accounts.admin_accounts WHERE role = 'owner'").fetchone()[0]
            db.execute("DELETE FROM accounts.account_factors WHERE account_id = ?", (owner_id,))
            if local_factor:
                db.execute("INSERT INTO accounts.account_factors VALUES (?, ?, ?)", (owner_id, *local_factor))
            db.executemany("INSERT INTO accounts.account_recovery_codes VALUES (?, ?)",
                           ((owner_id, code[0]) for code in local_codes))
            counter = int(datetime.now(timezone.utc).timestamp()) // 30
            db.execute("UPDATE accounts.account_factors SET last_counter = max(last_counter, ?)", (counter,))
            for alias in ("main", "accounts"):
                if db.execute(f"PRAGMA {alias}.integrity_check").fetchall() != [("ok",)] or db.execute(
                    f"PRAGMA {alias}.foreign_key_check"
                ).fetchone():
                    raise BackupError("Restored data failed checks. The transaction was rolled back.")
