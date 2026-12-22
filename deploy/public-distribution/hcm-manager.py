#!/usr/bin/env python3
"""Local HCM management. Protected actions use OS root and, where applicable, Owner API verification."""
import base64
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import platform
import re
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

CONFIG = Path("/etc/hcm-go")
ENV = CONFIG / "service.env"
ROOT = Path("/opt/hcm-go")
ARCHIVE = ROOT / "installer"
TOOL = Path("/usr/local/bin/hcm-release")
CLI = Path("/usr/local/bin/hcm")
LIB = Path("/usr/local/libexec")
UNIT = Path("/etc/systemd/system")
DATA = Path("/var/lib/hcm-go/data")
BACKUPS = Path("/var/lib/hcm-update-backups")
PIN = "3ebc0c418e34b99bb895e7090b01fc019f3031d2761977a9457110f1e1d7415c"
DOMAIN = re.compile(r"(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?")
VERSION = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)_hcm")
ACTIONS = ["Start HCM Manager", "Stop HCM Manager", "Restart HCM Manager", "Service Status",
           "View Logs", "Check for Updates", "Update HCM Manager", "Rollback Version",
           "Manage Admin Credentials", "Configure Telegram Bot", "Configure Domain and HTTPS",
           "Backup Database", "Restore Database", "System Information", "Emergency Stop",
           "Repair Installation", "Uninstall HCM Manager", "Manage SSL Certificates"]
COMMANDS = ["start", "stop", "restart", "status", "logs", "check-update", "update", "rollback",
            "admin", "telegram", "domain", "backup", "restore", "info", "emergency-stop", "repair", "uninstall", "ssl"]

class Error(Exception):
    pass

def color(text, code):
    return "\033[" + code + "m" + text + "\033[0m" if sys.stdout.isatty() and "NO_COLOR" not in os.environ and os.environ.get("TERM") != "dumb" else text

def say(text, tone="36"):
    print(color(str(text), tone))

def run(*args, env=None, stdin=None, timeout=120, interactive=False, check=True):
    try:
        p = subprocess.run(list(map(str, args)), input=stdin, env=env, timeout=timeout,
                           stdout=None if interactive else subprocess.PIPE,
                           stderr=None if interactive else subprocess.PIPE)
    except (OSError, subprocess.TimeoutExpired):
        raise Error("A required command could not complete.") from None
    if check and p.returncode:
        raise Error("Command failed: " + Path(str(args[0])).name)
    return p.stdout or b""

def state(unit):
    try:
        value = run("systemctl", "show", "--property=ActiveState", "--value", unit, check=False).decode().strip()
        return value if value in ("active", "inactive", "failed", "activating", "deactivating") else "unavailable"
    except Error:
        return "unavailable"

def version():
    v = run(TOOL, "status", "--root", ROOT).decode().strip()
    if not VERSION.fullmatch(v):
        raise Error("Installed version could not be verified.")
    actual = run(ROOT / "releases" / v / "hcm", "--version").decode().strip()
    if actual != v:
        raise Error("Installed binary version mismatch.")
    return v

def root():
    if os.geteuid() == 0:
        return
    if not sys.stdin.isatty() or not shutil.which("sudo"):
        raise Error("This operation requires an authorized root terminal.")
    os.execvp("sudo", ["sudo", str(CLI), *sys.argv[1:]])

def confirm(message, word="CONFIRM"):
    if not sys.stdin.isatty():
        raise Error("An interactive terminal is required.")
    if input(message + " Type " + word + " to continue: ") != word:
        raise Error("Cancelled.")

def secret(prompt):
    import getpass
    import warnings
    with warnings.catch_warnings():
        warnings.simplefilter("error", getpass.GetPassWarning)
        try:
            return getpass.getpass(prompt)
        except getpass.GetPassWarning:
            raise Error("A private terminal is required.") from None

def config():
    if ENV.is_symlink() or not ENV.is_file() or ENV.stat().st_uid != 0 or ENV.stat().st_mode & 0o077:
        raise Error("Protected service configuration is unavailable.")
    values = {}
    for line in ENV.read_text(encoding="utf-8").splitlines():
        if not line or line.startswith("#"):
            continue
        k, sep, v = line.partition("=")
        if not sep or not re.fullmatch(r"[A-Z][A-Z0-9_]*", k) or not re.fullmatch(r"[A-Za-z0-9_./:=,-]+", v):
            raise Error("Unsupported service configuration format.")
        values[k] = v
    return values

def replace_file(path, data, mode):
    fd, name = tempfile.mkstemp(dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as f:
            os.fchmod(f.fileno(), mode)
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
        os.replace(name, path)
    finally:
        if os.path.exists(name):
            os.unlink(name)

def save_config(values):
    data = "".join(k + "=" + v + "\n" for k,v in values.items()).encode()
    replace_file(ENV, data, 0o600)

def status():
    # Reading the polling configuration requires the protected service environment.
    root()
    try:
        v = version()
    except Error:
        v = "unavailable"
    app = state("hcm-go.service")
    worker = state("hcm-update.path")
    try:
        # Read only the non-secret flag, never print environment contents.
        enabled = next((x.split("=",1)[1] for x in ENV.read_text().splitlines()
                        if x.startswith("GO_ENABLE_TELEGRAM_BOT=")), "0") if os.geteuid()==0 else None
    except OSError:
        enabled = None
    bot = (("enabled; polling unverified" if app == "active" else "enabled; service stopped") if enabled == "1" else "disabled") if enabled is not None else "restricted"
    say("HCM MANAGER  " + v, "36")
    say("Admin service    " + app, "32" if app=="active" else "31")
    say("Telegram Bot     " + bot, "33")
    say("Update worker    " + worker, "32" if worker=="active" else "33")
    try:
        cached=json.loads(Path("/var/lib/hcm-update-status/cli-release.json").read_text())
        if time.time()-cached["at"] < 900:
            availability=cached["message"]
        else: availability="check expired"
    except (OSError,ValueError,KeyError):
        availability="not checked (use hcm check-update)"
    say("Update status    " + availability, "36")

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None

class OwnerAPI:
    def __init__(self):
        self.origin = config().get("ADMIN_WEB_ORIGIN", "")
        if not re.fullmatch(r"https://[a-z0-9.-]+(?::[0-9]+)?", self.origin):
            raise Error("Invalid configured HTTPS origin.")
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                     urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())
        self.csrf = ""
    def request(self, path, fields=None):
        if not path.startswith(("/api/", "/login", "/logout")):
            raise Error("Invalid API path.")
        data = None if fields is None else urllib.parse.urlencode(fields).encode()
        req = urllib.request.Request(self.origin+path, data=data, headers={"Origin": self.origin})
        try:
            with self.opener.open(req, timeout=30) as r:
                raw = r.read(2**20)
                return json.loads(raw) if raw else {}
        except (OSError, ValueError, urllib.error.URLError):
            raise Error("Authenticated request failed. Check access and service status before retrying.") from None
    def post(self, path, fields):
        return self.request(path, dict(fields, csrf=self.csrf))
    def login(self):
        user = input("Owner username: ").strip()
        password = secret("Owner password: ")
        factor = secret("Authenticator or recovery code (if enabled): ")
        self.request("/login", {"username":user,"password":password,"factor":factor})
        session = self.request("/api/console/session")
        self.csrf = session["csrf"]
        if session.get("role") != "owner":
            raise Error("Owner authorization required.")
        self.post("/api/security/reauthenticate", {"password":password,"factor":factor})
        self.csrf = self.request("/api/console/session")["csrf"]
    def close(self):
        if self.csrf:
            try: self.post("/logout", {})
            except Error: pass
        self.jar.clear()
        self.csrf = ""

def protected(action):
    api = OwnerAPI()
    try:
        api.login()
        if action == "admin":
            pw = secret("New Owner password: ")
            if len(pw)<15 or pw != secret("Confirm new password: "):
                raise Error("Password requirements or confirmation failed.")
            api.post("/api/console/password", {"password":pw,"confirm":pw})
            say("Password changed; existing sessions revoked.", "32")
        elif action == "telegram":
            settings = api.request("/api/console/bot-settings")
            token = secret("New bot token (empty keeps current): ")
            if token and not re.fullmatch(r"[0-9]+:[A-Za-z0-9_-]{20,100}", token):
                raise Error("Invalid bot token format.")
            confirm("Save Telegram configuration?")
            api.post("/api/console/bot-settings", {"token":token,"reminder_minutes":settings["reminder_minutes"],
                "low_quota_percent":settings["low_quota_percent"],"revision":settings["revision"]})
            cfg=config()
            choice=input("Polling [keep/enable/disable]: ").strip() or "keep"
            if choice not in ("keep","enable","disable"):
                say("Token saved. Polling setting unchanged; restart to activate.","33")
                return
            if choice=="enable":
                confirm("Confirm this dedicated bot has no other polling consumer or webhook?")
                cfg["GO_ENABLE_TELEGRAM_BOT"]="1"
            elif choice=="disable": cfg["GO_ENABLE_TELEGRAM_BOT"]="0"
            save_config(cfg)
            if input("Restart HCM now? [yes/no]: ").strip()=="yes":
                run("systemctl","restart","hcm-go.service")
                say("HCM restarted; verify Telegram delivery separately.","32")
            else: say("Saved. Restart HCM to apply the configuration.","33")
        elif action == "emergency-stop":
            report = api.request("/api/health/global")
            if report.get("GlobalStop"):
                say("Emergency Stop is already active. Release it through the authorized Web console.", "33")
                return
            reason = input("Reason for emergency stop: ").strip()
            if not reason or len(reason)>500:
                raise Error("A reason of at most 500 characters is required.")
            confirm("Pause configured protected operations?")
            api.post("/api/health/global/stop", {"revision":report["StopRevision"],"confirm":"STOP global","reason":reason})
            say("Emergency Stop activated.", "32")
        elif action in ("update", "rollback"):
            worker = api.request("/api/console/releases/worker")
            if not worker.get("ready"):
                raise Error("Update worker is not ready.")
            if action == "update":
                release = api.post("/api/console/releases/check", {})
                if release.get("state") != "available":
                    raise Error("No verified update is available.")
                target = release["latest"]
            else:
                progress = worker.get("progress", {})
                if progress.get("state") != "completed" or not progress.get("previous"):
                    raise Error("No authorized rollback target is available.")
                target = progress["previous"]
            if not VERSION.fullmatch(target):
                raise Error("Invalid release version.")
            confirm("Request " + action + " to " + target + "?")
            api.post("/api/console/releases/job", {"action":action,"version":target})
            say("Request accepted. Check worker status before retrying.", "32")
    finally:
        api.close()

def check_update():
    cfg = config()
    repo = cfg.get("HCM_PUBLIC_RELEASE_REPO","")
    key = Path(cfg.get("HCM_RELEASE_PUBLIC_KEY",""))
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}", repo) or key.is_symlink() or not key.is_file():
        raise Error("Release repository or public key is not configured.")
    if hashlib.sha256(key.read_bytes()).hexdigest()!=PIN or cfg.get("HCM_RELEASE_KEY_SHA256")!=PIN:
        raise Error("Production key pin mismatch.")
    # The installed worker's HTTPS allowlist also restricts redirects.
    import importlib.util
    spec = importlib.util.spec_from_file_location("hcm_worker", LIB/"hcm-update-worker.py")
    worker = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(worker)
    try:
        release=json.loads(worker.fetch("https://api.github.com/repos/"+repo+"/releases/latest", 2<<20))
        tag=release["tag_name"]
        if not VERSION.fullmatch(tag) or release["draft"] or release["prerelease"]:
            raise Error("No stable release available.")
        arch={"x86_64":"amd64","aarch64":"arm64"}.get(platform.machine())
        assets={a["name"]:a["browser_download_url"] for a in release["assets"]}
        prefix="manifest-linux-"+str(arch)
        manifest=worker.fetch(assets[prefix+".json"],1<<20)
        signature=worker.fetch(assets[prefix+".sig"],1024)
        with tempfile.TemporaryDirectory() as d:
            m=Path(d)/"manifest"; s=Path(d)/"signature"
            m.write_bytes(manifest);s.write_bytes(signature)
            run("openssl","pkeyutl","-verify","-pubin","-inkey",key,"-rawin","-in",m,"-sigfile",s)
        obj=json.loads(manifest)
        if obj["version"]!=tag or obj["arch"]!=arch:
            raise Error("Signed release identity mismatch.")
        current=version()
        cmp=lambda v: tuple(map(int,VERSION.fullmatch(v).groups()))
        message=("available: " + tag) if cmp(tag)>cmp(current) else ("current: " + current)
        replace_file(Path("/var/lib/hcm-update-status/cli-release.json"),
                     json.dumps({"at":int(time.time()),"message":message}).encode(),0o644)
        say("Verified release " + tag + " - " + message, "32")
    except Error:
        raise
    except Exception:
        raise Error("Release check failed; no update was installed.") from None

def service(action):
    if action in ("stop","restart"):
        confirm(action.capitalize()+" the dedicated HCM service?")
    run("systemctl",action,"hcm-go.service")
    say("HCM service " + state("hcm-go.service"),"32" if action!="stop" else "33")

def logs():
    raw=run("journalctl","-u","hcm-go.service","-u","hcm-update.service","-n","100","-o","json","--no-pager")
    for line in raw.splitlines():
        try:
            row=json.loads(line); message=str(row.get("MESSAGE","")).lower()
            category=next((label for word,label in (("failed","failure"),("error","error"),("started","started"),
                          ("stopped","stopped"),("starting","starting"),("warning","warning")) if word in message),"event")
            stamp=int(row["__REALTIME_TIMESTAMP"])//1000000
            print(time.strftime("%Y-%m-%d %H:%M:%S",time.localtime(stamp)), category)
        except (KeyError,ValueError,TypeError): pass
    say("Log messages are summarized to avoid exposing credentials.", "36")

def backup():
    cfg=config(); v=version()
    out=BACKUPS/("manual-"+str(time.time_ns())+".backup.enc")
    confirm("Stop HCM briefly to create a coordinated encrypted backup?")
    active=state("hcm-go.service")=="active"
    if active: run("systemctl","stop","hcm-go.service")
    try:
        run(ROOT/"releases"/v/"hcm","release-backup",DATA,out,ENV,
            env={"PATH":"/usr/sbin:/usr/bin:/sbin:/bin","BACKUP_ENCRYPTION_KEY":cfg["BACKUP_ENCRYPTION_KEY"]},timeout=300)
        say("Encrypted database and configuration backup created: " + str(out),"32")
    finally:
        if active: run("systemctl","start","hcm-go.service")

def restore():
    cfg=config(); v=version()
    path=Path(input("Absolute encrypted database archive path: ").strip())
    if not path.is_absolute() or path.is_symlink() or not path.is_file():
        raise Error("A regular absolute archive path is required.")
    confirm("Restore both databases? Newer financial records may be lost.", "RESTORE")
    run("systemctl","stop","hcm-go.service")
    pre=BACKUPS/("pre-restore-"+str(time.time_ns())+".backup.enc")
    try:
        run(ROOT/"releases"/v/"hcm","restore-start",DATA,path,pre,
            env={"PATH":"/usr/sbin:/usr/bin:/sbin:/bin","BACKUP_ENCRYPTION_KEY":cfg["BACKUP_ENCRYPTION_KEY"]},
            interactive=True,timeout=600)
    except Error:
        raise Error("Restore did not complete. Service remains stopped; follow the recovery guide.") from None
    run("systemctl","start","hcm-go.service")
    say("Restore completed. Verify health and reconcile records before resuming operations.","32")

def domain():
    cfg=config()
    if not managed_https():
        raise Error("External HTTPS proxy mode: configure the proxy using INSTALL.md, then update the protected service origins.")
    import importlib.util
    manifest=verified_manifest()
    source=ARCHIVE/"setup.py"
    if source.is_symlink() or hashlib.sha256(source.read_bytes()).hexdigest()!=manifest["files"]["setup.py"]:
        raise Error("Signed installer content mismatch.")
    spec=importlib.util.spec_from_file_location("hcm_setup",ARCHIVE/"setup.py")
    setup=importlib.util.module_from_spec(spec);spec.loader.exec_module(setup)
    caddy=CONFIG/"Caddyfile"
    if caddy.is_symlink():
        raise Error("Custom HTTPS configuration requires manual review.")
    old_env=ENV.read_bytes(); old_caddy=caddy.read_bytes()
    old_origins = [cfg.get(key, "") for key in ("ADMIN_WEB_ORIGIN", "MINI_APP_ORIGIN")]
    if any(not value.startswith("https://") or not DOMAIN.fullmatch(value[8:]) for value in old_origins):
        raise Error("Configured HTTPS origins require manual review.")
    pending = old_caddy == getattr(setup, "PENDING_CADDYFILE", "").encode()
    if not pending and old_caddy != setup.caddyfile(*(value[8:] for value in old_origins)).encode():
        raise Error("Custom or imported certificate configuration detected. Use hcm ssl to switch to automatic Caddy before changing domains.")
    admin=input("New Admin hostname: ").strip().lower()
    mini=input("New Mini App hostname: ").strip().lower()
    if not DOMAIN.fullmatch(admin) or not DOMAIN.fullmatch(mini) or admin==mini:
        raise Error("Two distinct valid hostnames are required.")
    confirm("Change HTTPS origins and restart only HCM services?")
    helper = load_ssl_helper()
    try:
        with helper.locked_configuration():
            apply_domain(setup, caddy, cfg, old_env, old_caddy, admin, mini, pending=pending)
    except helper.Error as exc:
        raise Error(str(exc)) from None


def apply_domain(setup, caddy, cfg, old_env, old_caddy, admin, mini, pending=False):
    if caddy.read_bytes() != old_caddy or ENV.read_bytes() != old_env:
        raise Error("HTTPS configuration changed while awaiting confirmation. Retry after inspection.")
    saved=CONFIG/("domain-backup-"+str(time.time_ns()))
    saved.mkdir(mode=0o700)
    (saved/"service.env").write_bytes(old_env);(saved/"service.env").chmod(0o600)
    (saved/"Caddyfile").write_bytes(old_caddy);(saved/"Caddyfile").chmod(0o600)
    services = ["hcm-go.service"] if pending else ["hcm-go.service", "hcm-https.service"]
    try:
        cfg["ADMIN_WEB_ORIGIN"]="https://"+admin;cfg["MINI_APP_ORIGIN"]="https://"+mini
        save_config(cfg)
        if not pending:
            replace_file(caddy,setup.caddyfile(admin,mini).encode(),0o644)
            run("/usr/bin/caddy","validate","--config",caddy,"--adapter","caddyfile")
        run("systemctl", "restart", *services)
        if pending:
            setup.health("http://127.0.0.1:8099/health", 30)
        else:
            setup.health("https://"+admin+"/health",300)
            setup.health("https://"+mini+"/mini/",60)
    except (Exception, KeyboardInterrupt):
        replace_file(ENV,old_env,0o600);replace_file(caddy,old_caddy,0o644)
        run("systemctl", "restart", *services)
        raise Error("HTTPS change failed; previous configuration restored. Check service health.") from None
    message = "Origins updated. Run hcm ssl to configure HTTPS." if pending else "HTTPS configuration verified."
    say(message + " Previous configuration retained at " + str(saved), "32")


def verified_ssl_source():
    manifest = verified_manifest()
    source = ARCHIVE / "hcm-ssl.py"
    expected = manifest["files"].get(source.name)
    if not expected:
        raise Error("This installed release has no signed SSL helper. Use its standalone SSL recovery documentation.")
    if source.is_symlink() or not source.is_file() or hashlib.sha256(source.read_bytes()).hexdigest() != expected:
        raise Error("Signed SSL helper does not match its manifest.")
    return source


def load_ssl_helper():
    import importlib.util

    spec = importlib.util.spec_from_file_location("hcm_ssl", verified_ssl_source())
    helper = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(helper)
    return helper


def ssl():
    run("/usr/bin/python3", "-I", verified_ssl_source(), interactive=True, timeout=None)


def verified_manifest():
    key=ARCHIVE/"release-public.pem"
    for path in (key,ARCHIVE/"manifest.json",ARCHIVE/"manifest.sig"):
        if path.is_symlink() or not path.is_file():
            raise Error("Invalid signed installer.")
    if hashlib.sha256(key.read_bytes()).hexdigest()!=PIN:
        raise Error("Installer key mismatch.")
    run("openssl","pkeyutl","-verify","-pubin","-inkey",key,"-rawin","-in",ARCHIVE/"manifest.json","-sigfile",ARCHIVE/"manifest.sig")
    return json.loads((ARCHIVE/"manifest.json").read_text())

def managed_https():
    unit=UNIT/"hcm-https.service"
    if not unit.exists() and not unit.is_symlink():
        return False
    manifest=verified_manifest()
    source=ARCHIVE/"setup.py"
    if source.is_symlink() or hashlib.sha256(source.read_bytes()).hexdigest()!=manifest["files"]["setup.py"]:
        raise Error("Signed installer content mismatch.")
    import importlib.util
    spec=importlib.util.spec_from_file_location("hcm_verified_setup",source)
    setup=importlib.util.module_from_spec(spec);spec.loader.exec_module(setup)
    if unit.is_symlink() or unit.read_text()!=setup.HTTPS_UNIT or not (CONFIG/"Caddyfile").is_file():
        raise Error("HTTPS service differs from the managed installation. Inspect it manually.")
    return True

def repair():
    # Verify the retained signed installer before restoring any missing managed files.
    key=ARCHIVE/"release-public.pem"
    if key.is_symlink() or hashlib.sha256(key.read_bytes()).hexdigest()!=PIN:
        raise Error("Installer key mismatch.")
    run("openssl","pkeyutl","-verify","-pubin","-inkey",key,"-rawin","-in",ARCHIVE/"manifest.json","-sigfile",ARCHIVE/"manifest.sig")
    manifest=json.loads((ARCHIVE/"manifest.json").read_text())
    mapping={"hcm-release":TOOL,"hcm-cli.sh":CLI,"hcm-manager.py":LIB/"hcm-manager.py","hcm-update-worker.py":LIB/"hcm-update-worker.py",
             "hcm-update.service":UNIT/"hcm-update.service","hcm-update.path":UNIT/"hcm-update.path",
             "hcm-go.service":UNIT/"hcm-go.service","hcm-go-launch":LIB/"hcm-go-launch"}
    missing=[]
    for name,dest in mapping.items():
        src=ARCHIVE/name
        if src.is_symlink() or hashlib.sha256(src.read_bytes()).hexdigest()!=manifest["files"][name]:
            raise Error("Signed installer content mismatch.")
        if dest.is_symlink():
            raise Error("Unexpected symbolic link; repair stopped.")
        if not dest.exists(): missing.append((src,dest))
        elif hashlib.sha256(dest.read_bytes()).hexdigest()!=manifest["files"][name]:
            raise Error("Existing managed file differs; repair will not overwrite it.")
    if not missing:
        say("Managed files verified. No repair needed.","32");return
    confirm("Restore only missing signed managed files?")
    for src,dest in missing:
        with dest.open("xb") as f: f.write(src.read_bytes())
        dest.chmod(0o755 if dest in (TOOL,CLI,LIB/"hcm-manager.py",LIB/"hcm-update-worker.py",LIB/"hcm-go-launch") else 0o644)
    run("systemctl","daemon-reload")
    say("Missing files restored. Data and credentials were untouched.","32")

def uninstall():
    key=ARCHIVE/"release-public.pem"
    if key.is_symlink() or hashlib.sha256(key.read_bytes()).hexdigest()!=PIN:
        raise Error("Installer key mismatch.")
    run("openssl","pkeyutl","-verify","-pubin","-inkey",key,"-rawin","-in",ARCHIVE/"manifest.json","-sigfile",ARCHIVE/"manifest.sig")
    manifest=json.loads((ARCHIVE/"manifest.json").read_text())
    mapping={"hcm-release":TOOL,"hcm-cli.sh":CLI,"hcm-manager.py":LIB/"hcm-manager.py",
             "hcm-update-worker.py":LIB/"hcm-update-worker.py","hcm-update.service":UNIT/"hcm-update.service",
             "hcm-update.path":UNIT/"hcm-update.path","hcm-go.service":UNIT/"hcm-go.service",
             "hcm-go-launch":LIB/"hcm-go-launch"}
    for name,dest in mapping.items():
        if dest.is_symlink() or not dest.is_file() or hashlib.sha256(dest.read_bytes()).hexdigest()!=manifest["files"][name]:
            raise Error("Managed file changed or missing; inspect before uninstalling.")
    drop=UNIT/"hcm-go.service.d"/"installer.conf"
    expected=b"[Service]\nReadWritePaths=/var/lib/hcm-update-queue\n"
    if drop.is_symlink() or not drop.is_file() or drop.read_bytes()!=expected:
        raise Error("Service override changed; inspect before uninstalling.")
    https_managed=managed_https()
    confirm("Remove HCM service integration? Data, configuration, backups and releases will remain.", "UNINSTALL")
    units=["hcm-update.path","hcm-update.service","hcm-go.service"]
    if https_managed:
        # Retain HTTPS configuration and certificate data for recovery.
        units.insert(0,"hcm-https.service")
    for u in units: run("systemctl","stop",u)
    for u in ("hcm-update.path","hcm-go.service"):
        run("systemctl","disable",u,check=False)
    if "hcm-https.service" in units: run("systemctl","disable","hcm-https.service",check=False)
    for dest in mapping.values(): dest.unlink()
    drop.unlink()
    if https_managed: (UNIT/"hcm-https.service").unlink()
    run("systemctl","daemon-reload")
    say("HCM service integration removed. Data, configuration, signed archive and releases retained.", "32")

def info():
    say("Platform: "+platform.platform(),"36")
    say("Version: "+version(),"36")
    say("Installation: "+str(ROOT),"36")
    say("Data: "+str(DATA),"36")
    say("Configuration: "+str(CONFIG),"36")

def dispatch(action):
    if action in ("help","--help","-h"):
        print("hcm [ "+" | ".join(COMMANDS+["version","help"])+" ]");return
    if action=="version": say(version(),"36");return
    if action=="status": status();return
    if action not in COMMANDS: raise Error("Unknown command. Use hcm help.")
    root()
    if action in ("start","stop","restart"): service(action)
    elif action=="logs": logs()
    elif action=="check-update": check_update()
    elif action in ("admin","telegram","emergency-stop","update","rollback"): protected(action)
    elif action=="domain": domain()
    elif action=="backup": backup()
    elif action=="restore": restore()
    elif action=="info": info()
    elif action=="repair": repair()
    elif action=="uninstall": uninstall()
    elif action=="ssl": ssl()

def main():
    if len(sys.argv)>2:
        raise Error("Use hcm help for supported commands.")
    if len(sys.argv)==2:
        dispatch(sys.argv[1]);return
    if not sys.stdin.isatty():
        dispatch("help");return
    while True:
        status()
        for i,label in enumerate(ACTIONS,1): print(f"{i:2}. {label}")
        print(" 0. Exit")
        choice=input("Select an option: ").strip()
        if choice=="0": return
        if not choice.isdigit() or not 1<=int(choice)<=len(COMMANDS):
            say("Invalid selection.","33");continue
        try:
            action=COMMANDS[int(choice)-1]
            if os.geteuid()!=0:
                subprocess.run(["sudo",str(CLI),action],check=False)
            else: dispatch(action)
        except (Error, OSError, ValueError, EOFError, KeyboardInterrupt) as exc:
            say(str(exc) if isinstance(exc,Error) else "Operation stopped.","31")
        if sys.stdin.isatty(): input("Press Enter to return to menu. ")

if __name__=="__main__":
    try: main()
    except (Error,OSError,ValueError,EOFError,KeyboardInterrupt) as exc:
        print(color(str(exc) if isinstance(exc,Error) else "Operation stopped.","31"),file=sys.stderr)
        sys.exit(1)

