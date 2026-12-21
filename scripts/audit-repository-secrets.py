#!/usr/bin/env python3
"""Scan publishable working-tree files without printing matching values."""
import collections
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip())
PATTERNS = {
    "private-key": rb"-----BEGIN (?:RSA |EC |OPENSSH |DSA |ENCRYPTED )?PRIVATE KEY-----",
    "telegram-token": rb"\b[0-9]{8,12}:[A-Za-z0-9_-]{30,45}\b",
    "github-token": rb"\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})\b",
    "aws-key": rb"\b(?:AKIA|ASIA)[A-Z0-9]{16}\b",
    "credential-url": rb"(?i)https?://[^\s/:@]+:[^\s/@]+@",
}
names = subprocess.check_output(["git", "ls-files", "--cached", "--others",
                                 "--exclude-standard", "-z"], cwd=ROOT).decode().split("\0")
counts = collections.Counter()
for name in sorted(set(filter(None, names))):
    path = ROOT / name
    if not path.is_file() or path.is_symlink():
        continue
    if path.stat().st_size > 128 * 1024 * 1024:
        counts["skipped-large"] += 1
        continue
    data = path.read_bytes()
    counts["scanned"] += 1
    for label, pattern in PATTERNS.items():
        if re.search(pattern, data):
            counts["findings"] += 1
            print(label, name)
print(dict(counts))
sys.exit(bool(counts["findings"] or counts["skipped-large"]))
