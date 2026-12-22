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
ACME_CLIENTS = (Path("/usr/local/bin/acme.sh"), Path("/root/.acme.sh/acme.sh"))
PENDING_CADDYFILE = b"# HCM HTTPS pending. Activate a verified certificate with hcm ssl.\n"

class Error(Exception):
    pass

def run(args, timeout=60, *, check=True, env=None):
    try:
        p = subprocess.run(list(map(str,args)), stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                           timeout=timeout, check=False, stdin=subprocess.DEVNULL, env=env)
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

def caddyfile(names, pair=None, explicit=False):
    admin, mini = names
    tls = "" if pair is None else f"    tls {pair}/fullchain.pem {pair}/privkey.pem\n"
    options = "    auto_https off\n" if explicit else ""
    scheme = "https://" if explicit else ""
    return (f"{{\n    admin off\n{options}}}\n{scheme}{admin} {{\n{tls}    reverse_proxy 127.0.0.1:8099\n}}\n"
            f"{scheme}{mini} {{\n{tls}    @mini path /mini /mini/* /api/mini/*\n    handle @mini {{\n"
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
    if raw == PENDING_CADDYFILE: return "pending", None
    if raw==caddyfile(names): return "auto",None
    state=SSL/"mode.json"
    if not state.exists(): raise Error("Unknown certificate configuration; refusing to replace custom Caddyfile")
    trusted(state)
    cfg=json.loads(state.read_text())
    if cfg.get("mode") not in ("dns","manual","acme") or cfg.get("domains")!=list(names):
        raise Error("Unknown certificate configuration; refusing to replace custom Caddyfile")
    name=cfg.get("pair","")
    if not re.fullmatch(r"pair-[a-f0-9]{24}",name): raise Error("Invalid certificate directory")
    pair=SSL/name
    trusted(pair, True)
    if raw!=caddyfile(names,pair,explicit=cfg.get("explicit") is True): raise Error("Custom Caddyfile; refusing to overwrite")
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
    explicit = mode in ("acme", "manual")
    new=caddyfile(names,pair,explicit=explicit)
    enable_https = explicit and run(["systemctl", "is-enabled", SERVICE], check=False).stdout.decode().strip() == "disabled"
    enabled_here = False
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
            atomic(SSL/"mode.json",json.dumps({"mode":mode,"domains":list(names),"pair":pair.name, "explicit":explicit}).encode())
        else:
            state.unlink(missing_ok=True)
        run(["systemctl","restart",SERVICE])
        wait_https(names,mode)
        if enable_https:
            enabled_here = True
            run(["systemctl", "enable", SERVICE])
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
            if enabled_here:
                run(["systemctl", "disable", SERVICE])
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
    print("Verify both HTTPS hostnames from a separate network.")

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

def acme_paths():
    home = SSL / "acme-sh"
    for path in (home, home / "certs"):
        path.mkdir(mode=0o700, exist_ok=True)
        trusted(path, True)
        if path.stat().st_mode & 0o077:
            raise Error("acme.sh state must be private.")
    return home, home / "certs"


def acme_command(action, *parameters, allow_skip=False, cloudflare_token=None):
    client = next((path for path in ACME_CLIENTS if path.is_file()), None)
    if client is None:
        raise Error("Install a trusted acme.sh client and socat, then retry hcm ssl.")
    trusted(client)
    home, certificates = acme_paths()
    env = {"HOME": str(home), "PATH": "/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
    if cloudflare_token is not None:
        plugin = client.parent / "dnsapi/dns_cf.sh"
        if not plugin.is_file():
            raise Error("The trusted acme.sh installation needs its Cloudflare dns_cf plugin.")
        trusted(plugin)
        env["CF_Token"] = cloudflare_token
    result = run([client, "--home", client.parent, "--config-home", home,
                  "--cert-home", certificates, "--log", home / "acme.log", action, *parameters], timeout=600, check=False, env=env)
    if result.returncode != 0 and not (allow_skip and result.returncode == 2):
        raise Error("acme.sh " + action + " failed (exit " + str(result.returncode) +
                    "). Inspect the private log at " + str(home / "acme.log") +
                    ". Check DNS and the selected challenge prerequisites. HCM remains installed.")
    return result


def acme_snapshot(names, active=None):
    home, _ = acme_paths()
    cert, key = home / "fullchain.pem", home / "privkey.pem"
    for path in (cert, key):
        if path.exists() or path.is_symlink():
            trusted(path)
        atomic(path, b"")
    acme_command("--install-cert", "--ecc", "-d", names[0],
                 "--fullchain-file", cert, "--key-file", key, "--reloadcmd", "")
    if active and all(path.read_bytes() == (active / path.name).read_bytes() for path in (cert, key)):
        return None
    return stage_pair(names, cert, key)


def read_cloudflare_token():
    with warnings.catch_warnings():
        warnings.simplefilter("error", getpass.GetPassWarning)
        try:
            token = getpass.getpass("Scoped Cloudflare DNS API token: ").strip()
        except getpass.GetPassWarning:
            raise Error("Use a private terminal for the DNS token.") from None
    if not re.fullmatch(r"[A-Za-z0-9_-]{20,200}", token):
        raise Error("Invalid Cloudflare token format.")
    return token


def issue_acme(names, challenge="http"):
    require_backend()
    if not Path("/usr/bin/caddy").is_file():
        raise Error("Install Caddy as a certificate-only proxy before activating HTTPS.")
    token = None
    if challenge == "http":
        if shutil.which("socat") is None:
            raise Error("Install socat before using the standalone ACME challenge.")
        options = ["--standalone", "--httpport", "80"]
    elif challenge == "dns":
        options = ["--dns", "dns_cf"]
        token = read_cloudflare_token()
    else:
        raise Error("Unknown ACME challenge.")
    acme_command("--issue", "--server", "letsencrypt", *options,
                 "--keylength", "ec-256", "-d", names[0], "-d", names[1],
                 allow_skip=True, cloudflare_token=token)
    activate(names, "acme", acme_snapshot(names), after_verify=install_timer)


def choose_acme_challenge(names):
    print("1. Standalone HTTP-01 (public TCP 80)")
    print("2. Cloudflare DNS-01 (no inbound TCP 80 needed)")
    print("0. Back")
    choice = input("Select ACME challenge: ").strip()
    if choice == "0":
        return
    if choice not in ("1", "2"):
        raise Error("Choose a listed ACME challenge.")
    if prompt("Issue and activate an acme.sh certificate for both HCM hostnames?"):
        issue_acme(names, challenge="http" if choice == "1" else "dns")


def renew(names, force=False):
    mode,pair=current(names)
    if mode == "acme":
        require_backend()
        options = ["--force"] if force else []
        acme_command("--renew", "--ecc", "-d", names[0], *options, allow_skip=True)
        staged = acme_snapshot(names, active=pair)
        if staged is None:
            print("The active acme.sh certificate already matches the saved certificate.")
        else:
            activate(names, "acme", staged)
        return
    if mode != "dns":
        print("Managed certificate renewal is not active.")
        return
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
    if mode == "pending":
        print("Public HTTPS is pending. Run hcm ssl to issue or import a certificate.")
        return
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
1. Issue certificate with acme.sh
2. Renew an existing legacy DNS-01 certificate
3. Select or import certificate
4. Force renew active managed certificate
5. Check SSL status
6. Revoke inactive DNS-01 certificate
0. Back"""


def select_certificate(names):
    cert, key = lineage()
    available = cert.is_file() and key.is_file()
    print("1. Use existing HCM DNS-01 certificate" + ("" if available else " (unavailable)"))
    print("2. Enter certificate and key paths")
    print("0. Back")
    choice = input("Select certificate source: ").strip()
    if choice == "0":
        return
    if choice == "1":
        if not available:
            raise Error("No HCM DNS-01 certificate is available. Issue one first.")
        mode, configure_timer = "dns", install_timer
    elif choice == "2":
        cert = input("Full certificate chain path: ").strip()
        key = input("Private key path: ").strip()
        mode, configure_timer = "manual", disable_timer
    else:
        raise Error("Choose a listed certificate source.")
    if not prompt("Apply this certificate to both HCM hostnames?"):
        return
    require_backend()
    activate(names, mode, stage_pair(names, cert, key), after_verify=configure_timer)


def run_choice(choice, names):
    mode, _ = current(names)
    print("Admin hostname:", names[0])
    print("Mini App hostname:", names[1])
    if choice == "5":
        status(names)
    elif choice == "4":
        if mode not in ("dns", "acme"):
            raise Error("Forced renewal requires an active HCM-managed certificate.")
        if prompt("Force renewal of the active HCM certificate?"):
            renew(names, force=True)
    elif choice == "6":
        revoke_inactive_dns(names)
    elif choice == "3":
        select_certificate(names)
    elif choice == "2":
        if mode != "dns":
            raise Error("Legacy DNS-01 renewal requires an active Certbot certificate.")
        renew(names)
    elif choice == "1":
        choose_acme_challenge(names)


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
