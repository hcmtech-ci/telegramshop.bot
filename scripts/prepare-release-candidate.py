#!/usr/bin/env python3
"""Assemble a public candidate from already signed packages; never signs or publishes."""
import argparse, hashlib, subprocess, sys, tarfile, zipfile
from pathlib import Path

def sha(p):
    h=hashlib.sha256()
    with p.open("rb") as f:
        for b in iter(lambda:f.read(1048576),b""): h.update(b)
    return h.hexdigest()

def main():
    p=argparse.ArgumentParser()
    p.add_argument("--packages",type=Path,required=True)
    p.add_argument("--output",type=Path,required=True)
    p.add_argument("--version",required=True)
    p.add_argument("--pin",required=True)
    a=p.parse_args()
    root=Path(__file__).resolve().parents[1]
    a.output.mkdir(parents=True,exist_ok=False)
    for arch in ("amd64","arm64"):
        for osname in ("linux","windows"):
            pkg=a.packages/("package-"+osname+"-"+arch)
            if osname=="linux":
                subprocess.run([sys.executable,str(root/"scripts/prepare-update-assets.py"),str(pkg),str(a.output/("temporary-"+arch)),"--trusted-key-sha256",a.pin],check=True)
                temp=a.output/("temporary-"+arch)
                for f in temp.iterdir(): f.replace(a.output/f.name)
                temp.rmdir()
                with tarfile.open(a.output/("install-linux-"+arch+".tar.gz"),"w:gz") as t:
                    for f in sorted(pkg.iterdir()):
                        info=t.gettarinfo(str(f),arcname=f.name)
                        info.mode=0o755 if f.name in {"hcm","hcm-release","install.sh","update.sh","rollback.sh","hcm-go-launch","hcm-cli.sh"} else 0o644
                        with f.open("rb") as stream: t.addfile(info,stream)
            else:
                with zipfile.ZipFile(a.output/("install-windows-"+arch+".zip"),"w",zipfile.ZIP_DEFLATED,compresslevel=6) as z:
                    for f in sorted(pkg.iterdir()): z.write(f,f.name)
    (a.output/"release-public.pem").write_bytes((a.packages/"package-linux-amd64/release-public.pem").read_bytes())
    (a.output/"RELEASE-NOTES.md").write_bytes((a.packages/"package-linux-amd64/RELEASE-NOTES.md").read_bytes())
    (a.output/"SHA256SUMS").write_text("".join(sha(f)+"  "+f.name+"\n" for f in sorted(a.output.iterdir(), key=lambda f:f.name)),encoding="ascii")
    subprocess.run([sys.executable,str(root/"deploy/publication/verify-assets.py"),str(a.output),"--version",a.version,"--pin",a.pin],check=True)

if __name__=="__main__": main()

