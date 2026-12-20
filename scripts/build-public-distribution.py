#!/usr/bin/env python3
"""Offline publisher tool. Never include the private signing key in the output."""
import argparse
import base64
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import tempfile


def sha(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


SIGNING_PASSWORD = None

def openssl(*args):
    return subprocess.run(["openssl", *map(str, args), *(["-passin", "stdin"] if SIGNING_PASSWORD else [])], input=(SIGNING_PASSWORD + b"\n") if SIGNING_PASSWORD else None, check=True,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout


def main():
    global SIGNING_PASSWORD
    p = argparse.ArgumentParser()
    for name in ("source", "app", "tool", "signing-key", "output"):
        p.add_argument("--" + name, required=True, type=Path)
    p.add_argument("--version", required=True)
    p.add_argument("--signing-key-stdin", action="store_true", help="Read encrypted key passphrase from stdin")
    p.add_argument("--arch", choices=["amd64", "arm64"], required=True)
    a = p.parse_args()
    if a.signing_key_stdin:
        import sys
        SIGNING_PASSWORD = sys.stdin.buffer.readline(4097).rstrip(b"\r\n")
        if not SIGNING_PASSWORD or len(SIGNING_PASSWORD) > 4096: p.error("Invalid signing passphrase")
    official = (a.source / "migration/go-prototype/hcm-version.txt").read_text(encoding="utf-8").strip()
    if not re.fullmatch(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)_hcm", official) or a.version != official:
        p.error("Version must match the official embedded build version")
    public = openssl("pkey", "-in", a.signing_key, "-pubout", "-outform", "DER")
    prefix = bytes.fromhex("302a300506032b6570032100")
    if not public.startswith(prefix) or len(public) != len(prefix) + 32:
        p.error("An Ed25519 signing key is required")
    pem = openssl("pkey", "-in", a.signing_key, "-pubout").replace(b"\r\n", b"\n")
    pinned = a.source / "deploy/publication/release-public.pem"
    if not pinned.is_file() or hashlib.sha256(pem).digest() != hashlib.sha256(pinned.read_bytes()).digest():
        p.error("Signing key does not match the pinned production public key")
    a.output.mkdir(parents=True, exist_ok=False)
    d = a.output
    template = a.source / "deploy/public-distribution"
    for name in ("manage.py", "setup.py", "hcm-cli.sh", "hcm-manager.py", "hcm-docker.sh", "CLI.md", "install.sh", "update.sh", "rollback.sh", "INSTALL.md", "ROLLBACK.md", "README.md", "CHANGELOG.md", "UPDATE.md", "RELEASE-NOTES.md"):
        shutil.copyfile(template / name, d / name)
    for source, target in (("update-worker.py", "hcm-update-worker.py"),
                           ("hcm-update.service", "hcm-update.service"),
                           ("hcm-update.path", "hcm-update.path"),
                           ("hcm-enhancement-guide.md", "HCM-ENHANCEMENTS.md")):
        shutil.copyfile(a.source / "deploy" / source, d / target)
    shutil.copyfile(a.source / "deploy/hcm-go.service", d / "hcm-go.service")
    shutil.copyfile(a.source / "deploy/hcm-go-launch.sh", d / "hcm-go-launch")
    shutil.copyfile(a.app, d / "hcm")
    shutil.copyfile(a.tool, d / "hcm-release")
    # Windows worktrees and OpenSSL may use CRLF. Unix scripts and systemd
    # units must be shipped with LF before checksums and signatures are made.
    for item in d.iterdir():
        if item.name not in {"hcm", "hcm-release"}:
            item.write_bytes(item.read_bytes().replace(b"\r\n", b"\n"))
    (d / "hcm").chmod(0o755)
    (d / "hcm-release").chmod(0o755)
    (d / "release-public.pem").write_bytes(pem)
    (d / "release-key.txt").write_text(base64.b64encode(public[len(prefix):]).decode() + "\n", encoding="ascii", newline="\n")
    with tempfile.TemporaryDirectory() as tmp:
        message = Path(tmp) / "message"
        message.write_bytes(("hcm-release-v1\n" + a.version + "\n" + sha(d / "hcm") + "\n").encode())
        sig = openssl("pkeyutl", "-sign", "-rawin", "-inkey", a.signing_key, "-in", message)
        (d / "hcm.sig").write_text(base64.b64encode(sig).decode() + "\n", encoding="ascii", newline="\n")
        names = sorted(x.name for x in d.iterdir())
        (d / "SHA256SUMS").write_text("".join(sha(d / n) + "  " + n + "\n" for n in names), encoding="ascii", newline="\n")
        files = {n: sha(d / n) for n in sorted(names + ["SHA256SUMS"])}
        (d / "manifest.json").write_text(json.dumps({"version": a.version, "arch": a.arch, "files": files},
                                                   sort_keys=True, indent=2) + "\n", encoding="utf-8", newline="\n")
        openssl("pkeyutl", "-sign", "-rawin", "-inkey", a.signing_key, "-in",
                d / "manifest.json", "-out", d / "manifest.sig")
    print("Public signing-key fingerprint:", sha(d / "release-public.pem"))


if __name__ == "__main__":
    main()
