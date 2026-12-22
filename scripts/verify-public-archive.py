#!/usr/bin/env python3
"""Verify a public release archive with an independently supplied key fingerprint."""
import argparse
import base64
import hashlib
import json
from pathlib import Path
import re
import tarfile

from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey

FILES = {"hcm", "hcm-release", "hcm-go-launch", "hcm-go.service", "hcm.sig",
         "release-key.txt", "release-public.pem", "install.sh", "update.sh", "rollback.sh",
         "manage.py", "setup.py", "hcm-cli.sh", "hcm-manager.py", "hcm-ssl.py", "hcm-docker.sh", "CLI.md", "INSTALL.md", "ROLLBACK.md", "README.md", "CHANGELOG.md", "UPDATE.md", "RELEASE-NOTES.md", "SHA256SUMS", "hcm-update-worker.py", "hcm-update.service", "hcm-update.path", "HCM-ENHANCEMENTS.md"}


def main():
    p = argparse.ArgumentParser()
    p.add_argument("archive", type=Path)
    p.add_argument("--trusted-key-sha256", required=True)
    a = p.parse_args()
    if not re.fullmatch("[0-9a-fA-F]{64}", a.trusted_key_sha256):
        raise SystemExit("Invalid fingerprint")
    entries = {}
    with tarfile.open(a.archive, "r:gz") as tar:
        for member in tar:
            name = member.name.removeprefix("./")
            if member.isdir() and name in ("", "."):
                continue
            if not member.isfile() or name in entries or name not in FILES | {"manifest.json", "manifest.sig"}:
                raise SystemExit("Unexpected archive member")
            if member.size > 256 * 1024 * 1024:
                raise SystemExit("Oversized archive member")
            entries[name] = tar.extractfile(member).read()
    if set(entries) != FILES | {"manifest.json", "manifest.sig"}:
        raise SystemExit("Missing archive members")
    if hashlib.sha256(entries["release-public.pem"]).hexdigest() != a.trusted_key_sha256.lower():
        raise SystemExit("Public key fingerprint mismatch")
    key = serialization.load_pem_public_key(entries["release-public.pem"])
    if not isinstance(key, Ed25519PublicKey):
        raise SystemExit("Unexpected signing key type")
    key.verify(entries["manifest.sig"], entries["manifest.json"])
    m = json.loads(entries["manifest.json"])
    if set(m) != {"version", "arch", "files"} or set(m["files"]) != FILES:
        raise SystemExit("Invalid manifest")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}", m["version"]) or m["arch"] not in ("amd64", "arm64"):
        raise SystemExit("Invalid release identity")
    for name, expected in m["files"].items():
        if hashlib.sha256(entries[name]).hexdigest() != expected:
            raise SystemExit("Hash mismatch: " + name)
    raw = key.public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)
    if base64.b64decode(entries["release-key.txt"], validate=False) != raw:
        raise SystemExit("Application verification key mismatch")
    message = ("hcm-release-v1\n" + m["version"] + "\n" + m["files"]["hcm"] + "\n").encode()
    key.verify(base64.b64decode(entries["hcm.sig"]), message)
    print(f"Verified {len(entries)} files, manifest and application signature ({m['arch']})")


if __name__ == "__main__":
    main()
