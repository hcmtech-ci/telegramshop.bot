# Final GitHub release readiness

## Decision

UI Design Freeze remains approved. The application and release tooling have been verified with synthetic fixtures and an isolated Linux environment. Publication remains subject to Owner approval and an independently pinned production signing key. No repository was created, and no commit, push or production deployment was performed.

## Verification

- Go regression: 197 top-level tests and 66 subtests passed, zero failures or skips. Go vet passed.
- Final Linux race suite: 198 top-level tests and 66 subtests passed, zero failures or skips. Both packages passed within the 45-minute timeout; Linux go vet passed. The application package took 1,142.573 seconds. The additional Linux test covers maintenance exclusion. An earlier diagnostic interrupted a normal test after its timing was misread; the full rerun passed.
- Frontend: 30/30 Node tests passed. Python: 20/20 tests passed.
- Isolated Linux systemd rehearsal: signed installation, fresh bootstrap, unit validation, startup, restart, process-failure recovery, version activation, rollback, integrity and data-preserving deactivation passed. The two labels used the same binary. The shared host was not rebooted.
- The signed public installer passed fresh bootstrap, isolated service health and database integrity checks. Twelve signature, tamper and safety checks passed. Install, update and rollback used a temporary test signing key. An arm64 package was cross-built and its signatures and hashes verified; native arm64 execution was unavailable.
- The protected Linux restore CLI restored a synthetic encrypted database pair, created the pre-restore archive, restored that archive back, and passed integrity checks.
- Linux synthetic single-CPU wallet read benchmarks with concurrent low-priority testing measured 19,820 ns/op for the wallet fixture, 27,309 ns/op for Python-schema queries and 28,611 ns/op for prepared queries. A resource-limited isolated service handled 100 paced health requests in 5.11 seconds with 13,960 KiB peak RSS. These are limited synthetic measurements.
- Final public rehearsal archives for both architectures passed independent manifest, application signature and file-hash verification. The amd64 installer also passed a fresh service smoke test, update and rollback. The public package safety checks passed 12/12.
- Public rehearsal archive SHA-256 values are `ddc03d445ecb7eb8486ec566d4ecc22729bcb864def8efa08feb141fa63cb582` for amd64 and `9c7fec90d2056b92281ef7e2a733d12122e822cab5550b2321c84eda9df81722` for arm64. Both passed the public payload signature-pattern scan.
- The patched Python dependency scan reported zero advisories across 27 packages. The working-tree credential-pattern scan found three files containing synthetic test literals. See the security review for scan limitations.
- Security triage and dependency findings are in [the security review](../deploy/security-release-review.md). The 137 static findings have individual dispositions in the linked inventory. Independent review remains a release gate.
- [Owner requirement audit](owner-requirement-audit.md) maps the roadmap to implementation and evidence. [Publication inventory](github-publication-inventory.md) separates private source and public binaries.

## Fixed defects

- Missing Admin policy now requires a factor; fresh installations initialize that policy.
- Corrected synthetic security fixtures and the Telegram mock recorder race.
- Release staging and activation flush files and Linux directory entries.
- Updated Python cryptography and image dependencies.
- Added scoped cumulative host RX/TX counters without inventing historical totals.
- Corrected the public manifest allowlist and private archive inclusion of Go modules and SQL.

## Remaining gates

- Owner-controlled offline signing and an independently distributed public-key fingerprint are required for an authentic release. Rehearsal archives use a test key and must not be published.
- Persistent boot, physical power loss and disk exhaustion require a disposable VM. The shared VPS was never rebooted.
- Live Telegram, real payments, production VPN/public HTTPS, fresh-VPS manual acceptance, and legal/retention review remain Owner-dependent.
- Existing VPN sessions may survive disable; immediate termination is not guaranteed. FA-02 financial settlement remains unknown.
- Independent security review, visual review of reference images and review of source exclusions remain necessary. Automated secret signatures cannot clear image pixels or arbitrary encoded secrets.
- Long-running representative capacity testing remains unverified. FA-06–09 lack complete independent milestone specifications; documented gates remain open.

## Distribution

See [installation](../deploy/go-release.md), [release acceptance](../deploy/release-acceptance.md), and [backup and restore](../deploy/backups-and-restore.md). The public package is built by the offline distribution builder from the allowlisted templates and compiled binaries. The public installation and rollback guides are included in each package. The private source archive must be regenerated after this report is finalized and verified against its manifest. No production services or customer data were changed.
