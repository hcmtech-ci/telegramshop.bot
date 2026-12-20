# Phase A–F final acceptance checklist

## Current Owner disposition and release review

The current release evidence and remaining gates are maintained in the
[final release readiness report](final-release-readiness.md). The isolated
Linux service rehearsal passed transient startup, restart, process recovery,
update, rollback and data-preserving deactivation. Persistent boot and actual
reboot remain pending on a disposable VM. UI Design Freeze remains approved.
The detailed audit below records the earlier milestone dispositions.

The Owner approved the current UI/UX and declared UI Design Freeze. Preserve
approved designs and feature scope. The final local regression passed 195
top-level tests and 60 subtests with no failures or skips. See the
[release readiness review](final-release-readiness.md) for evidence boundaries,
remaining live gates and installation verification.

FA-05 synthetic integration is verified. Live Telegram acceptance remains
pending. FA-08 retains the existing-session termination limitation. Production
HTTPS, fresh Linux installation and manual acceptance remain pending.

Audit date 2026-12-19. Scope is the current Go migration working tree and recorded evidence. Owner accepted F09-E isolated live interoperability. Production acceptance remains pending. This document records the audit; it does not authorize a cutover, checkpoint or deployment.

## Status key

Implementation and verification are separate columns. “Local” means synthetic fixtures, mocks or local browser checks. “Isolated live” means the approved private 3x-UI lab. “Pending” means evidence or implementation is still needed. Historical evidence is scoped to its recorded source and environment.

## Prioritized remaining work

| Priority | Item | Implementation | Verification / next action |
| --- | --- | --- | --- |
| P0 | Production public HTTPS and subscriptions | Per-panel HTTPS base and strict verification supported | Pending Owner approval per panel. Verify public DNS, trusted TLS, exact base, customer-network reachability, direct/subscription import and same identity, terms and quota. Run approved dedicated-client checks only; record redacted results separately per panel. |
| P0 | Custom group-plan renewal | FA-01 implemented with Owner-approved schema v28 | Local migration, source-backed/custom settlement and encrypted restore tests passed. Isolated 3x-UI v3.12.0 custom renewal passed same-client quota/expiry, subscription readback, wallet settlement and duplicate protection. Owner accepted FA-01. |
| P0 | Original temporary operation | FA-02 investigation complete; original financial status unrecoverable from surviving evidence | One isolated panel candidate matched the original checkout-derived email suffix. Direct and subscription readback passed. No original order, provisioning, reservation or financial action exists in retained databases. Owner accepted FA-02; preserve the client and do not charge or refund. |
| P0 | Production installer and cutover | Python installer exists; Go installer/update and cutover incomplete | Implement and independently review signed artifacts, privileged installation/update, secrets, service units, reverse proxy, one writer and one bot consumer, rollback and restore. Rehearse on disposable Linux before any production approval. |
| P0 | Security and compliance | Controls implemented locally; release review pending | Independent source/security and manual accessibility review, full race suite, Linux/container and physical power-loss durability, Legal & Compliance terms/privacy/retention/payment/refund/consent/jurisdiction review. Resolve findings before release. |
| P0 | Live Telegram and operational delivery | Bot and durable outbox implemented; live delivery pending | Verify bot login, signed Mini App launch, customer isolation, support/media, owner alerts, backup delivery and retry behavior using approved staging credentials. Lost Telegram responses can duplicate external messages; retain reconciliation and monitoring. |
| P1 | Free renewal | FA-03 accepted by Owner | Protected zero-charge renewal records the administrator and reason. Isolated live same-client renewal and repeat protection passed without a wallet debit or additional reservation. |
| P1 | Actual revocation | FA-03 accepted with an observed limitation | New VPN connections were denied after disable, but an existing tunnel continued receiving data throughout the 5-second observation. Raw subscription still returned the matching configuration; HCM refresh was unavailable. Revoked consent blocked a claimed renewal and wallet charge in regression tests. |
| P1 | Unlimited quota / validity | FA-04 implemented with Owner-approved schema v29 and explicitly configured prices | Isolated timed expiry and finite quota enforcement passed; final source suite and responsive form checks passed. Awaiting Owner acceptance. |
| P1 | Host cumulative RX/TX | Host rate history implemented; cumulative counters unavailable | Add separately approved backend support with host scope, reset and freshness semantics if needed. Never integrate rates to invent totals. |
| P1 | Low-resource performance | Bounded polling, caches, history and concurrency implemented | Lab observed 1,095–1,245 MiB available RAM; this was an isolated 1.8 GiB host, not proof for 1-vCPU/1-GiB production. Measure authenticated workload, concurrent scrypt, backups/restore, polling and peak RSS under actual limits. Targeted race test peak in E+11 was 968,452 KiB including test overhead. |
| P1 | Disaster recovery | Phase G extension planned | Evaluate encrypted off-site/S3-compatible backups, coordinated SQLite recovery/replication, health alerts and drills. Preserve local/Telegram schedules. Requires separate implementation and acceptance. |
| P2 | F09/F10 closure | F09-A–D designs and F09-E isolated results accepted; full F09 closure pending | Owner review of this checklist, resolve applicable gates and explicitly define/approve remaining F09/F10 scope. F10 has not started; no checkpoint or release authorized by this audit. |

## Phase-by-phase coverage

| Phase | Implementation | Evidence and remaining boundary |
| --- | --- | --- |
| A | Compatibility inventory, Python baseline and Go probe complete | Python-format vectors and SQLite probes verified. Baseline measurements do not establish production performance. |
| B | Security, compatible schemas, runtime guard, encrypted backup, journaled offline restore and SSH recovery implemented | Synthetic Python/Go compatibility and interrupted restore tests pass in later suites. Linux restore/recovery evidence exists in E+; physical power-loss, real filesystem and independent privileged SSH recovery rehearsal remain gates. |
| C | Wallet, ledger, top-ups, checkout, renewal, durable intents, refunds and outbox implemented | Synthetic transactional, idempotency, concurrency and reconciliation tests pass. Isolated paid/free issuance and charged renewal verified. Uncertain remote results retain holds; no speculative refunds. Original lost-ledger operation remains unresolved. |
| D | Panel auth, encrypted credentials, client management, monitoring and scoped v3.12 Bearer writes implemented | Isolated v3.12 VLESS direct/subscription and same-client update verified. v2 session read-only; other protocols, multi-inbound and remote-node writes remain unsupported. Production panel/public HTTPS and real agent interoperability remain separate. |
| E | Go Telegram customer/admin workflows, catalog and localization implemented | Synthetic Telegram/security tests pass; mock transport only for general bot workflows. No production bot polling or live delivery accepted. Preserve single consumer and verified identity. |
| E+01–04 | Groups, configurable capacity (defaults 8 inbound / 85 panel), same-group allocation, durable reservations, drain and alerts implemented | Synthetic migration, concurrency, capacity, permissions and restore evidence in phase-e-plus. External direct panel writers can race HCM observations; no cross-system atomic reservation guarantee. |
| E+05 | Expiry/retention, reminders and manual review implemented | Owner revised scope. Automatic remote deletion is permanently excluded. Historical deleted states are unverified; review cannot release capacity. |
| E+06–07 | Group plans, price revisions and customer-consented per-key renewal implemented | Synthetic financial/consent tests and Linux encrypted restore passed. No automatic purchase of new keys. Later FA-01 resolved custom source-less group renewal; FA-04 records the approved unlimited pricing policy. |
| E+08 | Opt-in synchronization, bounded retry, conflict and stale-state evidence implemented | Final Linux focused ×3, restore and full suite passed. Observations are not proof of remote deletion or authorization to change records. |
| E+09 | Transfer preview, review and read-only reconciliation implemented | Linux tests passed. Remote transfer execution remains disabled because upstream lacks conditional mutation and atomic cutover guarantees. |
| E+10 | Monitoring, 25-second freshness and Emergency Stop controls implemented | Local/Linux mock evidence exists. Host/panel metrics remain distinct; stale values are unavailable. Live production agent and resource acceptance pending. |
| E+11 | Operations/recovery projections, bounded retry for proven unstarted work, evidence provenance and notifications implemented | Final Linux full suite, focused ×3, encrypted restore and targeted race passed. Unknown remote results remain read-only reconciliation; no generic unsafe retry. Full race and physical durability remain open. |
| F01–03 | Shared UI, navigation, Overview, appearance and wallpaper implemented and locally accepted | Responsive/theme and contrast checks recorded in phase-f. Independent accessibility review remains open. |
| F04 | VPN management, country catalog, scoped cards and toolbars locally accepted | Browser and focused regression evidence recorded. Capacity, permissions and unknown status preserved. |
| F05 | Shop/Finance, group-bound codes, renewal previews and consent controls locally accepted | Synthetic wallet, reservation, idempotency and UI evidence recorded. Live financial-provider acceptance remains separate. |
| F06 | Operations, Recovery, Audit, Allocation and Notifications locally accepted | Schema v25 adds per-admin reads and reservation events; synthetic migration, backup and permission tests passed. Unknown outcomes and append-only evidence remain protected. |
| F07 | Settings, admins, security, support, backups and encrypted bot settings locally accepted | Schema v26/v27 migration, encrypted restore, upload security and mock bot credential validation passed. Bot credential activation requires restart. Offline restore remains protected; no live database replacement. |
| F08 | Customer Mini App and three presets locally accepted | Synthetic signed Telegram authentication, isolation, financial workflow, appearance and responsive checks passed. Live Telegram launch and delivery remain pending. |
| F09 | Global polish, Overview, Spectrum monitoring, panel dashboard, tabs and key issuance implemented | F09-A–D visual approvals and F09-E isolated live results accepted. Compact issuance, protected credentials and schema v27 preserved. Public production acceptance and listed gaps remain open. Later FA-01–04 record subsequent remediation. |
| F10 | Not started | Scope and acceptance criteria require Owner approval. No claim of completion. |

## Evidence reused

- [Final Go run](f09-e-live-verification.md) on the current source with synthetic fixtures enabled recorded 176 top-level passes, 0 failures, 0 skips. Including subtests, 234 passed, 0 failed, 0 skipped. Go vet and Git diff checks passed. All 119 non-test Go source files matched the isolated live build at the final verification. The last fixes were test fixture/mock changes only.
- Isolated 3x-UI v3.12.0 verified direct and subscription transport, distinct paid/free issuance, charged same-client renewal and readback, wallet settlement and duplicate paid confirmation. Two completed provisioning operations, two reservation records and one completed renewal were observed in the retained synthetic database. The panel disable readback is narrower than a full access-revocation test.
- [Phase A](phase-a.md), [B](phase-b.md), [C](phase-c.md), [D](phase-d.md), [E](phase-e.md), [E+](phase-e-plus.md) and [backend record](backend-completion.md) document historical scope and source-specific evidence. E+11 Linux full suite and targeted race are historical evidence, not a full race run of the final F09-E tree.
- [Phase F](phase-f.md) records synthetic browser, theme, keyboard, frontend and regression evidence. Browser previews and mock integrations do not establish production interoperability.
- [E+07 acceptance](phase-e07-acceptance.md) and [E+07](phase-e07-api-contract.md), [E+08](phase-e08-api-contract.md), [E+09](phase-e09-api-contract.md), [E+10](phase-e10-api-contract.md), [E+11](phase-e11-api-contract.md) define the accepted safety boundaries. [Live runbook](f09-e-live-verification.md) and [lab plan](f09-e-isolated-panel-plan.md) cover isolated testing and per-panel gates.

## Release checks and boundaries

- [x] Owner accepted FA-01. Free renewal is authorized under FA-03; unlimited terms remain separate.
- [x] Owner accepted FA-02 disposition. Original synthetic operation unrecoverable, financial settlement unknown. Preserve all evidence and the isolated client. No cleanup authorized.
- [ ] Obtain separate Owner approval for production per-panel public HTTPS acceptance. Isolated FA-03 results are recorded below; production verification remains pending.
- [ ] Complete independent security, full race, power-loss, accessibility, workload and Legal & Compliance gates.
- [ ] Rehearse Go installer, backup/restore, operator recovery, single-writer cutover and rollback on disposable infrastructure. Verify actual backup delivery and retention (15-minute latest 3; daily 06:30 Asia/Yangon latest 7). Keep 3x-UI backups separate.
- [ ] Approve Phase G disaster recovery and any other deferred enhancements separately. Keep transfer execution and automatic deletion disabled.
- [ ] Obtain explicit production release approval after all applicable gates. Keep the isolated lab intact until Owner approves cleanup.

The original audit made no application code, database, production configuration, deployment or Git checkpoint changes. Subsequent FA-01–04 work is recorded below.

## FA-01 — Custom group-plan renewal remediation

Owner approved schema v28. The legacy key_renewals.plan_id is now nullable for group-only plans. The real group_plan_id and server_group_id remain authoritative. Source-backed plans retain their actual legacy reference. The migration rebuilds the referenced table atomically, preserves indexes and the autoincrement sequence, checks integrity and foreign keys, and verifies the registered schema fingerprint before commit. No allocation, wallet or UI design changes were made.

### Verification

- Local focused tests passed for v27 to v28 migration, rollback and repeat execution, preserved event counts and integrity, source-backed and custom renewals, idempotent settlement, and encrypted v27/v28 archive staging and forward migration.
- Complete Go suite with local filesystem permissions passed: 178 top-level passes, 236 passes including subtests, 0 failures, 1 skipped Python compatibility fixture. That fixture was then run separately with its existing synthetic vectors and passed. Go vet passed. An earlier restricted run failed on filesystem hard-link permissions; the permitted rerun passed.
- Isolated 3x-UI v3.12.0 test passed on the existing authorized synthetic client. Verified same identity, increased quota and expiry, subscription readback, one wallet charge, repeated processing without another charge, unchanged order and reservation counts. The first harness run stopped before requesting renewal because the subscription base was missing; the corrected run used the verified lab base.
- Live test process peak memory was 149.6 MiB. Resource monitoring remained below its abort thresholds and the isolated panel stayed active. No production configuration was changed.

### Gate

Owner accepted FA-01 and authorized FA-02. Production HTTPS acceptance remains a separate open gate. Owner accepted the unrecoverable original lost-ledger disposition under FA-02. No commit, push or deployment was performed. The isolated panel and test evidence remain in place.
## FA-02 — Lost Ledger Reconciliation

Read-only investigation completed 2026-12-19. Owner accepted FA-01. Schema v28 remains the local application target; retained lab databases include historical v27 and v28 copies. No migration or application code change was made for FA-02.

### Evidence and limits

- Original synthetic checkout: checkout:41:f09e-live-checkout. The original test used a temporary database. Its randomly generated client UUID and financial records were not retained locally.
- The isolated panel returned three clients. One matched the checkout-derived email suffix. Its current identity fingerprint was 5fccf60eb8c8. Authorized readback verified the direct connection and subscription for that same enabled client. The correlation is strong, but the original random UUID cannot be independently proven from the lost database.
- The retained remediation database and both FA-01 copies had zero original order, provisioning, reservation or financial-action references. A read-only search of retained text columns found no matching original operation or client fingerprint. Ledger rows for the synthetic customer exist, but none can be authoritatively attributed to the original operation.
- The encrypted synthetic baseline archive authenticated and restored successfully into a temporary directory. It predates the original checkout and contained no original order or operation tables. The isolated lab contained no encrypted archives. The verification ZIP contains documentation only.
- The panel log contained nine matching suffix lines. These support panel activity but do not establish wallet debit, refund or reservation settlement. Later paid/free operations and renewals are distinct and cannot substitute for the original ledger.

### Owner disposition accepted

Original financial status remains unrecoverable from available evidence. No debit, refund, replacement ledger entry, reservation, client change or deletion was performed. Owner directed preservation of the enabled isolated client, subscription and all surviving evidence. If authoritative original database or backup evidence becomes available, reassess before any mutation.

Read-only panel verification passed. The service remained active, with approximately 1,184 MiB available RAM and 11,004 MiB free disk after the check. No production changes, commit, push or deployment occurred. Owner accepted FA-02 and authorized FA-03.
## FA-03 — Free Renewal & Revocation

Owner accepted FA-03 with the documented existing-session limitation and approved Free Renewal UI. Schema remains v28. No production changes, commit, push or deployment.

### Free renewal

- Authorized administrators with renewal and key permissions can review and confirm a zero-charge renewal after re-authentication. A reason and actor are recorded in durable authorization and renewal history. The signed review is short-lived and replay-safe.
- Existing add/replace/keep quota and add/reset/keep validity policies are reused. The operation updates the same client and preserves its connection identity and traffic counters. Uncertain results require reconciliation.
- Isolated 3x-UI v3.12.0 test passed on a dedicated synthetic client. Same identity and subscription, revised quota and validity, unchanged wallet ledger, order and reservation counts, and repeat protection were verified. The original FA-02 client was preserved.

### Access and consent revocation

- Isolated VPN transport test passed before disable. After authorized disable and panel readback, a new connection using the cached direct credential was denied. The client was disabled without deletion. The raw panel subscription endpoint still returned the matching configuration after disable; HCM's protected subscription refresh reported unavailable. Cached configuration is not proof of usable access. Existing already-open tunnel termination was not verified.
- Synthetic consent regression passed: another customer cannot revoke consent; revocation blocks a previously claimed automatic renewal and a subsequent claim, with no wallet charge. This consent test used the local regression fixture.
- A first transport harness attempt stopped before disable due to a test-address mismatch. The corrected isolated test passed without creating another client or repeating the renewal.

### Verification

- Full Go suite: 180 top-level passes, 238 passes including subtests, 0 failures, 1 skipped Python compatibility fixture. The skipped fixture passed separately with its existing synthetic vectors. Go vet, JavaScript syntax and git diff whitespace checks passed.
- Local synthetic UI previews captured from current source at 360, 768 and 1440px in Light and Dark. No page-level horizontal overflow observed.
- Isolated continuation ran with a 256 MiB memory cap and 40% CPU quota; peak process memory was 149.8 MiB. Sampled available system RAM was 1,080–1,188 MiB, with 10,921 MiB free disk. No production services or customer records were modified.

### Owner gate

FA-03 accepted by Owner. Production public HTTPS verification and the other release gates remain open. Preserve isolated clients and evidence pending separate cleanup approval.

## FA-03 — Final acceptance refinement

Owner accepted the backend and isolated live results. Schema v28, permissions, audit records, wallet accounting and renewal modes remain unchanged. Feature freeze remains in effect.

- Refined the existing Free Renewal modal with themed quota/validity icons, compact segmented controls, responsive layout and current/proposed review. Keep inputs remain disabled and use valid ignored values in the request. Review retains edits when returning.
- Browser checks passed at 360, 768 and 1440px in Light and Dark. Verified focus indication, edit restoration, disabled inputs and no page-level horizontal overflow. JavaScript syntax and Git diff checks passed. Both focused free-renewal and revoked-consent Go tests passed.
- Dedicated isolated 3x-UI v3.12.0 client: an HTTP stream over an already-open VPN connection continued after the protected disable, delivering 50 bytes during the 5-second observation. New connections were denied. This test does not establish when an existing tunnel eventually ends.
- The raw subscription endpoint still returned the matching configuration after disable. HCM's protected subscription refresh reported unavailable. Cached configurations were not removed. No additional wallet, order or reservation records appeared during disable verification. The dedicated client remains disabled and was not deleted.
- Existing-session continuation is a limitation to consider at the production security gate. Immediate termination has not been established. Production public HTTPS verification remains separately gated.

Owner accepted FA-03 and authorized FA-04. Carry existing-session continuation into FA-08 security acceptance. Do not claim immediate tunnel termination or restart shared production services to disconnect an individual client.

## FA-04 — Unlimited Key System

Status — final verification complete; awaiting Owner acceptance.

- Owner approved additive schema v29 and explicitly configured plan/group-plan MMK prices per mode, with no automatic surcharge. Existing v28 rows retain finite semantics. Explicit mode flags are stored separately from legacy positive numeric fields.
- All four data/validity combinations are supported in group plans, checkout, manual issuance and renewals. Telegram and Mini App paths use stored terms. Unlimited wire values are sent to 3x-UI only for explicitly selected modes.
- Add preserves an existing unlimited term. Replace/reset can change it. Identity, traffic counters, permissions, audit, wallet and reservation safeguards remain in place. Plan changes advance the price/terms revision used for consent.
- Transactional migration, repeat migration, schema fingerprint and encrypted v28/v29 restore tests passed.
- Isolated 3x-UI v3.12.0 previously verified direct and subscription credentials, four renewal modes on the same client, stable identity, nondecreasing counters, single settlement and replay protection.
- Final isolated observation used two additional dedicated synthetic clients. Unlimited data transferred 4 MiB before timed expiry. A 75-second expiry then denied new connections. A separate 1 MiB finite-quota client exceeded its quota and new connections were denied; its expiry remained zero and it connected before quota exhaustion. Readback confirmed the recorded expiry and quota evidence. No production services were changed. The lab harness was built from a staged source copy; the final full suite below covers the final repository tree.
- Final full Go run with synthetic Python fixtures: 186 top-level tests and 58 subtests passed, 0 failed, 0 skipped. Go vet, gofmt (0 unformatted files), changed JavaScript syntax and Git diff checks passed. Final Telegram and console changes were included in the full run.
- Browser checks of the actual plan and free-renewal forms and unlimited labels passed at 360, 768 and 1440px in Light/Dark. Both unlimited controls disabled their finite inputs; renewal selections and labels were verified with no page horizontal overflow. Synthetic previews are stored outside the repository in the local Codex folder.
- The isolated test had a 256 MiB memory cap and 40% CPU quota, with 155 MiB peak memory and at least 1,109,808 KiB available host memory during monitoring. Test clients and evidence were retained. No production migration, deployment, commit or push occurred.

FA-08 retains the existing-session termination limitation and production HTTPS remains separately gated. Feature freeze continues. FA-05 is recorded below.


## FA-05 — Telegram and Customer Mini App

Owner-approved scope

- Telegram Customer Bot — registration and authentication, wallet and KBZPay top-up, purchase, group selection and automatic allocation, direct key and subscription delivery, finite/unlimited plans, renewal, redeem, support and history.
- Telegram Admin/Owner Bot — identity and permissions, top-up decisions, free/paid issuance and renewal, support, notifications and encrypted backup delivery.
- Customer Mini App — real Telegram launch and authentication, isolation, existing workflows and all three F08 presets. Corrected Home requires Owner visual approval.
- Live verification — authorized isolated VPS and staging bot credentials, duplicate prevention, wallet consistency, capacity, retries and a single bot consumer. Preserve schema v29.
- Full UI audit is scheduled for FA-10A. No new features or unapproved redesign. Stop before FA-06.

### Verification and blockers

The focused synthetic Go run passed 60 top-level tests and 2 subtests. An additional financial and runtime-guard run passed 8 top-level tests and 2 subtests. Both runs had zero failures and zero skips. Coverage includes Telegram mock polling and permissions, purchase replay, top-up decisions, support, Mini App signed authentication and isolation, unlimited terms, renewal, capacity contention, wallet integrity, outbox retry and backup-delivery isolation. The runtime guard test verifies exclusive ownership of the same data directory. It does not prove that another host is not consuming the same bot token.

The isolated lab has no configured bot credential in its encrypted settings or environment files. The local staging token and Mini App origin are also unconfigured. Real Telegram launch, message and backup delivery, live single-consumer verification and staging end-to-end financial tests remain blocked pending a dedicated staging bot, public HTTPS Mini App origin and authorized test accounts provisioned securely. No production bot was contacted. Do not paste credentials into logs or chat.

Corrected F08 Home previews were captured at 360px in Burmese for all three presets and Light/Dark. Browser checks found four actions, five navigation items, one section heading and no horizontal overflow in each case. Owner approved the corrected Home design. All six screenshots are archived in design-references/implementation/f08-corrected-home--*.png.

Once staging is provisioned, verify bot identity and that no other consumer uses it before polling. Use dedicated test accounts, synthetic wallets and the isolated panel. Verify signed Mini App launch, scoped reads, direct/subscription identity, top-up and purchase replay, allocation and renewal, outbox retry and encrypted backup delivery. Record redacted evidence per workflow. Preserve uncertain outcomes for reconciliation. No production changes, commit, push or deployment were made. FA-06 has not started.

### FA-05 staging preparation

- Prepared a fresh isolated v29 staging database pair and current Linux binary on the authorized test VPS. The binary hash matched; offline health and schema checks passed on temporary copies. Provisioning was tested with mocked Telegram responses and private file permissions. Existing isolated panel remains active.
- Secure setup and missing inputs are listed in [the staging runbook](fa05-staging/README.md). Telegram polling is disabled by default and requires explicit staging-only activation after panel configuration.
- Live Telegram and Mini App verification remain pending dedicated staging bot credentials, public HTTPS origins, isolated network ingress/egress and verified panel subscription access. No production configuration was changed. No live Telegram pass is claimed.

### FA-05 network plan — pending Owner approval

Read-only VPS inspection confirmed the isolated panel is active and the HCM namespace has no default route. A token-free host HTTPS request reached Telegram; namespace connectivity was unavailable. The proposed staging-only ingress, restricted outbound proxy and subscription endpoint topology are documented in [the network plan](fa05-staging/network-plan.md). No network or firewall changes were made. Live verification remains pending staging inputs and network approval.

### FA-10A — Centered Admin popup forms

Owner approved the centered popup design direction. Shared side-drawer form styling is implemented locally, preserving existing form fields, options, actions and security handlers. The [inventory and previews](admin-centered-forms.md) cover 31 synthetic form scenarios at 360, 768 and 1440px in Light/Dark. All 186 after captures passed viewport and focus-refresh checks. Before captures and the original Owner board are archived separately. Final visual review remains pending.
### FA-05 resumed read-only staging verification

The authorized isolated VPS was reachable. Staging app, ingress, Nginx, bridge and subscription services were active. Host memory available was approximately 1,194 MiB and disk had 11 GiB free at inspection. Staging shop schema remains v29. The staging catalog contained two server groups, zero panels, zero group plans and zero capacity reservations, orders and renewal records. The dedicated staging bot was configured; read-only Telegram getMe and getWebhookInfo succeeded and no webhook was present. Polling remains disabled. These host-side checks do not prove the namespace polling path or real Mini App launch.

Live financial, allocation and customer workflow tests remain blocked until the isolated panel is added through authenticated staging Owner access and a verified subscription mapping and test plans are configured. No panel, credentials, wallet or production services were changed during this check. Do not enable polling or retry a mutation blindly. See the [staging runbook](fa05-staging/https-verification.md).
### Admin selection styling — pending visual acceptance

The global semantic selection presentation and synthetic browser verification are recorded in [admin-selection-coverage.md](admin-selection-coverage.md). The centered form and refresh-preservation regressions remain covered. Await Owner visual review.

### Admin dialog refinement — pending Owner visual approval

Shared responsive form refinements passed the 186-capture browser run and short-screen action visibility checks. See [the inventory](admin-dialog-refinement.md). No backend or schema changes.
