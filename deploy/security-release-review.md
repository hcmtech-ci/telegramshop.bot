# Release security review

The current release audit is [v1.0.0_hcm](../migration/final-release-audit-v1.0.0_hcm.md).
The [static inventory](security-static-findings.csv) records 144 current
findings with dispositions. Findings include controlled release paths, SQL
fragments, read-only close errors, permissions, TOTP SHA-1 and non-secret
jitter. Accepted risks rely on protected operator configuration and file
ownership. The scanner could not build SSA for the main package, so dataflow
coverage is incomplete. Independent security review remains necessary.

The Go vulnerability scan found three reachable WebP advisories. The image
module was upgraded to v0.45.0; the subsequent scan found zero reachable or
imported-package vulnerabilities and 20 advisories in uncalled module
functionality. The earlier Python dependency scan reported zero advisories
across 27 packages. These results depend on the scanner databases at run time.

The working-tree credential-pattern scan found three synthetic test literals.
Earlier Git history and ZIP scans are historical evidence. Pattern scanning
cannot clear arbitrary encoded secrets or image pixels. Signing material is
stored outside the repository and must never be included in an archive.

Release signing and recovery are described in [the signing guide](release-signing.md).
No production deployment or publication has been authorized by this review.
