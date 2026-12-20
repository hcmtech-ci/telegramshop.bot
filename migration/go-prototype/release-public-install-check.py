#!/usr/bin/env python3
"""Root-only disposable systemd smoke test of the public installer."""
import base64
import hashlib
import json
import os
from pathlib import Path
import secrets
import socket
import sqlite3
import subprocess
import sys
import time
import urllib.request


def main():
    root, package = map(lambda x: Path(x).resolve(), sys.argv[1:3])
    if os.geteuid() != 0 or root.parent != Path("/var/tmp") or not root.name.startswith("hcm-public-check-"):
        raise SystemExit("Use a new dedicated /var/tmp/hcm-public-check-* directory")
    if not root.is_dir() or root.stat().st_uid != 0 or root.stat().st_mode & 0o022:
        raise SystemExit("Test root must be root-owned and protected")
    pin = hashlib.sha256((package / "release-public.pem").read_bytes()).hexdigest()
    version = json.loads((package / "manifest.json").read_text())["version"]
    def run(args, **kw):
        p = subprocess.run(list(map(str, args)), stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                           text=True, timeout=90, **kw)
        if p.returncode:
            raise RuntimeError("Isolated command failed: " + Path(str(args[0])).name)
        return p.stdout
    def passed(name):
        print(json.dumps({"passed": name}), flush=True)
    run(["sh", package / "install.sh", "--root", root, "--trusted-key-sha256", pin])
    passed("signed public installer")
    app = root / "opt/hcm-go/releases" / version / "hcm"
    data_parent = root / "data-parent"
    data_parent.mkdir(mode=0o700)
    os.chown(data_parent, 65534, 65534)
    data = data_parent / "data"
    password = secrets.token_urlsafe(32)
    run(["runuser", "-u", "nobody", "--", app, "init-databases", "--data-dir", data,
         "--owner", "fixture-owner", "--telegram-id", "901"], input=password + "\n" + password + "\n")
    passed("fresh database bootstrap")
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    env = root / "service.env"
    key = base64.urlsafe_b64encode(secrets.token_bytes(32)).decode()
    values = {"GO_ADMIN_BIND": f"127.0.0.1:{port}", "ADMIN_WEB_ORIGIN": "https://fixture.example.test",
              "ADMIN_DB_PATH": str(data / "admin.sqlite3"), "DB_PATH": str(data / "shop.sqlite3"),
              "FERNET_KEY": key, "GO_ENABLE_TELEGRAM_BOT": "0"}
    fd = os.open(env, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as f:
        f.writelines(f"{k}={v}\n" for k, v in values.items())
    unit = root.name
    started = False
    try:
        run(["systemd-run", "--quiet", "--unit=" + unit, "--property=User=nobody",
             "--property=Group=nogroup", "--property=NoNewPrivileges=yes",
             "--property=ProtectSystem=strict", "--property=ProtectHome=yes",
             "--property=ReadWritePaths=" + str(data_parent), "--property=MemoryMax=256M",
             "--property=CPUQuota=25%", "--property=EnvironmentFile=" + str(env), app, "serve"])
        started = True
        for _ in range(100):
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{port}/health", timeout=1) as response:
                    if response.status in (200, 204):
                        break
            except OSError:
                pass
            time.sleep(0.2)
        else:
            raise RuntimeError("Isolated health check failed")
        passed("installed binary service health")
        start = time.monotonic()
        for _ in range(100):
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/health", timeout=2) as response:
                if response.status != 204:
                    raise RuntimeError("Unexpected health response")
            time.sleep(0.05)
        pid = run(["systemctl", "show", unit, "--property=MainPID", "--value"]).strip()
        status = Path("/proc", pid, "status").read_text().splitlines()
        memory = {line.split(":")[0]: int(line.split()[1]) for line in status
                  if line.startswith(("VmRSS:", "VmHWM:"))}
        print(json.dumps({"health_requests": 100, "elapsed_seconds": round(time.monotonic() - start, 2),
                          "rss_kib": memory.get("VmRSS"), "peak_rss_kib": memory.get("VmHWM")}), flush=True)
    finally:
        if started:
            run(["systemctl", "stop", unit])
            subprocess.run(["systemctl", "reset-failed", unit], capture_output=True)
    for name in ("admin.sqlite3", "shop.sqlite3"):
        with sqlite3.connect(f"file:{data / name}?mode=ro", uri=True) as db:
            if db.execute("PRAGMA integrity_check").fetchone() != ("ok",) or db.execute("PRAGMA foreign_key_check").fetchone():
                raise RuntimeError("Database integrity failed")
    passed("database integrity after stop")


if __name__ == "__main__":
    main()
