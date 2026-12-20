#!/usr/bin/env python3
"""Root-only Linux smoke test. All writes and the transient service are isolated."""
import argparse
import base64
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import pwd
import secrets
import shutil
import socket
import subprocess
import sys
import time
import urllib.request

def call(args, **kw):
    p=subprocess.run(list(map(str,args)), stdout=subprocess.PIPE, stderr=subprocess.PIPE, **kw)
    if p.returncode: raise RuntimeError("Failed: " + Path(str(args[0])).name)
    return p.stdout

def main():
    p=argparse.ArgumentParser()
    p.add_argument("root",type=Path)
    p.add_argument("old_package",type=Path)
    p.add_argument("overlay",type=Path)
    a=p.parse_args()
    root=a.root.resolve()
    if os.geteuid()!=0 or root.parent!=Path("/var/tmp") or not root.name.startswith("hcm-guided-test-"):
        raise SystemExit("Use a new isolated /var/tmp/hcm-guided-test-* directory as root")
    root.mkdir(mode=0o755,exist_ok=False)
    root.chmod(0o755)
    pkg=root/"package";shutil.copytree(a.old_package,pkg)
    for f in a.overlay.iterdir():
        if f.is_file(): shutil.copyfile(f,pkg/f.name)
    # Ephemeral test-only signing identity; never use production private keys here.
    key=root/"test-private.pem"
    call(["openssl","genpkey","-algorithm","ED25519","-out",key]);key.chmod(0o600)
    pub=call(["openssl","pkey","-in",key,"-pubout"])
    der=call(["openssl","pkey","-in",key,"-pubout","-outform","DER"])
    (pkg/"release-public.pem").write_bytes(pub)
    (pkg/"release-key.txt").write_bytes(base64.b64encode(der[-32:])+b"\n")
    sha=lambda f:hashlib.sha256(f.read_bytes()).hexdigest()
    msg=root/"message"
    msg.write_text("hcm-release-v1\nv1.0.0_hcm\n"+sha(pkg/"hcm")+"\n")
    sig=call(["openssl","pkeyutl","-sign","-rawin","-inkey",key,"-in",msg])
    (pkg/"hcm.sig").write_bytes(base64.b64encode(sig)+b"\n")
    names=sorted(f.name for f in pkg.iterdir() if f.name not in ("manifest.json","manifest.sig","SHA256SUMS"))
    (pkg/"SHA256SUMS").write_text("".join(sha(pkg/n)+"  "+n+"\n" for n in names))
    names.append("SHA256SUMS")
    manifest={"version":"v1.0.0_hcm","arch":"amd64","files":{n:sha(pkg/n) for n in names}}
    (pkg/"manifest.json").write_text(json.dumps(manifest,sort_keys=True,indent=2)+"\n")
    call(["openssl","pkeyutl","-sign","-rawin","-inkey",key,"-in",pkg/"manifest.json","-out",pkg/"manifest.sig"])
    key.unlink()  # Remove only the ephemeral test signing key.
    pin=sha(pkg/"release-public.pem")
    spec=importlib.util.spec_from_file_location("guided_setup",pkg/"setup.py")
    setup=importlib.util.module_from_spec(spec);spec.loader.exec_module(setup)
    setup.PIN=pin
    setup.verify(pin)
    print("PASS signed test package verified",flush=True)
    sandbox=root/"sandbox";sandbox.mkdir(mode=0o755);(sandbox/"etc").mkdir()
    setup.CONFIG=sandbox/"etc/hcm-go";setup.DATA=sandbox/"var/lib/hcm-go"
    setup.QUEUE=sandbox/"var/lib/hcm-update-queue";setup.STATUS=sandbox/"var/lib/hcm-update-status"
    setup.BACKUPS=sandbox/"var/lib/hcm-update-backups";setup.UNIT=sandbox/"etc/systemd/system"
    setup.LIB=sandbox/"usr/local/libexec";setup.RELEASE=sandbox/"opt/hcm-go"
    setup.CLI=sandbox/"usr/local/bin/hcm"
    setup.fresh_paths=lambda managed: None
    nobody=pwd.getpwnam("nobody")
    def owner_dir(path,user,mode):
        path.mkdir(mode=mode,parents=True);os.chown(path,nobody.pw_uid,nobody.pw_gid);path.chmod(mode)
    setup.owner_dir=owner_dir
    with socket.socket() as s:
        s.bind(("127.0.0.1",0));port=s.getsockname()[1]
    setup.BIND="127.0.0.1:"+str(port)
    unit=root.name
    active=False
    def command(*args,**kw):
        nonlocal active
        args=list(map(str,args))
        if "data" in kw: kw["input"]=kw.pop("data")
        if args[0]=="useradd": return b""
        if args[0]=="systemd-analyze": return b""
        if args[0]=="systemctl":
            if args[1:]==["start","hcm-go.service"]:
                app=setup.RELEASE/"releases/v1.0.0_hcm/hcm"
                result=call(["systemd-run","--quiet","--collect","--unit="+unit,"--property=User=nobody",
                    "--property=NoNewPrivileges=yes","--property=MemoryMax=256M",
                    "--property=EnvironmentFile="+str(setup.CONFIG/"service.env"),app,"serve"])
                active=True
                return result
            if args[1]=="stop" and active:
                call(["systemctl","stop",unit]);active=False
            return b""
        if len(args)>2 and args[1]=="-B" and args[2].endswith("manage.py"):
            args+=["--root",str(sandbox)]
        if args[0]=="runuser":
            args[2]="nobody"
        return call(args,**kw)
    setup.command=command
    real_health=setup.health
    def health(url,seconds):
        if url.startswith("https://"):
            print("SIMULATED external TLS endpoint",flush=True)
        else: real_health(url,seconds)
    setup.health=health
    try:
        setup.install(pin,"admin.example.test","mini.example.test","example/release","fixture-owner","901",
                      secrets.token_urlsafe(32),"123456:"+secrets.token_urlsafe(24),False,False)
        assert (setup.BACKUPS/"initial.backup.enc").is_file()
        assert (setup.BACKUPS/"initial.backup.enc.config.enc").is_file()
        assert (setup.DATA/"data/admin.sqlite3").is_file()
        assert (setup.CLI).is_file()
        print("PASS real database bootstrap, encrypted backup, file installation and isolated systemd health",flush=True)
    finally:
        if active: call(["systemctl","stop",unit])
    print("PASS stopped only the dedicated transient service; retained test evidence",flush=True)

if __name__=="__main__": main()

