#!/usr/bin/env python3
"""Verify a private review archive against its file manifest and checksum."""
import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import tarfile


def sha(stream):
    h = hashlib.sha256()
    for block in iter(lambda: stream.read(1024 * 1024), b""):
        h.update(block)
    return h.hexdigest()


def main():
    p = argparse.ArgumentParser()
    p.add_argument("directory", type=Path)
    a = p.parse_args()
    manifest = json.loads((a.directory / "manifest.json").read_text(encoding="utf-8"))
    expected = {x["path"]: x["sha256"] for x in manifest["included"]}
    if len(expected) != len(manifest["included"]):
        raise SystemExit("Duplicate manifest paths")
    archive = a.directory / "hcm-source-review.tar.gz"
    with archive.open("rb") as f:
        if sha(f) != (a.directory / "archive.sha256").read_text().split()[0]:
            raise SystemExit("Archive checksum mismatch")
    seen = set()
    with tarfile.open(archive, "r:gz") as tar:
        for item in tar:
            name = item.name
            path = PurePosixPath(name)
            if not item.isfile() or path.is_absolute() or ".." in path.parts or name in seen or name not in expected:
                raise SystemExit("Unexpected archive member")
            with tar.extractfile(item) as f:
                if sha(f) != expected[name]:
                    raise SystemExit("Member checksum mismatch: " + name)
            seen.add(name)
    if seen != set(expected):
        raise SystemExit("Archive members missing")
    print(f"{len(seen)} member hashes and archive checksum verified")


if __name__ == "__main__":
    main()
