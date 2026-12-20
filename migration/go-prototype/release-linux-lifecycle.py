#!/usr/bin/env python3
"""Isolated systemd rehearsal. Run as root only in a new root-owned test directory.

Inputs are root-owned hcm and hcm-release binaries plus hcm-go.service.
No existing unit, service, database or listener is modified.
"""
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
import urllib.error
import urllib.request


def main():
    root = Path(sys.argv[1]).resolve()
    if os.geteuid() != 0 or root.parent != Path("/var/tmp") or not root.name.startswith("hcm-service-check-"):
        raise SystemExit("Require a dedicated root-owned /var/tmp/hcm-service-check-* directory")
    if root.stat().st_uid != 0 or root.stat().st_mode & 0o022:
        raise SystemExit("Test directory must be root-owned and not writable by other users")
    unit = root.name
    private = root / "private"
    private.mkdir(mode=0o700)
    release = private / "releases"
    tool, app = root / "hcm-release", root / "hcm"
    data_parent = private / "data-parent"
    data_parent.mkdir(mode=0o700)
    os.chown(data_parent, 65534, 65534)
    os.chown(private, 65534, 65534)
    data = data_parent / "data"
    envfile = root / "service.env"
    unit_started = False
    results = []

    def run(args, *, user=False, stdin=None, timeout=90):
        command = (["runuser", "-u", "nobody", "--"] if user else []) + list(map(str, args))
        p = subprocess.run(command, input=stdin, text=True, capture_output=True, timeout=timeout)
        if p.returncode:
            raise RuntimeError("command failed: " + str(args[0]).split("/")[-1])
        return p.stdout.strip()

    def step(name):
        results.append(name)
        print(json.dumps({"passed": name}), flush=True)

    def healthy(port):
        for _ in range(100):
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{port}/health", timeout=1) as response:
                    if response.status in (200, 204):
                        return
            except (OSError, urllib.error.URLError):
                pass
            time.sleep(0.2)
        raise RuntimeError("isolated health check timed out")

    def start(port):
        nonlocal unit_started
        state = subprocess.run(["systemctl", "show", "--property=LoadState", "--value", unit],
                               text=True, capture_output=True).stdout.strip()
        if state == "loaded":
            run(["systemctl", "start", unit])
        else:
            run(["systemd-run", "--quiet", "--unit=" + unit,
             "--property=User=nobody", "--property=Group=nogroup",
             "--property=NoNewPrivileges=yes", "--property=ProtectSystem=strict",
             "--property=ProtectHome=yes", "--property=Restart=on-failure",
             "--property=RestartSec=1", "--property=MemoryMax=256M",
             "--property=CPUQuota=25%", "--property=ReadWritePaths=" + str(private),
             "--property=EnvironmentFile=" + str(envfile), str(root / "launch")])
        unit_started = True
        healthy(port)

    def stop():
        nonlocal unit_started
        if unit_started:
            run(["systemctl", "stop", unit])
            unit_started = False
            # A stopped transient unit can remain loaded until garbage collection.
            subprocess.run(["systemctl", "reset-failed", unit], capture_output=True)

    try:
        digest = hashlib.file_digest(app.open("rb"), "sha256").hexdigest()
        run([tool, "keygen", "--private-key", private / "signing", "--public-key", private / "public"], user=True)
        for version in ("v1", "v2"):
            sig = private / (version + ".sig")
            run([tool, "sign", "--version", version, "--artifact", app,
                 "--private-key", private / "signing", "--signature", sig], user=True)
            run([tool, "verify", "--version", version, "--artifact", app,
                 "--public-key", private / "public", "--signature", sig], user=True)
            run([tool, "install", "--root", release, "--version", version, "--artifact", app,
                 "--sha256", digest, "--public-key", private / "public", "--signature", sig], user=True)
        step("signed releases verified and installed")
        run([tool, "activate", "--root", release, "--version", "v1"], user=True)
        password = secrets.token_urlsafe(32)
        run([app, "init-databases", "--data-dir", data, "--owner", "test-owner",
             "--telegram-id", "901"], user=True, stdin=password + "\n" + password + "\n")
        step("fresh database bootstrap")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        key = base64.urlsafe_b64encode(secrets.token_bytes(32)).decode()
        values = {"GO_ADMIN_BIND": f"127.0.0.1:{port}", "ADMIN_WEB_ORIGIN": f"https://fixture.example.test",
                  "ADMIN_DB_PATH": str(data / "admin.sqlite3"), "DB_PATH": str(data / "shop.sqlite3"),
                  "FERNET_KEY": key, "GO_ENABLE_TELEGRAM_BOT": "0"}
        fd = os.open(envfile, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w") as f:
            f.writelines(f"{k}={v}\n" for k, v in values.items())
        launcher = root / "launch"
        with launcher.open("x") as f:
            f.write("#!/bin/sh\nset -eu\nv=$(" + str(tool) + " status --root " + str(release) +
                    ")\nexec " + str(release) + '/releases/"$v"/hcm serve\n')
        launcher.chmod(0o755)
        template = (root / "hcm-go.service").read_text()
        rendered = (template.replace("User=hcm-go", "User=nobody")
                    .replace("Group=hcm-go", "Group=nogroup")
                    .replace("/etc/hcm-go/service.env", str(envfile))
                    .replace("/usr/local/libexec/hcm-go-launch", str(launcher))
                    .replace("/var/lib/hcm-go", str(private))
                    .replace("PrivateTmp=true", "PrivateTmp=false"))
        unit_file = root / (unit + "-verify.service")
        with unit_file.open("x") as f:
            f.write(rendered)
        run(["systemd-analyze", "verify", unit_file])
        step("rendered service unit validation")
        start(port)
        step("isolated systemd startup and health")
        run(["systemctl", "restart", unit])
        healthy(port)
        step("systemd restart and health")
        run(["systemctl", "kill", "--kill-whom=main", "--signal=SIGKILL", unit])
        time.sleep(2)
        healthy(port)
        step("systemd failure recovery")
        stop()
        run([tool, "activate", "--root", release, "--version", "v2"], user=True)
        start(port)
        step("version activation and update startup")
        stop()
        run([tool, "activate", "--root", release, "--version", "v1"], user=True)
        start(port)
        step("rollback startup")
        stop()
        for name in ("shop.sqlite3", "admin.sqlite3"):
            with sqlite3.connect(f"file:{data / name}?mode=ro", uri=True) as db:
                if db.execute("PRAGMA integrity_check").fetchone()[0] != "ok" or db.execute("PRAGMA foreign_key_check").fetchone():
                    raise RuntimeError("database integrity check failed")
        step("database integrity after restart and rollback")
        run([tool, "deactivate", "--root", release], user=True)
        if run([tool, "status", "--root", release], user=True) != "inactive" or not data.is_dir():
            raise RuntimeError("deactivation did not preserve data")
        step("uninstall deactivation preserves data")
    finally:
        stop()
    print(json.dumps({"complete": True, "host_reboot_tested": False}), flush=True)


if __name__ == "__main__":
    main()
