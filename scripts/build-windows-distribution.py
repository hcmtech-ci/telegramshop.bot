#!/usr/bin/env python3
"""Build a Windows-only signed distribution offline. Use an Owner-controlled key."""
import argparse
import base64
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tempfile

def sha(path):
    h=hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda:f.read(1024*1024),b""): h.update(chunk)
    return h.hexdigest()

SIGNING_PASSWORD = None

def ssl(*args):
    return subprocess.run(["openssl",*map(str,args),*(["-passin","stdin"] if SIGNING_PASSWORD else [])],input=(SIGNING_PASSWORD+b"\n") if SIGNING_PASSWORD else None,check=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE).stdout

def main():
    global SIGNING_PASSWORD
    p=argparse.ArgumentParser()
    for n in ("source","app","signing-key","output"): p.add_argument("--"+n,type=Path,required=True)
    p.add_argument("--arch",choices=("amd64","arm64"),required=True)
    p.add_argument("--version",required=True)
    p.add_argument("--signing-key-stdin",action="store_true")
    a=p.parse_args()
    if a.signing_key_stdin:
        import sys
        SIGNING_PASSWORD=sys.stdin.buffer.readline(4097).rstrip(b"\r\n")
        if not SIGNING_PASSWORD or len(SIGNING_PASSWORD)>4096: p.error("Invalid signing passphrase")
    version=(a.source/"migration/go-prototype/hcm-version.txt").read_text(encoding="utf-8").strip()
    if a.version!=version: p.error("Version must match the embedded version")
    der=ssl("pkey","-in",a.signing_key,"-pubout","-outform","DER")
    if len(der)!=44 or not der.startswith(bytes.fromhex("302a300506032b6570032100")): p.error("Ed25519 key required")
    pem=ssl("pkey","-in",a.signing_key,"-pubout").replace(b"\r\n",b"\n")
    pinned=a.source/"deploy/publication/release-public.pem"
    if not pinned.is_file() or hashlib.sha256(pem).digest()!=hashlib.sha256(pinned.read_bytes()).digest(): p.error("Signing key does not match the pinned production public key")
    a.output.mkdir(parents=True,exist_ok=False)
    out=a.output
    shutil.copyfile(a.app,out/"hcm")
    shutil.copyfile(a.source/"deploy/install-windows.ps1",out/"install-windows.ps1")
    shutil.copyfile(a.source/"deploy/windows-install.md",out/"WINDOWS-INSTALL.md")
    for source,target in (("deploy/hcm-manage.ps1","hcm-manage.ps1"),("deploy/hcm.cmd","hcm.cmd"),
                          ("deploy/public-distribution/CLI.md","CLI.md")):
        shutil.copyfile(a.source/source,out/target)
    (out/"release-public.pem").write_bytes(pem)
    with tempfile.TemporaryDirectory() as tmp:
        msg=Path(tmp)/"message"
        msg.write_bytes(("hcm-release-v1\n"+version+"\n"+sha(out/"hcm")+"\n").encode())
        sig=ssl("pkeyutl","-sign","-rawin","-inkey",a.signing_key,"-in",msg)
        (out/"hcm.sig").write_bytes(base64.b64encode(sig)+b"\n")
    files={f.name:sha(f) for f in sorted(out.iterdir())}
    (out/"manifest.json").write_text(json.dumps(dict(version=version,platform="windows",arch=a.arch,files=files),sort_keys=True,indent=2)+"\n",encoding="utf-8",newline="\n")
    ssl("pkeyutl","-sign","-rawin","-inkey",a.signing_key,"-in",out/"manifest.json","-out",out/"manifest.sig")
    print("Windows distribution prepared; fingerprint",sha(out/"release-public.pem"))

if __name__=="__main__": main()
