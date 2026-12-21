# HCM Manager v1.0.0_hcm — Release audit

## Decision

Release candidate verified with the limitations below. Production publication
and installation still require Owner approval. The approved UI design remains
frozen. No production service, customer database or real panel was changed.

## Evidence and coverage

| Area | Result and boundary |
|---|---|
| Owner requirements | [Requirement matrix](owner-requirement-audit.md), [acceptance checklist](final-acceptance-checklist.md) and [29-page action inventory](admin-functional-action-coverage.md) record the original scope. Historical live results apply only to their recorded fixtures. |
| Admin Web | All 29 routes covered by synthetic browser navigation and action inventory. Responsive route checks passed 464 cases at 320, 360, 390, 768, 1024, 1280, 1440 and 1920px in Light/Dark. This does not exercise every permission and data combination. |
| Telegram and Mini App | Synthetic authentication, isolation, customer/admin actions, copy/QR, purchases and replay tests passed. Real Telegram launch, delivery and polling remain Owner gates. |
| Keys, SUB and renewal | Mocked provisioning, identity, subscription, renewal, revocation, wallet and idempotency tests passed. F09-E isolated live evidence remains historical. Existing VPN tunnels may persist after disable. |
| Allocation | Synthetic contention, group isolation, 8/inbound and 85/panel limits, reservation and configured spillover covered by Go tests. External writers can race panel observations. |
| Expiry and cleanup | Ten-day retention eligibility and review are implemented and tested. Automatic remote deletion is unavailable for the current 3x-UI adapter because it cannot atomically guard identity and expiry. No automatic deletion is claimed. |
| Monitoring and sync | Synthetic health, freshness, bounded synchronization and recovery tests passed. Host counters are scoped kernel totals and may reset. Transfer execution remains disabled. |
| Profile and security | Synthetic multipart upload/persistence/removal and validation tests passed. Browser crop/rotate/zoom checks used synthetic images. Permission, optional 2FA, CSRF, session and audit tests passed. Emergency Stop does not disconnect existing tunnels. |
| Database and backup | Synthetic bootstrap, migration, integrity, encrypted backup, restore, restart, concurrency and recovery tests passed. Unknown financial outcomes remain for reconciliation. |
| Update worker | Real isolated systemd service, release tool, signed update and rollback exercised on Linux. GitHub transport was simulated. Failed download, invalid signature, insufficient disk and failed health were exercised. An interrupted operation required manual service recovery in the test. Worker refuses nonmatching schemas. |
| Release signing | [Production signing guide](../deploy/release-signing.md). Permanent Ed25519 key and separate encrypted recovery copy verified. Production-signed Linux and Windows amd64/arm64 packages passed hash/signature and tamper checks. Worker signature and public verifier passed with simulated GitHub assets. No package published. |
| Installation | Prior isolated Linux systemd rehearsal passed signed install, bootstrap, restart, crash recovery, activation, rollback and data-preserving deactivation. Same binary used for alternate version labels. Native Windows, arm64 execution, Docker and persistent reboot remain unverified. |

## Final test evidence

- Go Windows fixture suite 202 top-level tests and 66 subtests passed, zero
  failures or skips. Go vet passed.
- Linux amd64 race suite 203 top-level tests and 66 subtests passed, zero
  failures or skips, with a 45-minute timeout. Linux vet passed. The extra test
  is Linux-specific.
- Node 30/30 passed. Python 26/26 passed, including six worker tests.
- Four cross-builds succeeded. Linux amd64/arm64 and Windows amd64/arm64
  signatures and hashes verified using the pinned production key. Modified
  manifests, signatures and Linux binaries were rejected. Temporary signed
  verification packages were removed.
- Go vulnerability scan found zero reachable or imported-package findings
  after upgrading x/image to v0.45.0. Twenty module advisories concern
  uncalled functionality. Static analysis reports 144 findings; individual
  dispositions are in [the inventory](../deploy/security-static-findings.csv).
  The scanner could not build SSA for the main package, so this review has
  incomplete dataflow coverage. Independent security review remains necessary.
- Working-tree credential scan covered 1,709 files with three synthetic test
  literals. Previous history and archive scans remain historical. Pattern
  scanning cannot clear arbitrary encoded content or image pixels.
- Private evidence is in the local hcm-release-verification/audit-final-20261220
  directory. Raw test logs may contain synthetic credentials. Keep them private.

## Bugs fixed

- Updated the reachable vulnerable WebP decoder to the upstream fixed version.
- Corrected Docker build inputs for embedded SQL.
- Aligned Linux package contents with the installer allowlist and rejected
  unexpected publication assets.
- Preserved the previous rollback target after a failed rollback health check.
- Reject worker candidates with mismatched embedded versions.
- Added production key pinning to package builders and publication templates.
- Added protected local signing and recovery procedures.

## Platform matrix

| Platform | Status |
|---|---|
| Linux amd64 | Isolated systemd execution and race suite passed |
| Linux arm64 | Cross-build and signed package verification passed; native execution untested |
| Windows amd64 / arm64 | Cross-build and signing verified; native service installation untested |
| Debian / Ubuntu | Isolated Linux host only; individual OS versions and reboot not certified |
| Docker / Compose | Build definitions reviewed and corrected; engine execution untested |
| 2 CPU / 4 GB / 100 GB | Limited synthetic resource measurements in earlier report; sustained target workload unverified |

## Publication inventory

Private repository retains source, tests, internal reports, build tools and
workflow templates. Exclude runtime data, credentials and signing stores.
Public distribution receives only reviewed binaries, installers, public
verification material, checksums, signatures and public documentation. The
workflow rejects extra assets and requires the pinned public key. Repository
names, release URLs and environment approvals remain Owner configuration.

## Owner-only gates

- Export a portable encrypted signing backup to offline storage and retain its
  passphrase separately. Current DPAPI recovery copy is machine/account-bound.
- Independently verify and distribute the public-key fingerprint.
- Approve repository creation, publication, signing-key custody and release.
- Test live Telegram, payment, production public HTTPS and VPN on a fresh
  authorized VPS. No real customer or payment data was used.
- Verify native platforms, persistent boot, power loss, disk exhaustion and
  sustained resource limits in disposable environments.
- Review legal/retention obligations, independent security findings and
  existing-session termination limitations.

## Remaining risks

Interrupted workers can leave the dedicated service stopped and require
operator review. Do not retry blindly. Automatic cleanup lacks a safe upstream
atomic delete contract. Beta and scheduled installation are unavailable.
FA-02's original financial settlement remains unknown. The public release
must not be considered approved until the Owner completes the gates above.
