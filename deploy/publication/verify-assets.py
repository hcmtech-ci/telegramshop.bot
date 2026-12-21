#!/usr/bin/env python3
"""Verify an exact public asset set and each independently signed package."""
import argparse, base64, hashlib, json, re, subprocess, tarfile, tempfile, zipfile
from pathlib import Path

p=argparse.ArgumentParser()
p.add_argument("directory",type=Path)
p.add_argument("--version",required=True)
p.add_argument("--pin",required=True)
a=p.parse_args()
if not re.fullmatch(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)_hcm",a.version) or not re.fullmatch(r"[a-f0-9]{64}",a.pin):
    raise SystemExit("Invalid version or trusted fingerprint")
def sha(raw): return hashlib.sha256(raw).hexdigest()
def file(n):
    f=a.directory/n
    if f.is_symlink() or not f.is_file(): raise SystemExit("Missing regular asset")
    return f
linux={"hcm","hcm-release","hcm-go-launch","hcm-go.service","hcm.sig","release-key.txt","release-public.pem","install.sh","update.sh","rollback.sh","manage.py","setup.py","hcm-cli.sh","hcm-manager.py","hcm-ssl.py", "hcm-docker.sh","CLI.md","INSTALL.md","ROLLBACK.md","README.md","CHANGELOG.md","UPDATE.md","RELEASE-NOTES.md","SHA256SUMS","hcm-update-worker.py","hcm-update.service","hcm-update.path","HCM-ENHANCEMENTS.md"}
windows={"hcm","hcm.sig","release-public.pem","install-windows.ps1","WINDOWS-INSTALL.md","hcm-manage.ps1","hcm.cmd","CLI.md"}
expected={"release-public.pem","RELEASE-NOTES.md","SHA256SUMS"}
for arch in ("amd64","arm64"):
    expected.update({"manifest-linux-"+arch+".json","manifest-linux-"+arch+".sig","install-linux-"+arch+".tar.gz","install-windows-"+arch+".zip"})
    expected.update("linux-"+arch+"-"+n for n in ("hcm","hcm.sig","release-key.txt"))
if not a.directory.is_dir() or {f.name for f in a.directory.iterdir()} != expected:
    raise SystemExit("Unexpected or missing release assets")
for n in expected: file(n)
key=file("release-public.pem")
if sha(key.read_bytes())!=a.pin: raise SystemExit("Key fingerprint mismatch")
def verify_sig(message,signature):
    with tempfile.TemporaryDirectory() as tmp:
        m=Path(tmp)/"message"; s=Path(tmp)/"signature"
        m.write_bytes(message); s.write_bytes(signature)
        subprocess.run(["openssl","pkeyutl","-verify","-pubin","-inkey",str(key.resolve()),"-rawin","-in",str(m),"-sigfile",str(s)],check=True,stdout=subprocess.DEVNULL)
def verify_package(name,platform,arch):
    entries={}
    def add(n,size,read):
        if n not in (linux if platform=="linux" else windows)|{"manifest.json","manifest.sig"} or n in entries or size>256*1024*1024:
            raise SystemExit("Invalid package member")
        entries[n]=read()
    if platform=="linux":
        with tarfile.open(file(name),"r:gz") as archive:
            for item in archive:
                if not item.isfile(): raise SystemExit("Invalid tar member")
                add(item.name,item.size,lambda:archive.extractfile(item).read())
    else:
        with zipfile.ZipFile(file(name)) as archive:
            for item in archive.infolist():
                if item.is_dir() or (item.external_attr >> 16) & 0o170000 == 0o120000:
                    raise SystemExit("Invalid zip member")
                add(item.filename,item.file_size,lambda:archive.read(item))
    files=linux if platform=="linux" else windows
    if set(entries)!=files|{"manifest.json","manifest.sig"}: raise SystemExit("Incomplete package")
    if entries["release-public.pem"]!=key.read_bytes(): raise SystemExit("Package key mismatch")
    verify_sig(entries["manifest.json"],entries["manifest.sig"])
    m=json.loads(entries["manifest.json"])
    if m["version"]!=a.version or m["arch"]!=arch or (platform=="windows" and m.get("platform")!="windows") or set(m["files"])!=files:
        raise SystemExit("Package identity mismatch")
    if any(sha(entries[n])!=m["files"][n] for n in files): raise SystemExit("Package hash mismatch")
    msg=("hcm-release-v1\n"+a.version+"\n"+m["files"]["hcm"]+"\n").encode()
    verify_sig(msg,base64.b64decode(entries["hcm.sig"],validate=False))
for arch in ("amd64","arm64"):
    m=file("manifest-linux-"+arch+".json").read_bytes()
    verify_sig(m,file("manifest-linux-"+arch+".sig").read_bytes())
    obj=json.loads(m)
    if obj["version"]!=a.version or obj["arch"]!=arch: raise SystemExit("Identity mismatch")
    for n in ("hcm","hcm.sig","release-key.txt"):
        if sha(file("linux-"+arch+"-"+n).read_bytes())!=obj["files"][n]: raise SystemExit("Hash mismatch")
    verify_package("install-linux-"+arch+".tar.gz","linux",arch)
    verify_package("install-windows-"+arch+".zip","windows",arch)
lines=file("SHA256SUMS").read_text(encoding="ascii").splitlines()
want=[sha(file(n).read_bytes())+"  "+n for n in sorted(expected-{"SHA256SUMS"})]
if lines!=want: raise SystemExit("Checksum inventory mismatch")
print("All signed packages, update assets and checksums verified")

