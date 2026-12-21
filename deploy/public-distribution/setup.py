#!/usr/bin/env python3
"""Interactive, fresh-only native Linux HCM installation. Secrets never enter argv."""
import argparse
import base64
import warnings
import getpass
import hashlib
import importlib.util
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request

BASE = Path(__file__).resolve().parent
CONFIG = Path("/etc/hcm-go")
DATA = Path("/var/lib/hcm-go")
QUEUE = Path("/var/lib/hcm-update-queue")
STATUS = Path("/var/lib/hcm-update-status")
BACKUPS = Path("/var/lib/hcm-update-backups")
HTTPS_DATA = Path("/var/lib/hcm-https")
UNIT = Path("/etc/systemd/system")
LIB = Path("/usr/local/libexec")
RELEASE = Path("/opt/hcm-go")
CLI = Path("/usr/local/bin/hcm")
BIND = "127.0.0.1:8099"
PIN = "3ebc0c418e34b99bb895e7090b01fc019f3031d2761977a9457110f1e1d7415c"
REPO = re.compile(r"[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}")
DOMAIN = re.compile(r"(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?")
OWNER = re.compile(r"[a-z0-9_.-]{3,64}")
TOKEN = re.compile(r"[0-9]{5,16}:[A-Za-z0-9_-]{20,100}")

class SetupError(Exception):
    pass

def command(*args, data=None, timeout=120, env=None):
    try:
        p = subprocess.run(list(map(str, args)), input=data, stdout=subprocess.PIPE,
                           stderr=subprocess.PIPE, timeout=timeout, check=False, env=env)
    except (OSError, subprocess.TimeoutExpired):
        raise SetupError("A required system command could not complete.") from None
    if p.returncode:
        raise SetupError("System command failed: " + Path(str(args[0])).name)
    return p.stdout

def write_new(path, content, mode=0o600):
    path.parent.mkdir(parents=True, exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0), mode)
    with os.fdopen(fd, "wb") as f:
        if hasattr(os, "fchmod"):
            os.fchmod(f.fileno(), mode)
        f.write(content if isinstance(content, bytes) else content.encode())
        f.flush()
        os.fsync(f.fileno())

def secure_prompt(prompt):
    with warnings.catch_warnings():
        warnings.simplefilter("error", getpass.GetPassWarning)
        try:
            return getpass.getpass(prompt)
        except getpass.GetPassWarning:
            raise SetupError("A private terminal is required for secret entry.") from None

def ask(label, valid, secret=False, default=None):
    while True:
        prompt = label + (" [" + default + "]" if default is not None else "") + ": "
        value = secure_prompt(prompt) if secret else input(prompt).strip()
        if not value and default is not None:
            value = default
        if valid(value):
            return value
        print("Invalid value. Please retry.", file=sys.stderr)

def yes(label):
    return ask(label + " (yes/no)", lambda s: s in ("yes", "no"), default="no") == "yes"

def available(port):
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.bind(("0.0.0.0", port))
        if socket.has_ipv6:
            with socket.socket(socket.AF_INET6, socket.SOCK_STREAM) as s:
                s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
                s.bind(("::", port))
        return True
    except OSError:
        return False

def preflight(managed):
    if sys.platform != "linux" or os.geteuid() != 0:
        raise SetupError("Run as root on a supported Linux system.")
    if not Path("/run/systemd/system").is_dir():
        raise SetupError("A running systemd host is required. Use the container guide on other hosts.")
    for tool in ("python3", "openssl", "systemctl", "systemd-analyze", "useradd", "runuser", "chown"):
        if not shutil.which(tool):
            raise SetupError("Missing prerequisite: " + tool)
    if managed and not Path("/usr/bin/caddy").is_file():
        raise SetupError("Install the distribution Caddy package first, or select an existing HTTPS proxy.")
    if managed and not all(available(p) for p in (80, 443)):
        raise SetupError("Ports 80/443 are occupied. Select an existing HTTPS proxy; no listeners were changed.")
    if not available(8099):
        raise SetupError("Loopback port 8099 is occupied. Resolve the conflict before installing.")

def verify(pin):
    if pin.lower() != PIN:
        raise SetupError("Fingerprint differs from the pinned production identity.")
    key = BASE / "release-public.pem"
    manifest = BASE / "manifest.json"
    signature = BASE / "manifest.sig"
    for p in (key, manifest, signature):
        if p.is_symlink() or not p.is_file():
            raise SetupError("Invalid release file.")
    if hashlib.sha256(key.read_bytes()).hexdigest() != pin.lower():
        raise SetupError("Public key fingerprint mismatch.")
    command("openssl", "pkeyutl", "-verify", "-pubin", "-inkey", key, "-rawin",
            "-in", manifest, "-sigfile", signature)
    try:
        m = json.loads(manifest.read_text(encoding="utf-8"))
        if not isinstance(m["files"], dict) or not {"setup.py", "manage.py", "hcm", "hcm-release",
                "hcm-update-worker.py", "hcm-update.service", "hcm-update.path"} <= set(m["files"]):
            raise ValueError()
        for name, digest in m["files"].items():
            if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]*", name) or not re.fullmatch(r"[a-f0-9]{64}", digest):
                raise ValueError()
            path = BASE / name
            if path.is_symlink() or not path.is_file():
                raise ValueError()
            h = hashlib.sha256()
            with path.open("rb") as f:
                for block in iter(lambda: f.read(1048576), b""):
                    h.update(block)
            if h.hexdigest() != digest:
                raise ValueError()
    except (KeyError, ValueError, OSError, TypeError):
        raise SetupError("Release contents failed verification.") from None
    # The signed management helper performs architecture and complete manifest checks.
    command(sys.executable, "-B", BASE / "manage.py", "verify", "--trusted-key-sha256", pin)

def fresh_paths(managed):
    paths = [CONFIG, DATA, QUEUE, STATUS, BACKUPS, RELEASE,
             Path("/usr/local/bin/hcm-release"), CLI, LIB / "hcm-manager.py", LIB / "hcm-go-launch", LIB / "hcm-update-worker.py",
             UNIT / "hcm-go.service", UNIT / "hcm-go.service.d", UNIT / "hcm-update.service",
             UNIT / "hcm-update.path", UNIT / "hcm-https.service"]
    if managed:
        paths += [HTTPS_DATA, CONFIG / "Caddyfile", UNIT / "hcm-https.service"]
    for p in paths:
        if p.exists() or p.is_symlink() or p.resolve() != p:
            raise SetupError("Existing installation path: " + str(p) + ". Use the recovery guide.")
    for unit in ("hcm-go.service", "hcm-update.service", "hcm-update.path", "hcm-https.service"):
        state = command("systemctl", "show", "--property=LoadState", "--value", unit).strip()
        if state != b"not-found":
            raise SetupError("Existing systemd unit: " + unit + ". Inspect it before installing.")
    import pwd
    for name in (["hcm-go", "hcm-https"] if managed else ["hcm-go"]):
        try:
            pwd.getpwnam(name)
        except KeyError:
            continue
        raise SetupError("Existing service account: " + name + ". Inspect it before installing.")

def owner_dir(path, user, mode):
    import pwd
    entry = pwd.getpwnam(user)
    path.mkdir(mode=mode, parents=True, exist_ok=False)
    os.chown(path, entry.pw_uid, entry.pw_gid)
    path.chmod(mode)

def env_bytes(values):
    # All values are validated or generated. Refuse systemd EnvironmentFile metacharacters.
    if any(not re.fullmatch(r"[A-Za-z0-9_./:=-]+", v) for v in values.values()):
        raise SetupError("Invalid configuration value.")
    return "".join(k + "=" + v + "\n" for k, v in values.items()).encode()

def caddyfile(admin, mini):
    return f"""{{
    admin off
}}
{admin} {{
    reverse_proxy 127.0.0.1:8099
}}
{mini} {{
    @mini path /mini /mini/* /api/mini/*
    handle @mini {{
        reverse_proxy 127.0.0.1:8099
    }}
    handle {{
        respond 404
    }}
}}
"""

HTTPS_UNIT = """[Unit]
Description=Dedicated HCM HTTPS ingress
After=network-online.target
Wants=network-online.target
[Service]
User=hcm-https
Group=hcm-https
Environment=XDG_DATA_HOME=/var/lib/hcm-https/data
Environment=XDG_CONFIG_HOME=/var/lib/hcm-https/config
ExecStart=/usr/bin/caddy run --config /etc/hcm-go/Caddyfile --adapter caddyfile
Restart=on-failure
RestartSec=5
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/hcm-https
UMask=0077
[Install]
WantedBy=multi-user.target
"""

def health(url, seconds):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            with opener.open(url, timeout=4) as response:
                if response.geturl() != url:
                    raise ValueError("Unexpected redirect")
                if url.endswith("/health") and response.status == 204:
                    return
                if url.endswith("/mini/") and response.status == 200 and b"HCM VPN Service" in response.read(65536):
                    return
        except (OSError, urllib.error.URLError, ValueError):
            pass
        time.sleep(2)
    raise SetupError("Health or TLS verification failed for " + url + ".")

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


def telegram_preflight(token, polling):
    if not TOKEN.fullmatch(token):
        raise SetupError("Telegram bot token format is invalid.")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())

    def query(method):
        # Never include the request URL or raw exception in diagnostics.
        try:
            req = urllib.request.Request("https://api.telegram.org/bot" + token + "/" + method,
                                         data=b"{}", headers={"Content-Type": "application/json"})
            with opener.open(req, timeout=12) as response:
                payload = json.loads(response.read(65536))
            if not isinstance(payload, dict) or payload.get("ok") is not True or not isinstance(payload.get("result"), dict):
                raise ValueError()
            return payload["result"]
        except urllib.error.HTTPError as exc:
            raise SetupError("Telegram " + method + " failed (HTTP " + str(exc.code) + "). Check token and connectivity.") from None
        except (OSError, ValueError, TypeError):
            raise SetupError("Telegram " + method + " failed. Check outbound DNS, HTTPS and Telegram access.") from None

    result = query("getMe")
    if result.get("is_bot") is not True or type(result.get("id")) is not int or result["id"] <= 0:
        raise SetupError("Telegram token does not identify a valid bot.")
    if polling:
        webhook = query("getWebhookInfo")
        if not isinstance(webhook.get("url"), str):
            raise SetupError("Telegram webhook status could not be verified.")
        if webhook["url"]:
            raise SetupError("Telegram webhook is configured. Resolve it separately or disable polling; no webhook was changed.")
    print("Telegram bot token verified. Live polling still requires a /start test.")


def progress(percent, message):
    print(f"[{percent}%] {message}", flush=True)


def install(pin, admin, mini, repo, username, telegram_id, password, token, polling, managed):
    progress(0, "Checking installation prerequisites")
    fresh_paths(managed)
    telegram_preflight(token, polling)
    os.umask(0o022)
    # Retain all partial files on failure. Stop only units started by this invocation.
    started = []
    enabled = []
    try:
        command("useradd", "--system", "--user-group", "--no-create-home", "--shell", "/usr/sbin/nologin", "hcm-go")
        owner_dir(DATA, "hcm-go", 0o700)
        owner_dir(QUEUE, "hcm-go", 0o700)
        STATUS.mkdir(mode=0o755)
        STATUS.chmod(0o755)
        BACKUPS.mkdir(mode=0o700)
        write_new(STATUS / "status.json", '{"state":"idle"}\n', 0o644)
        CONFIG.mkdir(mode=0o755)
        CONFIG.chmod(0o755)
        write_new(CONFIG / "release-public.pem", (BASE / "release-public.pem").read_bytes(), 0o644)
        values = dict(GO_ADMIN_BIND=BIND, ADMIN_WEB_ORIGIN="https://" + admin,
                      MINI_APP_ORIGIN="https://" + mini, GO_TRUSTED_PROXIES="127.0.0.1", ADMIN_DB_PATH=str(DATA / "data/admin.sqlite3"),
                      DB_PATH=str(DATA / "data/shop.sqlite3"), FERNET_KEY=base64.urlsafe_b64encode(secrets.token_bytes(32)).decode("ascii"),
                      BACKUP_ENCRYPTION_KEY=base64.urlsafe_b64encode(secrets.token_bytes(32)).decode("ascii"), BOT_TOKEN=token,
                      GO_ENABLE_FINANCE="1", GO_ENABLE_TELEGRAM_BOT="1" if polling else "0",
                      HCM_PUBLIC_RELEASE_REPO=repo, HCM_RELEASE_PUBLIC_KEY=str(CONFIG / "release-public.pem"),
                      HCM_RELEASE_KEY_SHA256=pin.lower(), HCM_UPDATE_QUEUE_DIR=str(QUEUE),
                      HCM_UPDATE_STATUS_FILE=str(STATUS / "status.json"),
                      HCM_UPDATE_HEALTH_URL="http://" + BIND + "/health")
        progress(20, "Service account and directories prepared")
        write_new(CONFIG / "service.env", env_bytes(values))
        command(sys.executable, "-B", BASE / "manage.py", "install", "--trusted-key-sha256", pin)
        app = (RELEASE / "releases") / json.loads((BASE / "manifest.json").read_text())["version"] / "hcm"
        # Retain the signed installer for repair and verification without a network dependency.
        archive = RELEASE / "installer"
        archive.mkdir(mode=0o700)
        manifest = json.loads((BASE / "manifest.json").read_text())
        for name in sorted(set(manifest["files"]) | {"manifest.json", "manifest.sig"}):
            write_new(archive / name, (BASE / name).read_bytes(), 0o700 if name in
                      {"hcm", "hcm-release", "install.sh", "update.sh", "rollback.sh", "hcm-cli.sh"} else 0o600)
        write_new(LIB / "hcm-manager.py", (BASE / "hcm-manager.py").read_bytes(), 0o755)
        write_new(CLI, (BASE / "hcm-cli.sh").read_bytes(), 0o755)
        progress(40, "Signed application and management CLI installed")
        command("runuser", "-u", "hcm-go", "--", app, "init-databases", "--data-dir", DATA / "data",
                "--owner", username, "--telegram-id", telegram_id,
                data=(password + "\n" + password + "\n").encode(), timeout=300)
        # Create and verify the initial coordinated encrypted backup before starting writers.
        command(app, "release-backup", DATA / "data", BACKUPS / "initial.backup.enc",
                CONFIG / "service.env", timeout=300,
                env={"PATH": "/usr/sbin:/usr/bin:/sbin:/bin",
                     "BACKUP_ENCRYPTION_KEY": values["BACKUP_ENCRYPTION_KEY"]})
        progress(60, "Databases initialized and encrypted backup created")
        for src, dest, mode in (("hcm-update-worker.py", LIB / "hcm-update-worker.py", 0o755),
                                ("hcm-update.service", UNIT / "hcm-update.service", 0o644),
                                ("hcm-update.path", UNIT / "hcm-update.path", 0o644)):
            write_new(dest, (BASE / src).read_bytes(), mode)
        write_new(UNIT / "hcm-go.service.d" / "installer.conf",
                  "[Service]\nReadWritePaths=" + str(QUEUE) + "\n")
        if managed:
            command("useradd", "--system", "--user-group", "--no-create-home", "--shell", "/usr/sbin/nologin", "hcm-https")
            owner_dir(HTTPS_DATA, "hcm-https", 0o700)
            write_new(CONFIG / "Caddyfile", caddyfile(admin, mini), 0o644)
            write_new(UNIT / "hcm-https.service", HTTPS_UNIT, 0o644)
            command("/usr/bin/caddy", "validate", "--config", CONFIG / "Caddyfile", "--adapter", "caddyfile")
        command("systemd-analyze", "verify", UNIT / "hcm-go.service", UNIT / "hcm-update.service",
                UNIT / "hcm-update.path", *([UNIT / "hcm-https.service"] if managed else []))
        command("systemctl", "daemon-reload")
        for unit in ["hcm-go.service"] + (["hcm-https.service"] if managed else []):
            started.append(unit)
            command("systemctl", "start", unit)
        progress(80, "Services started, checking backend and HTTPS")
        health("http://" + BIND + "/health", 30)
        health("https://" + admin + "/health", 300)
        # Mini host intentionally has no /health route. Check its real public entry point.
        health("https://" + mini + "/mini/", 30)
        for unit in ["hcm-go.service", "hcm-update.path"] + (["hcm-https.service"] if managed else []):
            enabled.append(unit)
            command("systemctl", "enable", "--now", unit)
        progress(100, "Installation and health checks complete")
    except (SetupError, OSError, ValueError, KeyboardInterrupt) as exc:
        for unit in reversed(enabled):
            try: command("systemctl", "disable", unit)
            except SetupError: pass
        for unit in reversed(started):
            try: command("systemctl", "stop", unit)
            except SetupError: pass
        reason = str(exc) if isinstance(exc, SetupError) else "Input, filesystem or system error."
        raise SetupError("Installation stopped: " + reason + " Newly created files and databases are retained for inspection. Follow the recovery guide.") from None

def main():
    p = argparse.ArgumentParser()
    p.add_argument("--trusted-key-sha256", required=True)
    p.add_argument("--check", action="store_true", help="Verify release and basic prerequisites only")
    a = p.parse_args()
    verify(a.trusted_key_sha256)
    if a.check:
        preflight(False)
        print("Signature and basic prerequisites verified.")
        return
    if not sys.stdin.isatty():
        raise SetupError("Use a private interactive terminal; secret prompts cannot be piped.")
    preflight(False)
    managed = yes("Use a dedicated Caddy HTTPS service on free ports 80/443")
    preflight(managed)
    fresh_paths(managed)
    admin = ask("Admin hostname (e.g. admin.example.com)", lambda s: bool(DOMAIN.fullmatch(s)))
    mini = ask("Separate Mini App hostname", lambda s: bool(DOMAIN.fullmatch(s)) and s != admin)
    repo = ask("Public GitHub release repository (owner/repo)", lambda s: bool(REPO.fullmatch(s)) and ".." not in s)
    username = ask("Owner username", lambda s: bool(OWNER.fullmatch(s)))
    telegram_id = ask("Verified Owner Telegram numeric ID", lambda s: s.isascii() and s.isdigit() and 0 < int(s) < 2**63)
    while True:
        password = ask("Owner password (at least 15 characters)", lambda s: 15 <= len(s) <= 128 and "\n" not in s and "\r" not in s, secret=True)
        if secure_prompt("Confirm Owner password: ") == password:
            break
        print("Passwords did not match. Retry the password.", file=sys.stderr)
    token = ask("Dedicated Telegram bot token", lambda s: bool(TOKEN.fullmatch(s)), secret=True)
    polling = yes("Enable Telegram polling now (only if this bot has no other consumer)")
    if not managed:
        print("Configure your existing trusted HTTPS proxy for both hostnames to 127.0.0.1:8099.")
        print("Restrict the Mini App host to /mini, /mini/* and /api/mini/*; preserve Host and Origin.")
        print("The installer will verify both public HTTPS endpoints before enabling startup.")
    print("Fresh installation only. No existing database will be replaced.")
    if not yes("Install HCM Manager on this host"):
        print("Cancelled. No changes made.")
        return
    install(a.trusted_key_sha256.lower(), admin, mini, repo, username, telegram_id, password, token, polling, managed)
    print("VPS-side installation and HTTPS health checks passed. Admin: https://" + admin + "/console/")
    print("Owner username: " + username)
    print("Sign in with the password you entered during setup.")
    print("Mini App: https://" + mini + "/mini/")
    print("Verify both URLs from an independent network. Public access is not yet confirmed.")
    print("Save both encryption keys from /etc/hcm-go/service.env to your offline secret vault.")
    print("Telegram polling is " + ("enabled; send /start to confirm." if polling else "disabled."))

if __name__ == "__main__":
    try:
        main()
    except (SetupError, ValueError, OSError, EOFError, KeyboardInterrupt) as exc:
        print("Setup stopped: " + (str(exc) if isinstance(exc, SetupError) else "Input or system error."), file=sys.stderr)
        sys.exit(1)
