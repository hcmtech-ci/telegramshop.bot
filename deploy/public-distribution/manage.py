#!/usr/bin/env python3
"""Install a verified HCM binary release. Configuration and data are never replaced."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import subprocess
import sys

FILES = {"hcm", "hcm-release", "hcm-go-launch", "hcm-go.service", "hcm.sig",
         "release-key.txt", "release-public.pem", "install.sh", "update.sh", "rollback.sh", "manage.py", "setup.py", "hcm-cli.sh", "hcm-manager.py", "hcm-ssl.py", "hcm-docker.sh", "CLI.md",
         "INSTALL.md", "ROLLBACK.md", "README.md", "CHANGELOG.md", "UPDATE.md", "RELEASE-NOTES.md", "SHA256SUMS", "hcm-update-worker.py", "hcm-update.service", "hcm-update.path", "HCM-ENHANCEMENTS.md"}


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def regular(path):
    if path.is_symlink() or not path.is_file():
        raise ValueError("Missing or non-regular release file")


def verify(base, pin):
    if not re.fullmatch(r"[0-9a-fA-F]{64}", pin):
        raise ValueError("A trusted public-key SHA-256 is required")
    for name in FILES | {"manifest.json", "manifest.sig", "release-public.pem"}:
        regular(base / name)
    if digest(base / "release-public.pem") != pin.lower():
        raise ValueError("Public key does not match the independently trusted fingerprint")
    subprocess.run(["openssl", "pkeyutl", "-verify", "-pubin", "-inkey",
                    str(base / "release-public.pem"), "-rawin", "-in",
                    str(base / "manifest.json"), "-sigfile", str(base / "manifest.sig")],
                   check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    manifest = json.loads((base / "manifest.json").read_text(encoding="utf-8"))
    if set(manifest) != {"version", "arch", "files"} or set(manifest["files"]) != FILES:
        raise ValueError("Unexpected manifest contents")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}", manifest["version"]):
        raise ValueError("Invalid version")
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
    if arch is None or manifest["arch"] != arch:
        raise ValueError("Release architecture does not match host")
    for name, expected in manifest["files"].items():
        if not re.fullmatch(r"[0-9a-f]{64}", expected) or digest(base / name) != expected:
            raise ValueError("Release checksum mismatch")
    return manifest


def exclusive_copy(source, target, mode):
    target.parent.mkdir(parents=True, exist_ok=True)
    with target.open("xb") as out, source.open("rb") as src:
        import shutil
        shutil.copyfileobj(src, out)
    target.chmod(mode)


def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=["install", "update", "rollback", "verify"])
    p.add_argument("--trusted-key-sha256", required=True)
    p.add_argument("--root", default="/", help="Filesystem root; use a new directory for testing")
    p.add_argument("--backup-verified", action="store_true")
    p.add_argument("--version", help="Previously installed version for rollback")
    a = p.parse_args()
    base = Path(__file__).resolve().parent
    m = verify(base, a.trusted_key_sha256)
    if a.action == "verify":
        print("Release signature and checksums verified")
        return
    root = Path(a.root)
    if not root.is_absolute() or root.resolve() != root or not root.is_dir():
        raise ValueError("Root must be an existing canonical directory")
    if root == Path("/") and os.geteuid() != 0:
        raise ValueError("System installation requires root")
    def at(path):
        result = root / path.lstrip("/")
        if result.resolve() != result:
            raise ValueError("Refusing symbolic link in installation path")
        return result
    release = at("/opt/hcm-go")
    tool = at("/usr/local/bin/hcm-release")
    launcher = at("/usr/local/libexec/hcm-go-launch")
    unit = at("/etc/systemd/system/hcm-go.service")
    if a.action == "install":
        if any(x.exists() for x in (release, tool, launcher, unit)):
            raise ValueError("Installation paths already exist; inspect them before proceeding")
        # Stage the application first. A failed installation is retained for inspection.
        release.mkdir(parents=True)
        subprocess.run([str(base / "hcm-release"), "install", "--root", str(release),
                        "--version", m["version"], "--artifact", str(base / "hcm"),
                        "--sha256", m["files"]["hcm"], "--public-key", str(base / "release-key.txt"),
                        "--signature", str(base / "hcm.sig")], check=True)
        subprocess.run([str(base / "hcm-release"), "activate", "--root", str(release),
                        "--version", m["version"]], check=True)
        for src, dst, mode in (("hcm-release", tool, 0o755), ("hcm-go-launch", launcher, 0o755),
                               ("hcm-go.service", unit, 0o644)):
            exclusive_copy(base / src, dst, mode)
    else:
        if not a.backup_verified:
            raise ValueError("A verified coordinated backup is required")
        if root == Path("/"):
            state = subprocess.run(["systemctl", "is-active", "hcm-go.service"],
                                   capture_output=True, text=True).stdout.strip()
            if state not in ("inactive", "failed"):
                raise ValueError("Stop and verify the service before changing releases")
        regular(tool)
        if a.action == "update":
            subprocess.run([str(tool), "install", "--root", str(release), "--version", m["version"],
                            "--artifact", str(base / "hcm"), "--sha256", m["files"]["hcm"],
                            "--public-key", str(base / "release-key.txt"),
                            "--signature", str(base / "hcm.sig")], check=True)
            version = m["version"]
        else:
            version = a.version or ""
            if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}", version):
                raise ValueError("A valid previously installed version is required")
        subprocess.run([str(tool), "activate", "--root", str(release), "--version", version], check=True)
    print("Release staged and activated; no services, databases or credentials changed")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, KeyError, TypeError, subprocess.CalledProcessError) as exc:
        print("Release operation failed:", str(exc), file=sys.stderr)
        sys.exit(1)
