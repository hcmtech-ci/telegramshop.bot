#!/usr/bin/env python3
"""Report categories and filenames only; never print matching secret material."""
import argparse
from pathlib import Path
import re
import tarfile

PATTERNS = {
    "private-key-block": rb"-----BEGIN (?:RSA |EC |OPENSSH |DSA |ENCRYPTED )?PRIVATE KEY-----",
    "telegram-token": rb"\b[0-9]{8,12}:[A-Za-z0-9_-]{30,45}\b",
    "github-token": rb"\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})\b",
    "aws-access-key": rb"\b(?:AKIA|ASIA)[A-Z0-9]{16}\b",
    "credential-url": rb"https?://[^\s/:@]+:[^\s/@]+@",
    "local-user-path": rb"(?i)[A-Z]:[/\\]Users[/\\]",
    "test-vps-address": rb"95\.111\.212\.86",
    "internal-domain": rb"(?i)hcmteam\.com",
    "private-lab-path": rb"hcm-release-check-[0-9a-f]{20,}",
}


def main():
    p = argparse.ArgumentParser()
    p.add_argument("paths", nargs="+", type=Path)
    a = p.parse_args()
    failed = False
    def inspect(name, data):
        nonlocal failed
        hits = {name: len(re.findall(pattern, data)) for name, pattern in PATTERNS.items()}
        hits = {name: count for name, count in hits.items() if count}
        if hits:
            print(name, hits)
        failed |= bool(hits)
    for path in a.paths:
        if path.name.endswith(".tar.gz"):
            with tarfile.open(path, "r:gz") as archive:
                for item in archive:
                    if item.isfile():
                        inspect(path.name + "/" + item.name, archive.extractfile(item).read())
            print(path.name, "scan complete")
        else:
            inspect(path.name, path.read_bytes())
    raise SystemExit(int(failed))


if __name__ == "__main__":
    main()
