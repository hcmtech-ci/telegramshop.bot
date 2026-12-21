#!/usr/bin/env python3
"""Copy verified, already-signed Linux artifacts to GitHub asset names."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess

def main():
    p = argparse.ArgumentParser()
    p.add_argument("package", type=Path)
    p.add_argument("output", type=Path)
    p.add_argument("--trusted-key-sha256", required=True)
    a = p.parse_args()
    def read(name):
        f = a.package / name
        if f.is_symlink() or not f.is_file():
            raise ValueError("Missing regular package file")
        return f
    key = read("release-public.pem")
    if not re.fullmatch("[a-fA-F0-9]{64}", a.trusted_key_sha256) or hashlib.sha256(key.read_bytes()).hexdigest() != a.trusted_key_sha256.lower():
        raise ValueError("Public key pin mismatch")
    subprocess.run(["openssl", "pkeyutl", "-verify", "-pubin", "-inkey", str(key), "-rawin",
                    "-in", str(read("manifest.json")), "-sigfile", str(read("manifest.sig"))],
                   check=True, stdout=subprocess.DEVNULL)
    m = json.loads(read("manifest.json").read_text(encoding="utf-8"))
    if not re.fullmatch(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)_hcm", m["version"]) or m["arch"] not in ("amd64", "arm64"):
        raise ValueError("Invalid release identity")
    for name in ("hcm", "hcm.sig", "release-key.txt"):
        if hashlib.sha256(read(name).read_bytes()).hexdigest() != m["files"][name]:
            raise ValueError("Artifact checksum mismatch")
    a.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    for source, target in [("manifest.json", "manifest-linux-" + m["arch"] + ".json"),
                           ("manifest.sig", "manifest-linux-" + m["arch"] + ".sig")] + [
                           (n, "linux-" + m["arch"] + "-" + n) for n in ("hcm", "hcm.sig", "release-key.txt")]:
        shutil.copyfile(read(source), a.output / target)

if __name__ == "__main__":
    main()
