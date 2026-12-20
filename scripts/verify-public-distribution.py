#!/usr/bin/env python3
"""Exercise release verification against copies in a disposable directory."""
import argparse
import hashlib
from pathlib import Path
import shutil
import subprocess
import tempfile


def main():
    p = argparse.ArgumentParser()
    p.add_argument("package", type=Path)
    a = p.parse_args()
    with tempfile.TemporaryDirectory(prefix="hcm-public-test-") as temp:
        root = Path(temp)
        pkg = root / "package"
        shutil.copytree(a.package, pkg)
        pin = hashlib.sha256((pkg / "release-public.pem").read_bytes()).hexdigest()
        def run(action, *args, key=pin):
            return subprocess.run(["python3", str(pkg / "manage.py"), action,
                                   "--trusted-key-sha256", key, *map(str, args)],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode
        checks = []
        def check(name, success):
            checks.append((name, success))
        check("valid signature and hashes", run("verify") == 0)
        check("wrong fingerprint rejected", run("verify", key="0" * 64) != 0)
        for name in ("manifest.json", "manifest.sig", "hcm", "manage.py", "SHA256SUMS"):
            path = pkg / name
            original = path.read_bytes()
            path.write_bytes(original + b"X")
            check(name + " tampering rejected", run("verify") != 0)
            path.write_bytes(original)
        path = pkg / "hcm.sig"
        path.rename(pkg / "original.sig")
        path.symlink_to("original.sig")
        check("symlink rejected", run("verify") != 0)
        path.unlink()
        (pkg / "original.sig").rename(path)
        target = root / "root"
        target.mkdir()
        check("install succeeds", run("install", "--root", target) == 0)
        check("existing installation protected", run("install", "--root", target) != 0)
        check("update requires backup confirmation", run("update", "--root", target) != 0)
        check("rollback requires backup confirmation", run("rollback", "--root", target, "--version", "missing") != 0)
        for name, ok in checks:
            print(("PASS " if ok else "FAIL ") + name)
        print(f"{sum(ok for _, ok in checks)}/{len(checks)} passed")
        if not all(ok for _, ok in checks):
            raise SystemExit(1)


if __name__ == "__main__":
    main()
