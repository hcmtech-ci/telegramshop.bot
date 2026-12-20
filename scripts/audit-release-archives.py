"""Inspect repository ZIP metadata and bounded content without extracting secrets."""
import collections
import json
import re
import subprocess
from pathlib import Path
from zipfile import ZipFile

root = Path(subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip())
paths = subprocess.check_output(
    ["git", "ls-files", "--cached", "--others", "--exclude-standard", "-z"], cwd=root
).decode().split("\0")
patterns = {
    "private-key": re.compile(rb"-----BEGIN (?:RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----"),
    "telegram-token": re.compile(rb"\b\d{8,12}:[A-Za-z0-9_-]{30,45}\b"),
    "github-token": re.compile(rb"\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})\b"),
    "credential-url": re.compile(rb"https?://[^\s/:@]+:[^\s/@]+@", re.I),
    "aws-key": re.compile(rb"\b(?:AKIA|ASIA)[A-Z0-9]{16}\b"),
}
counts = collections.Counter()
findings = []
for name in sorted(set(paths)):
    if not name.lower().endswith(".zip") or not (root / name).is_file():
        continue
    counts["archives"] += 1
    with ZipFile(root / name) as archive:
        total = 0
        for entry in archive.infolist():
            if entry.is_dir():
                continue
            total += entry.file_size
            if entry.file_size > 8 * 1024**2 or total > 128 * 1024**2 or entry.flag_bits & 1:
                counts["skipped_entries"] += 1
                continue
            data = archive.read(entry)
            counts["scanned_entries"] += 1
            if entry.filename.lower().endswith((".png", ".jpg", ".jpeg", ".webp")):
                counts["images_not_visually_reviewed"] += 1
            for kind, pattern in patterns.items():
                if pattern.search(data):
                    findings.append({"archive": name, "entry": entry.filename, "type": kind})
print(json.dumps({"counts": counts, "findings": findings}, indent=2))
raise SystemExit(bool(findings))
