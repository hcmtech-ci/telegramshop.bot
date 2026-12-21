#!/usr/bin/env python3
"""Root-owned, opt-in Linux worker. Never execute downloaded scripts."""
import fcntl
import hashlib
import json
import os
import platform
import re
import shutil
import sqlite3
import subprocess
import tempfile
import time
import urllib.parse
import urllib.request
from pathlib import Path

VERSION = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)_hcm")
HOSTS = {"api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"}
ROOT = Path("/opt/hcm-go")
QUEUE = Path("/var/lib/hcm-update-queue/request.json")
STATUS = Path("/var/lib/hcm-update-status/status.json")
BACKUPS = Path("/var/lib/hcm-update-backups")
TOOL = "/usr/local/bin/hcm-release"
SERVICE = "hcm-go.service"
terminal_written = False
authorized_version = ""

def version_tuple(value):
    m = VERSION.fullmatch(value)
    if not m or len(value) > 64:
        raise ValueError("Invalid version")
    return tuple(map(int, m.groups()))

def run(*args):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          text=True, timeout=120).stdout.strip()

def allowed(url):
    u = urllib.parse.urlsplit(url)
    return u.scheme == "https" and u.hostname in HOSTS and not u.username and u.port in (None, 443)

class Redirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if not allowed(newurl):
            raise ValueError("Untrusted redirect")
        return super().redirect_request(req, fp, code, msg, headers, newurl)

def fetch(url, limit):
    if not allowed(url):
        raise ValueError("Untrusted URL")
    req = urllib.request.Request(url, headers={"User-Agent": "HCM-Update-Worker"})
    with urllib.request.build_opener(Redirect()).open(req, timeout=30) as response:
        raw = response.read(limit + 1)
    if len(raw) > limit:
        raise ValueError("Download exceeds limit")
    return raw

def digest(raw):
    return hashlib.sha256(raw).hexdigest()

def status(state, version="", previous="", message=""):
    global terminal_written
    record = dict(state=state, version=version, previous=previous, message=message, at=int(time.time()))
    data = json.dumps(record)
    fd, name = tempfile.mkstemp(dir=STATUS.parent)
    try:
        with os.fdopen(fd, "w") as f:
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
        os.chmod(name, 0o644)
        os.replace(name, STATUS)
        if state in ("completed", "rolled_back", "failed", "recovery_required"):
            history_path = STATUS.parent / "history.jsonl"
            with history_path.open("a", encoding="utf-8") as history:
                history.write(data + "\n")
            os.chmod(history_path, 0o644)
            terminal_written = True
    finally:
        if os.path.exists(name):
            os.unlink(name)

def recovery_paths():
    return STATUS.parent / "recovery.json", STATUS.parent / "recovery-required.json"

def sync_directory(path):
    if os.name == "nt":
        return  # Worker runs on Linux; Windows unit tests cannot fsync directories.
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_DIRECTORY", 0))
    try:
        os.fsync(fd)
    finally:
        os.close(fd)

def write_recovery(version, previous, schema, rollback_target=""):
    journal, blocked = recovery_paths()
    if journal.exists() or blocked.exists():
        raise ValueError("Recovery review required")
    fd, name = tempfile.mkstemp(dir=STATUS.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            json.dump(dict(version=version, previous=previous, schema=schema, rollback_target=rollback_target), f)
            f.flush()
            os.fsync(f.fileno())
        os.replace(name, journal)
        sync_directory(STATUS.parent)
    finally:
        if os.path.exists(name):
            os.unlink(name)

def clear_recovery():
    journal, _ = recovery_paths()
    journal.unlink(missing_ok=True)
    sync_directory(STATUS.parent)

def recover_interrupted():
    # A durable journal precedes every service stop. Never resubmit the job.
    journal, blocked = recovery_paths()
    if blocked.exists():
        status("recovery_required", message="Operator recovery review required")
        return True
    if not journal.exists():
        return False
    version = previous = ""
    try:
        record = json.loads(journal.read_text(encoding="utf-8"))
        version, previous, schema = record["version"], record["previous"], record["schema"]
        rollback_target = record.get("rollback_target", "")
        if rollback_target:
            version_tuple(rollback_target)
        version_tuple(version)
        version_tuple(previous)
        if not re.fullmatch(r"[0-9]+,[0-9]+", schema) or db_versions() != schema:
            raise ValueError("Schema mismatch")
        old = ROOT / "releases" / previous / "hcm"
        if run("runuser", "-u", "hcm-go", "--", str(old), "--version") != previous:
            raise ValueError("Previous release mismatch")
        if run("runuser", "-u", "hcm-go", "--", str(old), "--schema-versions") != schema:
            raise ValueError("Previous schema mismatch")
        run("systemctl", "stop", SERVICE)
        run(TOOL, "activate", "--root", str(ROOT), "--version", previous)
        run("systemctl", "start", SERVICE)
        if not healthy():
            raise ValueError("Previous health check failed")
        status("rolled_back", previous, rollback_target, "Interrupted update recovered; service health verified")
        clear_recovery()
    except Exception:
        os.replace(journal, blocked)
        sync_directory(STATUS.parent)
        status("recovery_required", version, previous, "Interrupted update requires operator review; preserve backups")
    return True

def verify_package(version, work):
    repo = os.environ.get("HCM_PUBLIC_RELEASE_REPO", "")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}", repo):
        raise ValueError("Release repository is not configured")
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
    if not arch:
        raise ValueError("Unsupported architecture")
    release = json.loads(fetch("https://api.github.com/repos/" + repo + "/releases/tags/" + version, 2 << 20))
    if release["tag_name"] != version or release["draft"] or release["prerelease"]:
        raise ValueError("Only published stable releases are enabled")
    assets = {a["name"]: a["browser_download_url"] for a in release["assets"]}
    prefix = "manifest-linux-" + arch
    manifest = fetch(assets[prefix + ".json"], 1 << 20)
    signature = fetch(assets[prefix + ".sig"], 1024)
    key = Path(os.environ["HCM_RELEASE_PUBLIC_KEY"]).read_bytes()
    pin = os.environ["HCM_RELEASE_KEY_SHA256"].lower()
    if not re.fullmatch("[a-f0-9]{64}", pin) or digest(key) != pin:
        raise ValueError("Public key pin mismatch")
    for name, data in (("manifest.json", manifest), ("manifest.sig", signature), ("public.pem", key)):
        (work / name).write_bytes(data)
    run("openssl", "pkeyutl", "-verify", "-pubin", "-inkey", str(work / "public.pem"),
        "-rawin", "-in", str(work / "manifest.json"), "-sigfile", str(work / "manifest.sig"))
    m = json.loads(manifest)
    if m["version"] != version or m["arch"] != arch:
        raise ValueError("Manifest identity mismatch")
    for name in ("hcm", "hcm.sig", "release-key.txt"):
        raw = fetch(assets["linux-" + arch + "-" + name], 256 << 20 if name == "hcm" else 4096)
        if not re.fullmatch("[a-f0-9]{64}", m["files"][name]) or digest(raw) != m["files"][name]:
            raise ValueError("Artifact checksum mismatch")
        (work / name).write_bytes(raw)
    return m["files"]["hcm"]

def healthy():
    address = os.environ.get("HCM_UPDATE_HEALTH_URL", "http://127.0.0.1:8095/health")
    u = urllib.parse.urlsplit(address)
    if u.scheme != "http" or u.hostname != "127.0.0.1" or u.path != "/health" or u.username:
        raise ValueError("Invalid local health URL")
    for _ in range(30):
        try:
            run("systemctl", "is-active", "--quiet", SERVICE)
            with urllib.request.urlopen(address, timeout=2) as r:
                if r.status == 204:
                    return True
        except (OSError, subprocess.SubprocessError):
            pass
        time.sleep(1)
    return False

def db_versions():
    data = Path(os.environ["DB_PATH"]).parent
    result = []
    for name in ("admin.sqlite3", "shop.sqlite3"):
        with sqlite3.connect((data / name).as_uri() + "?mode=ro", uri=True) as db:
            result.append(str(db.execute("PRAGMA user_version").fetchone()[0]))
    return ",".join(result)

def pending_operations():
    path = Path(os.environ["DB_PATH"])
    with sqlite3.connect(path.as_uri() + "?mode=ro", uri=True) as db:
        queries = (
            "SELECT count(*) FROM go_provisioning_operations WHERE state IN ('reserved','working','unknown')",
            "SELECT count(*) FROM go_free_key_operations WHERE state IN ('reserved','working','unknown')",
            "SELECT count(*) FROM key_renewals WHERE status IN ('pending','reserved','recovery')",
        )
        return any(db.execute(query).fetchone()[0] for query in queries)

def main():
    global authorized_version
    if any(p.exists() for p in recovery_paths()):
        raise ValueError("Recovery review required")
    # The queue is writable by the application. Treat its contents as untrusted.
    fd = os.open(QUEUE, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as f:
        import stat
        if not stat.S_ISREG(os.fstat(f.fileno()).st_mode):
            raise ValueError("Invalid request")
        raw = f.read(4097)
    if len(raw) > 4096:
        raise ValueError("Invalid request")
    job = json.loads(raw)
    version, action = job["version"], job["action"]
    version_tuple(version)
    authorized_version = version
    current = run(TOOL, "status", "--root", str(ROOT))
    version_tuple(current)
    previous = ""
    if STATUS.exists():
        previous = json.loads(STATUS.read_text()).get("previous", "")
    if action == "update":
        if version_tuple(version) <= version_tuple(current):
            raise ValueError("Downgrade rejected")
    elif action != "rollback" or version != previous or version_tuple(version) >= version_tuple(current):
        raise ValueError("Rollback target rejected")
    status("working", version, current, "Verifying release and compatibility")
    with tempfile.TemporaryDirectory(prefix="hcm-update-", dir="/var/tmp") as tmp:
        work = Path(tmp)
        if action == "update":
            free = shutil.disk_usage(ROOT).free
            if free < 1024**3:
                raise ValueError("Insufficient free disk space")
            sha = verify_package(version, work)
            run(TOOL, "install", "--root", str(ROOT), "--version", version,
                "--artifact", str(work / "hcm"), "--sha256", sha,
                "--public-key", str(work / "release-key.txt"), "--signature", str(work / "hcm.sig"))
        candidate = ROOT / "releases" / version / "hcm"
        # Run verified binaries with the application identity, never as root.
        embedded = run("runuser", "-u", "hcm-go", "--", str(candidate), "--version")
        if embedded != version:
            raise ValueError("Embedded release version mismatch")
        schema = run("runuser", "-u", "hcm-go", "--", str(candidate), "--schema-versions")
        if schema != db_versions():
            raise ValueError("Schema changes require an offline operator upgrade")
        status("working", version, current, "Creating coordinated backup")
        write_recovery(version, current, schema, previous)
        activated = False
        try:
            run("systemctl", "stop", SERVICE)
            backup = BACKUPS / ("pre-update-" + str(time.time_ns()) + ".backup.enc")
            old = ROOT / "releases" / current / "hcm"
            if pending_operations():
                raise ValueError("Unresolved operations require reconciliation")
            run(str(old), "release-backup", str(Path(os.environ["DB_PATH"]).parent), str(backup), "/etc/hcm-go/service.env")
            run(TOOL, "activate", "--root", str(ROOT), "--version", version)
            activated = True
            run("systemctl", "start", SERVICE)
            if not healthy():
                raise ValueError("Health check failed")
        except Exception as exc:
            run("systemctl", "stop", SERVICE)
            if activated and db_versions() != schema:
                status("recovery_required", version, current, "Schema changed; use verified backup and offline recovery")
                journal, blocked = recovery_paths()
                os.replace(journal, blocked)
                sync_directory(STATUS.parent)
                raise
            if activated:
                run(TOOL, "activate", "--root", str(ROOT), "--version", current)
            run("systemctl", "start", SERVICE)
            if not healthy():
                status("recovery_required", version, current, "Previous service failed health check")
                journal, blocked = recovery_paths()
                os.replace(journal, blocked)
                sync_directory(STATUS.parent)
            elif activated:
                status("rolled_back", current, version if action == "rollback" else "", "Previous release restored")
            else:
                reason = str(exc) if isinstance(exc, ValueError) and str(exc) == "Unresolved operations require reconciliation" else "Update stopped before activation; existing service restored"
                status("failed", version, current, reason)
            if not recovery_paths()[1].exists():
                clear_recovery()
            raise
    status("completed", version, current if action == "update" else "", "Service health verified")
    clear_recovery()

if __name__ == "__main__":
    # A root-owned lock prevents concurrent workers. Keep failures visible.
    with open("/run/lock/hcm-update.lock", "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        try:
            if not recover_interrupted():
                main()
        except Exception as exc:
            if not terminal_written:
                safe = {"Insufficient free disk space", "Schema changes require an offline operator upgrade", "Unresolved operations require reconciliation", "Manifest identity mismatch", "Public key pin mismatch", "Artifact checksum mismatch", "Downgrade rejected", "Rollback target rejected", "Health check failed", "Release repository is not configured"}
                reason = str(exc) if isinstance(exc, ValueError) and str(exc) in safe else "Update failed; inspect the protected service journal and backups"
                status("failed", authorized_version, message=reason)
            raise SystemExit(1)
        finally:
            QUEUE.unlink(missing_ok=True)
