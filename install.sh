#!/bin/sh
# HCM Manager public signed-release bootstrap. No embedded application source.
set -eu
VERSION='v1.0.1_hcm'
REPO='hcmtech-ci/hcm-manager'
PIN='3ebc0c418e34b99bb895e7090b01fc019f3031d2761977a9457110f1e1d7415c'
VERIFY_ONLY=no
DIAGNOSE=no
REPAIR=no
SSL_MENU=no
PACKAGE=
die() { printf '%s\n' "HCM: $*" >&2; exit 1; }
while [ "$#" -gt 0 ]; do
  case "$1" in
    --verify-only) VERIFY_ONLY=yes; shift ;;
    --diagnose) DIAGNOSE=yes; shift ;;
    --repair) REPAIR=yes; shift ;;
    --ssl) SSL_MENU=yes; shift ;;
    --package) [ "$#" -ge 2 ] || die "Missing package path"; PACKAGE=$2; shift 2 ;;
    --help|-h) printf '%s\n' 'Usage: sh install.sh [--diagnose | --repair | --ssl | --verify-only] [--package /path/to/signed-linux.tar.gz]'; exit 0 ;;
    *) die "Unknown option: $1" ;;
  esac
done
case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "Unsupported CPU architecture" ;;
esac
[ "$(uname -s)" = Linux ] || die "This bootstrap is for Linux only. See WINDOWS-INSTALL.md for Windows."
as_root() {
  if [ "$(id -u)" -eq 0 ]; then "$@"; else sudo "$@"; fi
}
diagnose() {
  command -v python3 >/dev/null 2>&1 || die "python3 is required for diagnostics."
  command -v curl >/dev/null 2>&1 || die "curl is required for diagnostics."
  as_root python3 -I - <<'PYDIAG'
import json, os, pathlib, re, sqlite3, stat, subprocess, urllib.error, urllib.request
from urllib.parse import urlsplit
bad = False
def report(name, state, detail=""):
    global bad
    print(f"[{state}] {name}" + (f": {detail}" if detail else ""), flush=True)
    if state in ("FAIL", "WARN"):
        bad = True
def run(args, timeout=12):
    try:
        p = subprocess.run(args, capture_output=True, text=True, timeout=timeout)
        return p.returncode, p.stdout.strip()
    except (OSError, subprocess.TimeoutExpired):
        return 1, ""
def http(name, url, expected, resolve=None):
    args = ["curl", "-q", "--noproxy", "*", "--silent", "--show-error", "--output", "/dev/null",
            "--connect-timeout", "5", "--max-time", "12", "--write-out", "%{http_code}"]
    if resolve:
        args += ["--resolve", resolve]
    code, status = run(args + [url], 15)
    if code == 0 and status in expected:
        report(name, "OK", "HTTP " + status)
    else:
        report(name, "FAIL", "HTTP " + (status if status.isdigit() else "000") + f"; curl exit {code}")
for path in ("/usr/local/bin/hcm", "/usr/local/libexec/hcm-manager.py"):
    intact = os.path.isfile(path) and not os.path.islink(path) and os.access(path, os.X_OK)
    report(path, "OK" if intact else "FAIL", "available" if intact else "missing or unusable; consider --repair")
for unit in ("hcm-go.service", "hcm-update.path", "hcm-https.service"):
    rc, state = run(["systemctl", "is-active", unit])
    if unit == "hcm-https.service" and state == "inactive" and not pathlib.Path("/etc/hcm-go/Caddyfile").exists():
        report(unit, "INFO", "inactive; an external proxy may be configured")
    else:
        report(unit, "OK" if rc == 0 and state == "active" else "FAIL",
               state if state in ("active","inactive","failed","activating","deactivating","unknown") else "unavailable")
path = pathlib.Path("/etc/hcm-go/service.env")
try:
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(fd, "r", encoding="utf-8") as f:
        st = os.fstat(f.fileno())
        if not stat.S_ISREG(st.st_mode) or st.st_uid != 0 or st.st_mode & 0o077 or st.st_size > 131072:
            raise ValueError()
        cfg = dict(line.strip().split("=", 1) for line in f if "=" in line and not line.startswith("#"))
except (OSError, ValueError):
    report("Protected HCM configuration", "FAIL", "missing or unsafe permissions; do not publish this file")
    raise SystemExit(1)
def origin(key):
    raw = cfg.get(key, "")
    try:
        u = urlsplit(raw)
        if (u.scheme == "https" and u.hostname and re.fullmatch(r"[a-z0-9.-]+", u.hostname)
                and raw == "https://" + u.hostname):
            return raw, u.hostname
    except ValueError:
        pass
    report(key, "FAIL", "invalid configured hostname")
    return None, None
http("Backend loopback", "http://127.0.0.1:8099/health", {"204"})
for key, label, route, expected in (
    ("ADMIN_WEB_ORIGIN", "Admin", "/health", {"204"}),
    ("MINI_APP_ORIGIN", "Mini App", "/mini/", {"200"}),
):
    base, hostname = origin(key)
    if not base:
        continue
    rc, answers = run(["getent", "ahosts", hostname], 10)
    ips = sorted({line.split()[0] for line in answers.splitlines() if line.split()})
    if rc == 0 and ips:
        report(label+" DNS", "OK", ", ".join(ips))
    else:
        report(label+" DNS", "FAIL", "name could not resolve")
    http(label+" local TLS", base+route, expected, hostname+":443:127.0.0.1")
    http(label+" DNS/public route from VPS", base+route, expected)
    if label == "Admin":
        http("Admin console route", base+"/console/", {"200","302","303","307","308"},
             hostname+":443:127.0.0.1")
print("Public route from the VPS is not independent external-client acceptance.", flush=True)
enabled = cfg.get("GO_ENABLE_TELEGRAM_BOT") == "1"
report("Telegram polling configuration", "OK" if enabled else "WARN", "enabled" if enabled else "disabled")
token = cfg.get("BOT_TOKEN", "")
# The app uses an encrypted database override when configured. Do not read/decrypt it.
try:
    db = pathlib.Path(cfg.get("DB_PATH", ""))
    if db != pathlib.Path("/var/lib/hcm-go/data/shop.sqlite3") or not db.is_file():
        raise ValueError()
    with sqlite3.connect(db.as_uri()+"?mode=ro", uri=True, timeout=3) as conn:
        override = conn.execute("SELECT token_enc IS NOT NULL FROM console_bot_settings WHERE id=1").fetchone()
    if override and override[0]:
        report("Telegram credential", "WARN", "database override exists; use authorized Admin settings to verify active token")
        token = ""
except (sqlite3.Error, OSError, ValueError):
    report("Telegram credential source", "WARN", "could not verify whether database overrides the installer token")
    token = ""
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
def telegram(method):
    try:
        url = "https://api.telegram.org/bot" + token + "/" + method
        req = urllib.request.Request(url, data=b"{}", headers={"Content-Type":"application/json"})
        with opener.open(req, timeout=12) as resp:
            data = json.loads(resp.read(65536))
        if data.get("ok") is True and isinstance(data.get("result"),dict):
            return data["result"]
        report("Telegram "+method, "FAIL", "API response rejected")
    except urllib.error.HTTPError as e:
        report("Telegram "+method, "FAIL", "HTTP "+str(e.code))
    except (OSError, ValueError, TypeError):
        report("Telegram "+method, "FAIL", "DNS, TLS, network or invalid API response")
    return None
if re.fullmatch(r"[0-9]{5,16}:[A-Za-z0-9_-]{20,128}", token):
    me = telegram("getMe")
    if me is not None:
        report("Telegram bot identity", "OK" if me.get("is_bot") is True and isinstance(me.get("id"), int) and me["id"] > 0 else "FAIL")
        webhook = telegram("getWebhookInfo")
        if webhook is not None:
            report("Telegram webhook", "WARN" if webhook.get("url") else "OK",
                   "configured; polling cannot receive updates until owner resolves conflict" if webhook.get("url") else "not configured")
elif token:
    report("Telegram credential", "FAIL", "invalid format")
else:
    report("Telegram API test", "WARN", "active credential not available to this diagnostic")
print("Send /start in the actual bot to verify live polling. No webhook or updates changed.", flush=True)
print("External browser and Telegram delivery still require operator acceptance.", flush=True)
raise SystemExit(1 if bad else 0)
PYDIAG
}
repair_existing() {
  command -v python3 >/dev/null 2>&1 || die "python3 required"
  command -v openssl >/dev/null 2>&1 || die "openssl required"
  as_root python3 -I - "$PIN" "$ARCH" <<'PYREPAIR'
import ast, hashlib, json, os, pathlib, re, stat, subprocess, sys

def fail(message):
    raise SystemExit("HCM repair: " + message)
def trusted(path, directory=False):
    # Refuse symlinks and non-root-managed paths, including all ancestor directories.
    for p in (path, *path.parents):
        s = p.lstat()
        if stat.S_ISLNK(s.st_mode) or s.st_uid != 0 or s.st_mode & 0o022:
            fail("Unsafe path: " + str(p))
        if (p != path or directory) and not stat.S_ISDIR(s.st_mode):
            fail("Unsafe directory: " + str(p))
    if not directory and not stat.S_ISREG(path.lstat().st_mode):
        fail("Not a regular file: " + str(path))
def fingerprint(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()
def command(*args):
    p = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=60)
    if p.returncode:
        fail("Command failed: " + args[0])
def restore():
    if os.geteuid() != 0:
        fail("Root required")
    root = pathlib.Path("/opt/hcm-go")
    archive = root / "installer"
    cfg = pathlib.Path("/etc/hcm-go")
    data = pathlib.Path("/var/lib/hcm-go/data")
    pin, arch = sys.argv[1:]
    for p in (archive, cfg, pathlib.Path("/usr/local/bin"), pathlib.Path("/etc/systemd/system")):
        trusted(p, True)
    for name in ("release-public.pem", "manifest.json", "manifest.sig"):
        trusted(archive/name)
    if fingerprint(archive/"release-public.pem") != pin:
        fail("Retained installer key mismatch")
    command("openssl", "pkeyutl", "-verify", "-pubin", "-inkey", str(archive/"release-public.pem"),
            "-rawin", "-in", str(archive/"manifest.json"), "-sigfile", str(archive/"manifest.sig"))
    m = json.loads((archive/"manifest.json").read_text())
    version = m.get("version", "")
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+_hcm", version) or m.get("arch") != arch:
        fail("Invalid retained version or architecture")
    def signed(name):
        p = archive/name
        trusted(p)
        if fingerprint(p) != m["files"].get(name):
            fail("Signed archive file mismatch: " + name)
        return p.read_bytes()
    trusted(root/"active")
    if (root/"active").read_text().strip() != version:
        fail("Active version differs from retained installer; use matching recovery media")
    app = root/"releases"/version/"hcm"
    trusted(app)
    if fingerprint(app) != m["files"].get("hcm"):
        fail("Installed application does not match signed archive")
    trusted(cfg/"service.env")
    if (cfg/"service.env").stat().st_mode & 0o077:
        fail("Unsafe service.env permissions")
    # No database contents or credentials are printed or changed.
    for name in ("admin.sqlite3", "shop.sqlite3"):
        db = data/name
        if db.is_symlink() or not db.is_file():
            fail("Existing database missing: " + name)
    paths = {
        "hcm-release": "/usr/local/bin/hcm-release",
        "hcm-cli.sh": "/usr/local/bin/hcm",
        "hcm-manager.py": "/usr/local/libexec/hcm-manager.py",
        "hcm-go-launch": "/usr/local/libexec/hcm-go-launch",
        "hcm-update-worker.py": "/usr/local/libexec/hcm-update-worker.py",
        "hcm-go.service": "/etc/systemd/system/hcm-go.service",
        "hcm-update.service": "/etc/systemd/system/hcm-update.service",
        "hcm-update.path": "/etc/systemd/system/hcm-update.path",
    }
    planned = {pathlib.Path(dest): (signed(name), 0o644 if dest.startswith("/etc/") else 0o755)
               for name, dest in paths.items()}
    drop = pathlib.Path("/etc/systemd/system/hcm-go.service.d/installer.conf")
    planned[drop] = (b"[Service]\nReadWritePaths=/var/lib/hcm-update-queue\n", 0o600)
    https = cfg/"Caddyfile"
    managed = https.exists() or https.is_symlink()
    if managed:
        trusted(https)
        if not pathlib.Path("/usr/bin/caddy").is_file():
            fail("Managed HTTPS requires Caddy package")
        source = ast.parse(signed("setup.py").decode())
        unit = next((ast.literal_eval(n.value) for n in source.body if isinstance(n, ast.Assign)
                     and any(isinstance(t,ast.Name) and t.id=="HTTPS_UNIT" for t in n.targets)), None)
        if not isinstance(unit, str):
            fail("Cannot recover signed HTTPS service template")
        planned[pathlib.Path("/etc/systemd/system/hcm-https.service")] = (unit.encode(), 0o644)
    # Validate everything before writing any missing file; never replace an existing file.
    missing = []
    for dest, (content, mode) in planned.items():
        parent = dest.parent
        if not parent.exists():
            if parent not in (pathlib.Path("/usr/local/libexec"), drop.parent) or parent.is_symlink():
                fail("Required directory missing: " + str(parent))
            trusted(parent.parent, True)
        else:
            trusted(parent, True)
        if dest.exists() or dest.is_symlink():
            trusted(dest)
            if dest.read_bytes() != content or stat.S_IMODE(dest.stat().st_mode) != mode:
                fail("Existing managed file differs: " + str(dest))
        else:
            missing.append((dest, content, mode))
    for dest, content, mode in missing:
        dest.parent.mkdir(mode=0o755, exist_ok=True)
        trusted(dest.parent, True)
        fd = os.open(dest, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, mode)
        with os.fdopen(fd,"wb") as f:
            os.fchmod(f.fileno(),mode)
            f.write(content)
            f.flush()
            os.fsync(f.fileno())
        print("Restored:", dest, flush=True)
    command("systemctl","daemon-reload")
    print("Repair complete; existing data, configuration and credentials retained.")
    print("No service was started. Check for another Telegram poller before starting HCM.")
    print("When ready: systemctl enable --now hcm-go.service hcm-update.path")
    if managed:
        print("Check ports 80/443 and Caddy configuration before running: systemctl enable --now hcm-https.service")
    print("Run hcm status and --diagnose to verify.")
try:
    restore()
except (OSError, ValueError, KeyError, TypeError, subprocess.TimeoutExpired):
    fail("Could not verify or restore retained installer. Preserve data and inspect the installation.")
PYREPAIR
}

ssl_menu() (
  command -v python3 >/dev/null 2>&1 || die "python3 required"
  [ -t 0 ] && [ -t 1 ] || die "Use an interactive SSH terminal."
  work=$(mktemp -d)
  chmod 700 "$work"
  trap 'rm -rf -- "$work"' EXIT
  cat > "$work/hcm-ssl.py" <<'PYHCMSSL'
#!/usr/bin/env python3
"""HCM dedicated Caddy certificate recovery; does not change DB, bot or firewall."""
import ast
import getpass
import hashlib
import json
import os
from pathlib import Path
from contextlib import contextmanager
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import warnings
from urllib.parse import urlsplit

if os.name == "posix":
    import grp

CONFIG = Path("/etc/hcm-go")
ARCHIVE = Path("/opt/hcm-go/installer")
SSL = CONFIG / "ssl"
CADDY = CONFIG / "Caddyfile"
UNIT = Path("/etc/systemd/system/hcm-https.service")
HELPER = Path("/usr/local/libexec/hcm-ssl.py")
UNIT_DIR = UNIT.parent
PIN = "3ebc0c418e34b99bb895e7090b01fc019f3031d2761977a9457110f1e1d7415c"
SERVICE = "hcm-https.service"
CERTNAME = "hcm-domains"
DOMAIN = re.compile(r"(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?")
CERTBOT = "/usr/bin/certbot"

class Error(Exception):
    pass

def run(args, timeout=60, *, check=True):
    try:
        p = subprocess.run(list(map(str,args)), stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                           timeout=timeout, check=False, stdin=subprocess.DEVNULL)
    except (OSError, subprocess.TimeoutExpired):
        raise Error("Command unavailable or timed out: " + str(args[0])) from None
    if check and p.returncode:
        raise Error("Command failed: " + str(args[0]) + " (exit " + str(p.returncode) + ")")
    return p

def trusted(p, directory=False):
    p = Path(p)
    for q in (p, *p.parents):
        st = q.lstat()
        if stat.S_ISLNK(st.st_mode) or st.st_uid != 0 or st.st_mode & 0o022:
            raise Error("Unsafe managed path: " + str(q))
        if (q != p or directory) and not stat.S_ISDIR(st.st_mode):
            raise Error("Unsafe directory: " + str(q))
    if not directory and not stat.S_ISREG(p.lstat().st_mode):
        raise Error("Not a regular file: " + str(p))

def atomic(p, data, mode=0o600, gid=0):
    p = Path(p)
    trusted(p.parent, True)
    if p.exists() or p.is_symlink():
        trusted(p)
    fd, name = tempfile.mkstemp(dir=p.parent)
    try:
        with os.fdopen(fd,"wb") as f:
            os.fchmod(f.fileno(), mode)
            os.fchown(f.fileno(), 0, gid)
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
        os.replace(name,p)
    finally:
        if os.path.exists(name): os.unlink(name)

def domains():
    env = CONFIG/"service.env"
    trusted(env)
    if env.stat().st_mode & 0o077:
        raise Error("Unsafe service.env permissions")
    cfg = dict(line.split("=",1) for line in env.read_text().splitlines() if "=" in line and not line.startswith("#"))
    result = []
    for key in ("ADMIN_WEB_ORIGIN","MINI_APP_ORIGIN"):
        value = cfg.get(key,"")
        u = urlsplit(value)
        if not u.hostname or value != "https://"+u.hostname or not DOMAIN.fullmatch(u.hostname):
            raise Error("Invalid configured HTTPS origin")
        result.append(u.hostname)
    if result[0] == result[1]:
        raise Error("Admin and Mini App domains must differ")
    return tuple(result)

def caddyfile(names, pair=None):
    admin, mini = names
    tls = "" if pair is None else f"    tls {pair}/fullchain.pem {pair}/privkey.pem\n"
    return (f"{{\n    admin off\n}}\n{admin} {{\n{tls}    reverse_proxy 127.0.0.1:8099\n}}\n"
            f"{mini} {{\n{tls}    @mini path /mini /mini/* /api/mini/*\n    handle @mini {{\n"
            "        reverse_proxy 127.0.0.1:8099\n    }\n    handle {\n        respond 404\n    }\n}\n").encode()

def verify_managed():
    for p in (ARCHIVE, CONFIG): trusted(p, True)
    for n in ("release-public.pem","manifest.json","manifest.sig","setup.py"): trusted(ARCHIVE/n)
    key=ARCHIVE/"release-public.pem"
    if hashlib.sha256(key.read_bytes()).hexdigest()!=PIN: raise Error("Signing key mismatch")
    run(["openssl","pkeyutl","-verify","-pubin","-inkey",key,"-rawin","-in",ARCHIVE/"manifest.json","-sigfile",ARCHIVE/"manifest.sig"])
    manifest=json.loads((ARCHIVE/"manifest.json").read_text())
    src=(ARCHIVE/"setup.py").read_bytes()
    if hashlib.sha256(src).hexdigest()!=manifest["files"]["setup.py"]: raise Error("Signed setup mismatch")
    tree=ast.parse(src)
    unit=next((ast.literal_eval(n.value) for n in tree.body if isinstance(n,ast.Assign)
               and any(isinstance(t,ast.Name) and t.id=="HTTPS_UNIT" for t in n.targets)),None)
    trusted(UNIT)
    if not isinstance(unit,str) or UNIT.read_bytes()!=unit.encode(): raise Error("Unknown HTTPS service; use manual proxy management")
    # Refuse overrides that change the service execution environment.
    if any(p.exists() or p.is_symlink() for p in (UNIT_DIR/(SERVICE+".d"),Path("/run/systemd/system")/(SERVICE+".d"))):
        raise Error("Custom HTTPS service overrides require manual review")
    # systemd also loads global/alias/runtime drop-ins and may retain a stale unit.
    effective=run(["systemctl","show","--all",SERVICE,"--property=FragmentPath","--property=DropInPaths",
                   "--property=NeedDaemonReload"]).stdout.decode().splitlines()
    props=dict(line.split("=",1) for line in effective if "=" in line)
    if props.get("FragmentPath")!=str(UNIT) or props.get("DropInPaths")!="" or props.get("NeedDaemonReload")!="no":
        raise Error("Effective HTTPS service differs from the managed unit; inspect systemd before SSL recovery")
    trusted(CADDY)

def current(names):
    raw=CADDY.read_bytes()
    if raw==caddyfile(names): return "auto",None
    state=SSL/"mode.json"
    if not state.exists(): raise Error("Unknown certificate configuration; refusing to replace custom Caddyfile")
    trusted(state)
    cfg=json.loads(state.read_text())
    if cfg.get("mode") not in ("dns","manual") or cfg.get("domains")!=list(names):
        raise Error("Unknown certificate configuration; refusing to replace custom Caddyfile")
    name=cfg.get("pair","")
    if not re.fullmatch(r"pair-[a-f0-9]{24}",name): raise Error("Invalid certificate directory")
    pair=SSL/name
    trusted(pair, True)
    if raw!=caddyfile(names,pair): raise Error("Custom Caddyfile; refusing to overwrite")
    return cfg["mode"],pair

def init_ssl():
    if not SSL.exists() and not SSL.is_symlink(): SSL.mkdir(mode=0o750)
    trusted(SSL,True)
    os.chown(SSL,0,grp.getgrnam("hcm-https").gr_gid)
    SSL.chmod(0o750)

def prompt(label):
    while True:
        v=input(label+" [yes/no]: ").strip().lower()
        if v in ("y","yes"): return True
        if v in ("n","no",""): return False
        print("Enter yes or no.")

def certbot_args():
    return [CERTBOT,"--config-dir",SSL/"acme","--work-dir",SSL/"work","--logs-dir",SSL/"logs","--non-interactive"]

def prepare_certbot():
    if not Path(CERTBOT).is_file() or run([CERTBOT,"plugins"],check=False).stdout.find(b"dns-cloudflare")==-1:
        if not prompt("Install Certbot and its Cloudflare DNS plugin from the OS repository?"):
            raise Error("Cancelled")
        run(["apt-get","update"],timeout=300)
        run(["apt-get","install","-y","certbot","python3-certbot-dns-cloudflare"],timeout=600)
    if run([CERTBOT,"plugins"]).stdout.find(b"dns-cloudflare")==-1: raise Error("DNS plugin unavailable")
    for name in ("acme","work","logs"):
        p=SSL/name
        if not p.exists(): p.mkdir(mode=0o700)
        trusted(p,True)
        if p.stat().st_mode & 0o077: raise Error("ACME directory must be private")

def dns_issue(names):
    prepare_certbot()
    credentials=SSL/"cloudflare.ini"
    if credentials.exists() or credentials.is_symlink(): trusted(credentials)
    if credentials.exists() and credentials.stat().st_mode & 0o077: raise Error("Unsafe Cloudflare credentials permissions")
    old_credentials=credentials.read_bytes() if credentials.exists() else None
    replacement=None
    if old_credentials is None or prompt("Replace existing restricted Cloudflare API token?"):
        with warnings.catch_warnings():
            warnings.simplefilter("error", getpass.GetPassWarning)
            try:
                token=getpass.getpass("Cloudflare API token (DNS Edit for your zone only): ").strip()
            except getpass.GetPassWarning:
                raise Error("A private terminal is required for the DNS token.") from None
        if not re.fullmatch(r"[A-Za-z0-9_-]{20,200}",token): raise Error("Invalid token format")
        replacement=("dns_cloudflare_api_token = "+token+"\n").encode()
    email=input("ACME account email: ").strip()
    if not re.fullmatch(r"[^\s@]+@[^\s@]+\.[^\s@]+",email) or email.startswith("-"):
        raise Error("A valid contact email is required")
    print("Requesting DNS-01 certificate; this may take several minutes.",flush=True)
    try:
        if replacement is not None: atomic(credentials,replacement)
        run(certbot_args()+["certonly","--dns-cloudflare","--dns-cloudflare-credentials",credentials,
                           "--dns-cloudflare-propagation-seconds","90","--agree-tos","--email",email,
                           "--cert-name",CERTNAME,"--keep-until-expiring","-d",names[0],"-d",names[1]],timeout=600)
        return lineage()
    except (Exception, KeyboardInterrupt):
        if replacement is not None:
            if old_credentials is None: credentials.unlink(missing_ok=True)
            else: atomic(credentials,old_credentials)
        raise

def lineage():
    p=SSL/"acme"/"live"/CERTNAME
    return p/"fullchain.pem",p/"privkey.pem"

def stage_pair(names, cert, key):
    # Read files only, never print private keys or put them in argv.
    cert,key=Path(cert),Path(key)
    if not cert.is_file() or not key.is_file() or cert.stat().st_size>1048576 or key.stat().st_size>1048576:
        raise Error("Certificate/key missing or too large")
    import secrets
    pair=SSL/("pair-"+secrets.token_hex(12))
    pair.mkdir(mode=0o750)
    gid=grp.getgrnam("hcm-https").gr_gid
    os.chown(pair,0,gid)
    pair.chmod(0o750)
    try:
        atomic(pair/"fullchain.pem",cert.read_bytes(),0o640,gid)
        atomic(pair/"privkey.pem",key.read_bytes(),0o640,gid)
        chain=pair/"fullchain.pem"; private=pair/"privkey.pem"
        run(["openssl","x509","-in",chain,"-noout","-checkend","86400"])
        for name in names:
            run(["openssl","verify","-purpose","sslserver","-verify_hostname",name,"-untrusted",chain,chain])
        pub=run(["openssl","x509","-in",chain,"-pubkey","-noout"]).stdout.strip()
        privpub=run(["openssl","pkey","-in",private,"-passin","pass:","-pubout"]).stdout.strip()
        if pub!=privpub: raise Error("Certificate and key do not match")
        return pair
    except (Exception, KeyboardInterrupt):
        shutil.rmtree(pair)
        raise

def local_https(names):
    for name,path,expected in ((names[0],"/health","204"),(names[1],"/mini/","200")):
        p=run(["curl","-q","--noproxy","*","--silent","--show-error","--output","/dev/null","--write-out","%{http_code}",
               "--connect-timeout","5","--max-time","10","--resolve",name+":443:127.0.0.1","https://"+name+path],check=False)
        if p.returncode or p.stdout.decode().strip()!=expected:
            raise Error("Local HTTPS health failed for "+name)

def wait_https(names, mode):
    # Caddy ACME may need several minutes to complete authorization.
    attempts = 60 if mode == "auto" else 5
    deadline = time.monotonic() + (300 if mode == "auto" else 60)
    for attempt in range(attempts):
        try:
            local_https(names)
            return
        except Error:
            remaining = deadline - time.monotonic()
            if attempt == attempts - 1 or remaining <= 0: raise
            time.sleep(min(remaining,5 if mode == "auto" else 2))

def activate(names, mode, pair, after_verify=None):
    current(names)  # refuse unknown config
    old=CADDY.read_bytes()
    state=SSL/"mode.json"
    if state.exists() or state.is_symlink(): trusted(state)
    oldmode=state.read_bytes() if state.exists() else None
    was_active=run(["systemctl","is-active","--quiet",SERVICE],check=False).returncode==0
    new=caddyfile(names,pair)
    draft=SSL/"Caddyfile.candidate"
    atomic(draft,new,0o644)
    try:
        run(["/usr/bin/caddy","validate","--config",draft,"--adapter","caddyfile"])
    except (Exception, KeyboardInterrupt):
        draft.unlink(missing_ok=True)
        raise
    try:
        atomic(CADDY,new,0o644)
        if mode!="auto":
            atomic(SSL/"mode.json",json.dumps({"mode":mode,"domains":list(names),"pair":pair.name}).encode())
        else:
            state.unlink(missing_ok=True)
        run(["systemctl","restart",SERVICE])
        wait_https(names,mode)
        if after_verify is not None:
            after_verify()
    except (Exception, KeyboardInterrupt) as exc:
        try:
            atomic(CADDY,old,0o644)
            if oldmode is not None: atomic(state,oldmode)
            else: state.unlink(missing_ok=True)
        except (Exception, KeyboardInterrupt):
            raise Error("HTTPS rollback could not restore configuration; inspect HCM files locally.") from None
        try:
            restored=run(["systemctl","restart" if was_active else "stop",SERVICE],check=False)
        except Error:
            raise Error("Prior Caddyfile restored, but HTTPS service rollback failed; inspect systemd.") from None
        if restored.returncode:
            raise Error("Prior Caddyfile restored, but HTTPS service rollback failed; inspect systemd.") from None
        detail = " ("+str(exc)+")" if isinstance(exc,Error) else ""
        raise Error("HTTPS change failed; prior Caddyfile restored."+detail+" Check local service and network.") from None
    finally:
        draft.unlink(missing_ok=True)
    print("Local certificate and HTTPS routes verified.")
    print("Verify HTTPS from a separate network; DNS-01 does not repair public port 443.")

RENEW_SERVICE=b"""[Unit]
Description=Renew HCM DNS-01 TLS certificate
[Service]
Type=oneshot
ExecStart=/usr/bin/python3 -I /usr/local/libexec/hcm-ssl.py --renew
UMask=0077
"""
RENEW_TIMER=b"""[Unit]
Description=Daily HCM DNS-01 TLS renewal
[Timer]
OnCalendar=daily
Persistent=true
RandomizedDelaySec=2h
[Install]
WantedBy=timers.target
"""

def change_timer(enable):
    timer="hcm-ssl-renew.timer"
    state=run(["systemctl","is-enabled",timer],check=False).stdout.decode().strip()
    if state not in ("enabled","disabled"):
        raise Error("Unexpected HCM renewal timer state; inspect systemd")
    active=run(["systemctl","is-active","--quiet",timer],check=False).returncode==0
    try:
        run(["systemctl","enable" if enable else "disable","--now",timer])
    except (Exception, KeyboardInterrupt):
        # enable/disable --now can partly succeed before returning an error.
        try:
            a=run(["systemctl","enable" if state=="enabled" else "disable",timer],check=False)
            b=run(["systemctl","start" if active else "stop",timer],check=False)
            if a.returncode or b.returncode: raise Error("Timer rollback failed")
        except (Exception, KeyboardInterrupt):
            raise Error("Renewal timer rollback failed; inspect systemd") from None
        raise

def install_timer():
    for p,data,mode in ((HELPER,Path(__file__).read_bytes(),0o755),(UNIT_DIR/"hcm-ssl-renew.service",RENEW_SERVICE,0o644),
                        (UNIT_DIR/"hcm-ssl-renew.timer",RENEW_TIMER,0o644)):
        if p.exists() or p.is_symlink():
            trusted(p)
            if p.read_bytes()!=data: raise Error("Existing renewal integration differs: "+str(p))
    for p,data,mode in ((HELPER,Path(__file__).read_bytes(),0o755),(UNIT_DIR/"hcm-ssl-renew.service",RENEW_SERVICE,0o644),
                        (UNIT_DIR/"hcm-ssl-renew.timer",RENEW_TIMER,0o644)):
        if not p.exists(): atomic(p,data,mode)
    run(["systemctl","daemon-reload"])
    change_timer(True)

def disable_timer():
    p=UNIT_DIR/"hcm-ssl-renew.timer"
    if p.exists() or p.is_symlink():
        trusted(p)
        if p.read_bytes()!=RENEW_TIMER: raise Error("Unknown renewal timer")
        change_timer(False)

def renew(names, force=False):
    mode,pair=current(names)
    if mode!="dns": print("DNS-01 renewal not active.");return
    require_backend()
    options = ["--force-renewal"] if force else []
    run(certbot_args()+["renew","--cert-name",CERTNAME]+options,timeout=600)
    cert,key=lineage()
    if cert.read_bytes()==(pair/"fullchain.pem").read_bytes() and key.read_bytes()==(pair/"privkey.pem").read_bytes():
        print("Current certificate retained.");return
    activate(names,"dns",stage_pair(names,cert,key))

def revoke_inactive_dns(names):
    mode, pair = current(names)
    if mode == "dns":
        raise Error("Switch to a verified replacement certificate before revoking the DNS-01 certificate.")
    cert, _ = lineage()
    if not cert.is_file():
        raise Error("No HCM DNS-01 certificate to revoke.")
    # Compare the leaf certificate identity, since chain order or formatting can differ.
    def fingerprint(path):
        return run(["openssl", "x509", "-in", path, "-noout", "-sha256", "-fingerprint"]).stdout.strip()
    if pair and fingerprint(cert) == fingerprint(pair / "fullchain.pem"):
        raise Error("The manual TLS configuration still uses that certificate.")
    require_backend()
    local_https(names)
    if not prompt("Permanently revoke the inactive HCM DNS-01 certificate and remove its renewal lineage?"):
        return
    disable_timer()
    run(certbot_args() + ["revoke", "--cert-path", cert, "--delete-after-revoke"], timeout=180)
    print("Inactive HCM DNS-01 certificate revoked and renewal lineage removed.")


def status(names):
    mode,pair=current(names)
    print("SSL mode:",mode)
    print("Domains:",", ".join(names))
    print("Caddy:",run(["systemctl","is-active",SERVICE],check=False).stdout.decode().strip())
    if pair:
        print("Certificate:", pair / "fullchain.pem")
        print("Private key path:", pair / "privkey.pem")
        print(run(["openssl","x509","-in",pair/"fullchain.pem","-noout","-dates"]).stdout.decode().strip())
    try: local_https(names);print("Local HTTPS: OK")
    except Error as e: raise Error("SSL status unhealthy: "+str(e)) from None

def require_backend():
    p=run(["curl","-q","--noproxy","*","--silent","--show-error","--output","/dev/null",
           "--write-out","%{http_code}","--connect-timeout","5","--max-time","10",
           "http://127.0.0.1:8099/health"],check=False)
    if p.returncode or p.stdout.decode().strip()!="204":
        raise Error("HCM backend is not healthy. Recover/start the existing backend only after operator approval and checking Telegram poller conflicts; SSL recovery will not start it.")

@contextmanager
def locked_configuration():
    import fcntl

    verify_managed()
    init_ssl()
    fd = os.open(SSL / "lock", os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "w") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise Error("Another HCM SSL operation is running. Retry after it finishes.") from None
        yield domains()


SSL_MENU = """HCM SSL certificate management
1. Automatic Caddy SSL
2. Cloudflare DNS-01
3. Import trusted certificate
4. Force renew DNS-01 certificate
5. Check SSL status
6. Revoke inactive DNS-01 certificate
0. Back"""


def run_choice(choice, names):
    mode, _ = current(names)
    if choice == "5":
        status(names)
    elif choice == "4":
        if mode != "dns":
            raise Error("Forced renewal is available for the active HCM DNS-01 certificate.")
        if prompt("Force renewal of the HCM DNS-01 certificate?"):
            require_backend()
            renew(names, force=True)
    elif choice == "6":
        revoke_inactive_dns(names)
    elif prompt("Change only HCM HTTPS configuration?"):
        require_backend()
        if choice == "1":
            activate(names, "auto", None, after_verify=disable_timer)
        elif choice == "2":
            cert, key = dns_issue(names)
            activate(names, "dns", stage_pair(names, cert, key), after_verify=install_timer)
        else:
            cert = input("Full certificate chain path: ").strip()
            key = input("Private key path: ").strip()
            activate(names, "manual", stage_pair(names, cert, key), after_verify=disable_timer)


def interactive_menu():
    while True:
        print(SSL_MENU)
        choice = input("Select: ").strip()
        if choice == "0":
            return
        if choice not in ("1", "2", "3", "4", "5", "6"):
            print("Choose a listed SSL action.", file=sys.stderr)
            continue
        try:
            with locked_configuration() as names:
                run_choice(choice, names)
        except Error as exc:
            print("HCM SSL: " + str(exc), file=sys.stderr)


def main():
    if os.name != "posix" or os.geteuid() != 0:
        raise Error("Run as root on Linux")
    if sys.argv[1:] == ["--renew"]:
        with locked_configuration() as names:
            renew(names)
    elif sys.argv[1:] == ["--status"]:
        with locked_configuration() as names:
            status(names)
    elif sys.argv[1:] or not sys.stdin.isatty():
        raise Error("Use an interactive terminal")
    else:
        interactive_menu()

if __name__=="__main__":
    try: main()
    except (Error,OSError,ValueError,KeyError,EOFError,KeyboardInterrupt,BlockingIOError) as e:
        print("HCM SSL: "+(str(e) if isinstance(e,Error) else "Operation stopped safely; inspect HCM SSL/Certbot logs locally."),file=sys.stderr)
        sys.exit(1)
PYHCMSSL
  chmod 600 "$work/hcm-ssl.py"
  as_root python3 -I "$work/hcm-ssl.py"
)
if [ "$SSL_MENU" = yes ]; then
  [ "$VERIFY_ONLY" = no ] && [ "$DIAGNOSE" = no ] && [ "$REPAIR" = no ] && [ -z "$PACKAGE" ] || die "--ssl cannot be combined with other options."
  ssl_menu
  exit $?
fi
if [ "$REPAIR" = yes ]; then
  [ "$VERIFY_ONLY" = no ] && [ "$DIAGNOSE" = no ] && [ -z "$PACKAGE" ] || die "--repair cannot be combined with other options."
  repair_existing
  exit $?
fi
if [ "$DIAGNOSE" = yes ]; then
  [ "$VERIFY_ONLY" = no ] && [ -z "$PACKAGE" ] || die "--diagnose cannot be combined with package options."
  diagnose
  exit $?
fi
if [ "$VERIFY_ONLY" = no ]; then
  [ ! -e /etc/hcm-go ] && [ ! -e /opt/hcm-go ] && [ ! -e /var/lib/hcm-go ] || die "Existing HCM data detected. Do not reinstall. Run this script with --diagnose; if managed files are missing, use --repair. For certificate recovery, use --ssl."
  [ -t 0 ] && [ -t 1 ] || die "Use a private interactive SSH terminal."
  [ -r /etc/os-release ] || die "Cannot identify Linux distribution."
  DIST=$(sed -n 's/^ID=//p' /etc/os-release | tr -d '"')
  case "$DIST" in ubuntu|debian) ;; *) die "Use Ubuntu or Debian with systemd, or follow the platform guide." ;; esac
  [ -d /run/systemd/system ] || die "A running systemd host is required."
  if [ "$(id -u)" -ne 0 ]; then command -v sudo >/dev/null || die "Use an account with sudo access."; fi
  printf '\n%s\n' "HCM Manager $VERSION — signed pre-release" "Target: Linux $ARCH" "Use a fresh test VPS, not an existing production installation."
  printf 'Continue with guided installation? [y/N] '
  read -r answer
  case "$answer" in y|Y|yes|YES) ;; *) die "Cancelled; nothing installed." ;; esac
fi
missing=''
for cmd in python3 openssl sha256sum; do
  command -v "$cmd" >/dev/null 2>&1 || missing="$missing $cmd"
done
if [ -z "$PACKAGE" ] || [ "$VERIFY_ONLY" = no ]; then command -v curl >/dev/null 2>&1 || missing="$missing curl"; fi
if [ "$VERIFY_ONLY" = no ]; then
  for cmd in useradd runuser systemd-analyze; do
    command -v "$cmd" >/dev/null 2>&1 || missing="$missing $cmd"
  done
fi
if [ -n "$missing" ]; then
  [ "$VERIFY_ONLY" = no ] || die "Missing verification tools:$missing"
  printf '%s\n' "Missing prerequisites:$missing"
  printf 'Install required Ubuntu/Debian packages using apt? [y/N] '
  read -r answer
  case "$answer" in y|Y|yes|YES) ;; *) die "Install prerequisites manually and retry." ;; esac
  as_root apt-get update
  as_root apt-get install -y curl ca-certificates python3 openssl passwd util-linux systemd coreutils
fi
case "$(openssl version)" in 'OpenSSL 3.'*) ;; *) die "OpenSSL 3 is required." ;; esac
WORK=$(mktemp -d)
chmod 700 "$WORK"
printf '%s\n' "Working directory: $WORK"
if [ -n "$PACKAGE" ]; then
  cp -- "$PACKAGE" "$WORK/release.tar.gz"
else
  curl --fail --show-error --location --proto '=https' --proto-redir '=https' --tlsv1.2 \
    -o "$WORK/release.tar.gz" "https://github.com/$REPO/releases/download/$VERSION/install-linux-$ARCH.tar.gz"
fi
cd "$WORK"
python3 -I - <<'PYEXTRACT'
import pathlib, tarfile
with tarfile.open("release.tar.gz", "r:gz") as archive:
    members = archive.getmembers()
    names = [m.name for m in members]
    if not (0 < len(names) < 100 and len(names) == len(set(names))
            and all(m.isfile() and pathlib.PurePosixPath(m.name).name == m.name
                    and m.name not in ("", ".", "..") and "\\" not in m.name
                    and m.size < 500_000_000 for m in members)
            and sum(m.size for m in members) < 500_000_000):
        raise SystemExit("Unsafe archive layout")
    for m in members:
        with open(m.name, "xb") as out:
            out.write(archive.extractfile(m).read())
PYEXTRACT
printf '%s  %s\n' "$PIN" release-public.pem | sha256sum -c -
openssl pkeyutl -verify -pubin -inkey release-public.pem -rawin -in manifest.json -sigfile manifest.sig
python3 -I - "$ARCH" "$VERSION" <<'PYVERIFY'
import hashlib, json, pathlib, sys
manifest = json.loads(pathlib.Path("manifest.json").read_text())
if (manifest["arch"], manifest["version"]) != tuple(sys.argv[1:]):
    raise SystemExit("Wrong release version or architecture")
files = manifest["files"]
if not {"install.sh", "setup.py", "hcm", "hcm-release", "SHA256SUMS"} <= files.keys():
    raise SystemExit("Missing required signed files")
for name, expected in files.items():
    if pathlib.PurePosixPath(name).name != name or name in ("", ".", "..") or "\\" in name:
        raise SystemExit("Invalid manifest filename")
    if hashlib.sha256(pathlib.Path(name).read_bytes()).hexdigest() != expected:
        raise SystemExit("Hash mismatch: " + name)
actual = {p.name for p in pathlib.Path(".").iterdir()}
if actual != set(files) | {"manifest.json", "manifest.sig", "release.tar.gz"}:
    raise SystemExit("Unexpected archive members")
print("All signed manifest files verified")
PYVERIFY
sha256sum -c SHA256SUMS
[ "$VERIFY_ONLY" = no ] || { printf '%s\n' "Verification passed. No installer executed. Files: $WORK"; exit 0; }
chmod u+x hcm hcm-release
if [ ! -x /usr/bin/caddy ]; then
  printf '%s\n' "Caddy is missing. Managed HTTPS requires the distribution Caddy package."
  printf 'Install Caddy for dedicated HCM HTTPS? [y/N] '
  read -r answer
  case "$answer" in
    y|Y|yes|YES)
      as_root apt-get update
      as_root apt-get install -y caddy
      printf '%s\n' "HCM needs ports 80/443 free. A newly installed stock Caddy may start automatically."
      printf 'Stop and disable ONLY the newly installed unused caddy.service? [y/N] '
      read -r answer
      case "$answer" in y|Y|yes|YES) as_root systemctl disable --now caddy.service ;; *) printf '%s\n' "Review listeners before choosing managed Caddy." ;; esac
      ;;
    *) printf '%s\n' "Use an independently configured HTTPS reverse proxy; choose no in the wizard." ;;
  esac
fi
printf '%s\n' "Before continuing: verify both hostnames resolve to the intended VPS; permit TCP 80/443 in the provider firewall and any host firewall. Do not expose 8099. See INSTALL.md."
printf '\n%s\n' "Starting the verified HCM setup wizard." "Have two DNS names, your Owner details and bot token ready." "Managed Caddy requires Caddy already installed and ports 80/443 free; otherwise prepare an existing HTTPS reverse proxy."
if ! as_root sh install.sh --trusted-key-sha256 "$PIN"; then
  printf '%s\n' "Setup stopped. Preserve data; run --diagnose. If HTTPS failed after backend setup, use --ssl." >&2
  exit 1
fi
if [ -f /etc/hcm-go/service.env ] && systemctl is-active --quiet hcm-go.service; then
  printf '\n%s\n' "Local installation completed. Running detailed diagnostics (no changes)..." "Verified installer files: $WORK"
  if diagnose; then
    printf '%s\n' "Diagnostics passed; independently test the Admin browser and send /start to the bot. Run: hcm"
  else
    printf '%s\n' "Installation is present but diagnostics reported warnings/failures. Do not reinstall; run --diagnose after resolving them."
    exit 1
  fi
else
  printf '%s\n' "Installation was cancelled or the HCM service did not start. No success is claimed."
  exit 1
fi

