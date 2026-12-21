"""Generate synthetic Python SQLite, scrypt, Fernet and backup vectors."""
from contextlib import closing
import hashlib
import io
import json
from pathlib import Path
import sqlite3
import sys
from zipfile import ZipFile

from cryptography.fernet import Fernet


root = Path(sys.argv[1])
root.mkdir()
manifest = {"format": 1, "kind": "interval", "created_at": "2026-12-08T00:00:00+00:00", "databases": {}}
payload = io.BytesIO()
with ZipFile(payload, "w") as archive:
    for name in ("shop.sqlite3", "admin.sqlite3"):
        path = root / name
        with closing(sqlite3.connect(path)) as db, db:
            db.execute("PRAGMA journal_mode=WAL")
            db.execute("CREATE TABLE users(id INTEGER PRIMARY KEY, balance INTEGER)")
            db.execute("INSERT INTO users VALUES(1,2000)")
        archive.write(path, name)
        manifest["databases"][name] = {"sha256": hashlib.sha256(path.read_bytes()).hexdigest()}
    archive.writestr("manifest.json", json.dumps(manifest))
password = "fixture-only"
salt = b"phase-a-fixture!"
digest = hashlib.scrypt(password.encode(), salt=salt, n=2**17, r=8, p=1, maxmem=160*1024**2, dklen=32)
key = Fernet.generate_key()
(root/"vector.json").write_text(json.dumps({"password":password, "hash": f"scrypt-v1:{salt.hex()}:{digest.hex()}",
                                          "key":key.decode(), "token":Fernet(key).encrypt(payload.getvalue()).decode()}))
