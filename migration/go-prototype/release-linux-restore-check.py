#!/usr/bin/env python3
"""Exercise the privileged restore CLI on a new synthetic Linux database pair."""
import json
import os
from pathlib import Path
import pty
import select
import shutil
import sqlite3
import subprocess
import sys
import time


def main():
    target, fixture, app = map(lambda p: Path(p).resolve(), sys.argv[1:4])
    if os.geteuid() != 0 or target.parent != Path("/var/tmp") or not target.name.startswith("hcm-restore-check-"):
        raise SystemExit("Use a new dedicated /var/tmp/hcm-restore-check-* directory")
    if not target.is_dir() or target.stat().st_uid != 0 or target.stat().st_mode & 0o077 or any(target.iterdir()):
        raise SystemExit("Test directory must be empty and private")
    key = json.loads((fixture / "phaseb.json").read_text())["backup_key"]
    for name in ("admin.sqlite3", "shop.sqlite3"):
        shutil.copyfile(fixture / name, target / name)
    def balance():
        with sqlite3.connect(target / "shop.sqlite3") as db:
            return db.execute("SELECT balance FROM users WHERE id=41").fetchone()[0]
    with sqlite3.connect(target / "shop.sqlite3") as db:
        db.execute("UPDATE users SET balance=123 WHERE id=41")
    def restore(archive, prior):
        master, slave = pty.openpty()
        env = dict(os.environ, BACKUP_ENCRYPTION_KEY=key)
        child = subprocess.Popen([str(app), "restore-start", str(target), str(archive), str(prior)],
                                 stdin=slave, stdout=slave, stderr=slave, env=env)
        os.close(slave)
        confirmed = False
        output = b""
        deadline = time.monotonic() + 120
        try:
            while child.poll() is None and time.monotonic() < deadline:
                if select.select([master], [], [], 0.2)[0]:
                    try:
                        output = (output + os.read(master, 4096))[-8192:]
                    except OSError:
                        break
                    if not confirmed and b"Type CONFIRM" in output:
                        os.write(master, b"CONFIRM\n")
                        confirmed = True
            if child.poll() is None:
                child.kill()
            code = child.wait(timeout=10)
            if code or not confirmed:
                raise RuntimeError("Isolated restore CLI failed or confirmation was unavailable")
        finally:
            os.close(master)
            if child.poll() is None:
                child.kill()
                child.wait()
    prior = target / "pre-restore.enc"
    restore(fixture / "backup.enc", prior)
    if not prior.is_file() or balance() != 6000:
        raise RuntimeError("Restored fixture did not match")
    print("PASS confirmed restore and pre-restore archive", flush=True)
    restore(prior, target / "pre-rollback.enc")
    if balance() != 123:
        raise RuntimeError("Rollback fixture did not match")
    print("PASS restore of pre-restore archive", flush=True)
    for name in ("admin.sqlite3", "shop.sqlite3"):
        with sqlite3.connect(target / name) as db:
            if db.execute("PRAGMA integrity_check").fetchone() != ("ok",) or db.execute("PRAGMA foreign_key_check").fetchone():
                raise RuntimeError("Database integrity failed")
    print("PASS database integrity", flush=True)


if __name__ == "__main__":
    main()
