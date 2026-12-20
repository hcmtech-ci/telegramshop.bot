# HCM Manager v1.0.0_hcm — final acceptance audit

Decision — **BLOCKED for public release**. The offline candidate is signed and verified. Owner publication approval, independent security review and the environment-specific gates below remain open. UI Design Freeze is preserved. No deployment or Git publication was performed.

## Evidence rules

PASS means the stated check ran in its stated environment. PARTIAL means automated or historical evidence covers only part of the requirement. FIXED records a correction with verification; OWNER REQUIRED and NOT TESTED remain open. Synthetic API fixtures do not establish live Telegram, VPN or payment acceptance.

Baseline and scope are recorded in [Owner requirement audit](owner-requirement-audit.md), [roadmap and checklist](final-acceptance-checklist.md), [functional page inventory](admin-functional-action-coverage.md), [design freeze](design-feature-freeze.md), [prior release audit](final-release-audit-v1.0.0_hcm.md) and [signing guide](../deploy/release-signing.md). The repository has uncommitted changes; the archive manifest identifies the actual source snapshot.

## Admin page traceability

All rows use the existing Admin session and route authorization. UI sources are in console-ui; the page inventory details actions. Browser coverage uses synthetic Owner fixtures and permission-denial checks. Test names below are relevant package tests, not proof of every possible action or external service.

| Page | Implementation | Relevant test evidence | Authorization / boundary | Status |
|---|---|---|---|---|
| Overview | `console_dashboard.go` | `TestDashboardCountsRequireCompleteIdentity`, `TestDashboardSummaryPermissions` | destination permissions | PARTIAL — synthetic route coverage |
| Server Groups | `server_groups.go` | `TestServerGroupsMigrationV11IsAdditiveAndRegistered`, `TestServerGroupManagementAPIsAndSafety` | panels; dependent records | PARTIAL — synthetic route coverage |
| Panels | `panel_store.go` | `TestPanelManagement` | panels; credential protection | PARTIAL — synthetic route coverage |
| Inbounds | `panel_read_http.go` | `TestCapacityDefaultPanelLimit85AcrossEligibleInbounds`, `TestPanelSyncDetectsManagedClientMovedToAnotherInbound`, `TestTelegramRenewalOffersRemainBoundToExistingKeyGroup`, `TestTransferIdentityEvidenceRequiresCompleteIdentityAndInbound` | panels; read-only inspection | PARTIAL — synthetic route coverage |
| Clients | `panel_client_http.go` | `TestPanelClientAuthorizationEditAndDeleteDependencies` | keys + panels; fresh revision | PARTIAL — synthetic route coverage |
| Customers | `console_shop_http.go` | `TestAutomationCustomerNoticeOutboxDeliveryAndRetry`, `TestAutomationTelegramHistoryIsCustomerScoped`, `TestCustomerGateMaintenancePauseAndSpamWindow` | customers; linked workflow permissions | PARTIAL — synthetic route coverage |
| Plans | `group_plans_http.go` | `TestGroupPlansAPIRequiresPlanPermissionCSRFAndAudits`, `TestGroupPlansMigrationV18IsAdditiveAndIdempotent`, `TestHistoricalV17StageAdvancesToGroupPlansV18` | plans; reference checks | PARTIAL — synthetic route coverage |
| Orders | `console_shop_http.go` | `TestConsoleShopContracts` | keys; immutable financial history | PARTIAL — synthetic route coverage |
| Renewals | `renewal_finance.go` | `TestAutomationRenewalPreservesClientIdentityAndChargeAndBlocksManualPending`, `TestFreeRenewalAuthorizedAndReconciled`, `TestEmergencyRenewalAndTopup`, `TestManagedCleanupClaimGuardsRenewal` | renewals; verified settlement | PARTIAL — synthetic route coverage |
| Free Keys & Redeem Codes | `console_redeem_management.go` | `TestConsoleRedeemManagement`, `TestRedeemBatchClaimIsAtomicRestartSafeAndOneUse`, `TestGroupedRedeemCapacityAndReplay`, `TestMiniCheckoutAndRedeemReplay` | keys; reference and in-flight guards | PARTIAL — synthetic route coverage |
| Wallet | `finance.go` | `TestFinancialTransactions` | wallet; reason and audit | PARTIAL — synthetic route coverage |
| Top-ups | `finance_http.go` | `TestFinanceRoutes` | payments; approval idempotency | PARTIAL — synthetic route coverage |
| Transactions | `console_shop_http.go` | `TestFinanceRoutes` | wallet; read-only ledger | PARTIAL — synthetic route coverage |
| Payment Accounts | `finance_http.go` | `TestFinanceRoutes` | payments; referenced records | PARTIAL — synthetic route coverage |
| Server Health | `health_http.go` | `TestHealthProbe`, `TestHealthMigration`, `TestHealthRoutesAndSamples`, `TestHealthClassification` | monitoring; read-only | PARTIAL — synthetic route coverage |
| Panel Synchronization | `panel_sync.go` | `TestPanelSyncCompleteSnapshotStoresSafeObservationsAndConflicts`, `TestPanelSyncDetectsManagedClientMovedToAnotherInbound`, `TestPanelSyncDoesNotFlagProvisioningCompletedAfterSnapshot`, `TestPanelSyncEncryptedRestorePreservesSettingsAndInvalidatesEvidence` | panels; evidence and guarded reconciliation | PARTIAL — synthetic route coverage |
| Transfer Review | `transfer_http.go` | `TestTransferReviewMigrationV22IsAdditiveAndIdempotent`, `TestTransferIdentityEvidenceRequiresCompleteIdentityAndInbound`, `TestTransferReviewUUIDValidationIsStrict`, `TestTransferCapabilityIsExecutionDisabled` | panels; execution disabled | PARTIAL — synthetic route coverage |
| Operations Center | `recovery_review.go` | `TestCapacityConcurrentReservationsIdempotencyAndRecovery`, `TestCapacityRestartRecoveryKeepsWorkingProvisionReservationUncertain`, `TestRecoveryEncryptedRestore`, `TestMonitoringAlertCooldownRecoveryAndOutboxRetry` | per-operation authorization and revision | PARTIAL — synthetic route coverage |
| Allocation History | `allocation_http.go` | `TestCrossFlowGroupCapacityContention`, `TestAutomationV20MigrationKeepsUncertainLegacyPurchaseFinancialAndCapacityState`, `TestCapacityAlertTransitions`, `TestOwnerModeNoticesAndCapacityRestartDelivery` | panels; read-only history | PARTIAL — synthetic route coverage |
| Notifications | `console_communication.go` | `TestConsoleF06NotificationLinks`, `TestRecoveryEventNotificationsAndProvenance` | notification permission; read state separate | PARTIAL — synthetic route coverage |
| Telegram Bot | `console_bot_settings.go` | `TestAutomationTelegramHistoryIsCustomerScoped`, `TestTelegramResultCopyButtons`, `TestTelegramAPIAndPollingUseMockService`, `TestTelegramAPIFailureDoesNotReturnProviderBody` | owner; protected configuration | PARTIAL — synthetic route coverage |
| Support Inbox | `telegram_support.go` | `TestSystemWebSupportReply`, `TestTelegramSupportMediaDeduplicatesByMessageID`, `TestTelegramSupportReplyTextAndMediaAreStoredIdempotently` | support permission; reviewed replies | PARTIAL — synthetic route coverage |
| Message Templates | `console_communication.go` | `TestTelegramTemplateFallsBackWhenRequiredPlaceholderIsMissing` | templates permission; validation | PARTIAL — synthetic route coverage |
| Backup & Restore | `restore_recovery.go` | `TestBackupDecompressionLimit`, `TestSystemBackupDeliveryIsolation` | owner; offline coordinated restore | PARTIAL — synthetic route coverage |
| Admin Accounts | `security_admin.go` | `TestAutomationAdminAuthorizationPolicyAndAudit`, `TestMissingAdminPolicyFailsClosed`, `TestTelegramAdminWalletAndManualIssueUseDurableServices`, `TestTelegramAdminGroupIssueCallbacks` | owner; permission and session controls | PARTIAL — synthetic route coverage |
| Security & Audit | `security_http.go` | `TestRequestSecurityPrimitives` | owner/security; audit retained | PARTIAL — synthetic route coverage |
| My Profile | `security_http.go` | `TestProfileMultipartPersistence` | authenticated self; upload validation | PARTIAL — synthetic route coverage |
| Feature Modules | `console_ui.go` | `TestConsoleF05Workflows`, `TestConsoleF06NotificationLinks`, `TestConsoleHistoryMigrationAtomic`, `TestConsoleHistoryAccessAndUnread` | navigation; destination authorization | PARTIAL — synthetic route coverage |
| Settings | `console_system_http.go` | `TestSystemSchemaAtomic`, `TestSystemEncryptedCompatibility`, `TestSystemConsolePermissions`, `TestSystemSettingsJournaledRestore` | owner/configuration permissions | PARTIAL — synthetic route coverage |

## Owner requirement traceability

| Section | Implementation and verification | Status / remaining limitation |
|---|---|---|
| 01 Baseline | AGENTS.md, roadmap, checkpoints, prior audits, git status and source manifest reviewed | PASS for inspected snapshot |
| 02 Admin | 29 rows above; console UI and Go authorization tests; browser fixture audit | PARTIAL; live permission combinations and all external actions require Owner acceptance |
| 03 VPN | xui_client.go, xui_clients.go, xui_provision.go, xui_renewal.go; adapter and reconciliation tests | PARTIAL; F09-E isolated live evidence historical; real VPN connectivity and existing-session termination remain gated |
| 04 Allocation | allocation.go, capacity.go, allocation_controls.go; contention and group tests | PARTIAL; defaults 8/inbound and 85/panel; external writers may race observations |
| 05 Issuance | provisioning.go, manual_issue.go, credential_preview.go, xui_subscription.go; result and isolation tests | PARTIAL; real end-to-end client connectivity requires isolated VPN |
| 06 Expiry | key_retention.go, key_cleanup_xui.go, key_cleanup_review_http.go, console-ui/shop.js; expiry and review tests | FIXED review access; automatic remote deletion BLOCKED because upstream lacks atomic identity/expiry guard. Default retention 10 days. No live client is deleted by review. |
| 07 Plans/renewal | group_plans_http.go, free_renewal.go, renewal_finance.go, xui_renewal.go | PARTIAL; synthetic renewal, idempotency and unlimited tests; upstream live behavior separately gated |
| 08 Redeem | console_redeem_management.go, free_keys.go, free_keys_test.go | PARTIAL; synthetic management and concurrency; real provisioning gated |
| 09 Finance | finance.go, finance_http.go, payment_proof.go, financial_dispatch.go | PARTIAL; integer MMK and synthetic settlement tests. FA-02 original settlement unknown, no speculative adjustment. |
| 10 Telegram | telegram_bot.go, telegram_handlers.go, automation_telegram.go, telegram_support.go | PARTIAL; mock transport and callbacks tested; real bot and payment delivery OWNER REQUIRED |
| 11 Mini App | mini_customer.go, mini_session.go, mini_records.go, mini-ui | PARTIAL; synthetic authentication, isolation and purchase tests; real Telegram launch OWNER REQUIRED |
| 12 Support | telegram_support.go, console_communication.go | PARTIAL; synthetic replies and permissions; actual Telegram delivery OWNER REQUIRED |
| 13 Admin security | security_store.go, factor_controls.go, security_controls.go, request_security.go | PARTIAL; synthetic session, CSRF, factor, permission and rate-limit tests; independent review required |
| 14 Profile | security_admin.go, profile_multipart_test.go, avatar_webp_test.go, console-ui/profile-crop.js | PARTIAL; synthetic decoder and browser tests; exact size boundaries covered only where test fixtures assert them |
| 15 Emergency Stop | security_controls.go, emergency controls in protected flows; TestEmergencyCrossFlow | PARTIAL; blocks configured protected operations, does not terminate existing VPN tunnels |
| 16 Updates | deploy/update-worker.py, hcm-release, console_release_http.go | FIXED journaled recovery; isolated real systemd service and signed binary tests with simulated GitHub transport; actual GitHub publication not tested |
| 17 Versions | build_version.go, hcm-version.txt, console_release_http.go | PASS embedded version on native amd64 binaries; other architectures cross-built |
| 18 Monitoring | monitoring_worker.go, panel_monitor.go, health.go, scripts/host_monitor_agent.py | PARTIAL; synthetic counters and stale handling; live external hosts gated |
| 19 Backup | automation_worker.go, restore_recovery.go, restore_cli.go | PARTIAL; isolated encrypted backup/restore and integrity tests; real Telegram delivery and external cloud backup not established |
| 20 Database | database_migrations.go, schema_registry.go, runtime_lock.go | PARTIAL; synthetic migration, crash and concurrency tests; schema remains v29 |
| 21 Installation | deploy/public-distribution, install-windows.ps1, compose.hcm.yaml | PARTIAL; actual Ubuntu amd64 systemd installer; Windows/arm64 cross-build, Docker engine unavailable, no shared-host reboot |
| 22 Performance | isolated 256 MiB / 25% CPU service; 100 health requests in 5.11s, peak RSS 14,580 KiB | PARTIAL; synthetic idle/health only, 1 CPU host and 20 GB disk; sustained 2 CPU / 4 GB / 100 GB workload NOT TESTED |
| 23 UI | console-ui, mini-ui, browser audit scripts | PARTIAL; synthetic real-browser interactions across eight widths and two themes; frozen designs preserved |
| 24 Security scans | govulncheck, gosec, audit-repository-secrets.py, security-static-findings.csv | PARTIAL; gosec SSA analysis incomplete; findings require human review; pattern scans do not prove absence of secrets |
| 25 Signing | scripts/hcm-signing-store.py and production pin in deploy/publication | PASS protected existing Ed25519 identity and recovery copy verified; portable off-device custody OWNER REQUIRED |
| 26 Publication | scripts/prepare-release-candidate.py, deploy/publication/verify-assets.py | PASS offline allowlist, manifests and checksums; actual repository creation and publication OWNER REQUIRED |
| 27 Defects | cleanup review UI and interrupted worker recovery, checksum ordering | FIXED; tests listed below |
| 28 Final execution | evidence below | PARTIAL until all outstanding checks complete |
| 29 Deliverables | this report and private/public inventories | PARTIAL; publication and live acceptance gated |
| 30 Execution | isolated fixtures and dedicated services only | PASS no production changes, commit, push or publication |

## Confirmed corrections

- High — hard-killed update worker could leave the service stopped. Durable protected journal precedes service stop; recovery checks schema and previous binary, restores the previous version and health, preserves rollback target, and blocks further requests on uncertainty. Worker unit tests and an isolated systemd interruption exercise passed.
- Medium — protected expiry-review endpoints had no Admin UI. Connected review from authorized key and order details, with existing reauthentication and revision checks. No automatic remote deletion was enabled. Browser evidence is recorded separately.
- Medium — Windows path sorting produced a checksum inventory order inconsistent with Linux verification. Sort by filename explicitly and verify the complete candidate.

## Expiry limitation

3x-UI v3.12 readback can verify UUID, email, subscription and inbound, but its deletion endpoint cannot atomically compare identity and expiry at mutation time. A concurrent external renewal or reassignment can invalidate a read. The protected review records evidence and decisions only. v2.8.11 and unknown versions remain manual/unsupported. The application does not automatically delete clients or promise termination of open sessions. Review requires panels and keys permissions, CSRF and recent verification. The 10-day default is configurable; unlimited validity is never due.

## Test evidence

See the private evidence directory and test-results addendum below. Commands use synthetic fixtures. Historical live reports are not new live acceptance.

## Platform matrix

| Platform | Evidence | Status |
|---|---|---|
| Ubuntu 26.04 amd64 | real isolated systemd installer, bootstrap, health, restart and signed update/rollback | PASS for isolated paths; no host reboot |
| Debian / other Ubuntu releases | not available as native test hosts | NOT TESTED |
| Linux arm64 | cross-build and production manifest/signature verification | PARTIAL; native execution untested |
| Windows amd64 | native executable version/schema check; signed package | PARTIAL; non-admin host, service lifecycle untested |
| Windows arm64 | cross-build and signature verification | PARTIAL; native execution untested |
| Docker / Compose | no Docker or Podman engine on test VPS; local WSL inaccessible and no Docker CLI | NOT TESTED; container execution required |
| Physical reboot / power loss | shared VPS must remain online | OWNER REQUIRED disposable VM |

## Security and financial boundaries

The security inventory contains 144 static findings, including intentional jitter, protected paths, SQL construction and cryptographic compatibility cases. See [individual triage](../deploy/security-static-findings.csv). The scanner could not build full SSA for the main package. Three working-tree pattern matches are synthetic test literals in console_bot_settings_test.go, xui_client_test.go and xui_subscription_test.go. Pattern scans do not prove absence of arbitrary encoded or image-embedded secrets. Independent review remains required. No real payments, live customer operations or production panel changes were made.

## Private and public distribution

Private source archive and member hashes are generated separately under the private evidence directory. Exclude runtime databases, credentials, private signing stores, DPAPI data, payment records and customer data. Public candidate contains only signed installers/binaries, update assets, public key, checksums, release notes and public guides. Its exact allowlist is enforced by deploy/publication/verify-assets.py. Repository names and final installer URLs require Owner configuration; the workflow remains a template. Do not publish test-signed packages.

Production signing fingerprint `3ebc0c418e34b99bb895e7090b01fc019f3031d2761977a9457110f1e1d7415c`. Existing encrypted PKCS#8 and DPAPI recovery copies were verified without exporting secrets. See [recovery instructions](../deploy/release-signing.md). Portable off-device backup is Owner controlled.

## Install and rollback

Use the independently verified fingerprint and [installation guide](../deploy/public-distribution/INSTALL.md). Verify the signed manifest before running any script. Use [update](../deploy/public-distribution/UPDATE.md) and [rollback](../deploy/public-distribution/ROLLBACK.md) guides. Preserve both databases, configuration, encryption keys and backups. Never retry a recovery-required update until reconciled.

## Owner-only checklist

- Independently verify and distribute the public fingerprint; export and retain a portable encrypted backup offline.
- Authorize and configure separate private source and public distribution repositories, public URLs, release environment and fingerprint variable.
- Verify live Telegram, real KBZPay, public HTTPS and authorized VPN on a fresh VPS using isolated accounts.
- Verify native arm64, supported OS versions, Windows service, actual Docker/Compose, persistent reboot and full target workload.
- Obtain independent security and legal/retention review; resolve FA-02 settlement only with authoritative evidence.
- Accept the remaining existing-session revocation limitation and unavailable automatic cleanup; approve publication separately.


## Final test-results addendum

Source HEAD c9e46d1cb5b85c93325aa024331bfad8ec70852d; 252 working-tree status entries at audit time. The private archive manifest identifies the uncommitted snapshot. No commit was created.

| Check | Execution and outcome | Evidence under the private hcm-release-verification directory |
|---|---|---|
| Go regression | Windows, fixture-enabled go test -count=1 -json ./...; 202 top-level and 66 subtests passed, 0 failed or skipped. Main package 270.239 s, release command 4.852 s. | final-v100-packages/go-acceptance.jsonl |
| Go vet | Windows go vet ./... passed; Linux go vet ./... passed. | final-v100-packages/go-vet.txt; Linux vet-status passed |
| Linux race | Actual isolated Linux amd64, CGO_ENABLED=1 go test -race -p 1 -timeout 45m -count=1 -json ./...; 203 top-level and 66 subtests passed, 0 failed or skipped. Main package 1141.683 s, release command 1.024 s. Exit 0. | final-v100-packages/linux-race.jsonl |
| Frontend / Python | Node 30 passed; Python 20 passed; deployment Python 8 passed. | final-v100-release/node-tests.txt, python-tests.txt, python-deploy-tests.txt |
| Admin browser | Actual Chrome interactions with synthetic API fixtures, 550 checks passed across 320, 360, 390, 768, 1024, 1280, 1440, 1920 px in Light/Dark. Cleanup review 6 viewport/theme combinations passed. | final-v100-browser-complete; final-v100-cleanup-browser |
| Customer browser | Actual Chrome with synthetic APIs, 360/768/1440 px, three presets and Light/Dark, navigation, appearance and consent flows passed. Corrected a test selector after the appearance control changed. | final-v100-mini-browser |
| Installer and worker | Earlier signed candidate ran on isolated Linux systemd with fresh SQLite bootstrap, health, integrity, update/rollback and interruption/failure exercises. Final candidate changes embedded UI; final full Go/race/browser checks passed. Transfer of the final package to the VPS repeatedly reset, so exact final package installation was not rerun there. No shared-host reboot. | Earlier isolated /var/tmp/hcm-public-check-20261221 and final-v100-release/worker-final.py; final-v100-packages |
| Security | govulncheck reported 0 reachable, 0 imported, 20 module-only advisories. Gosec reported 144 findings; per-finding triage is in deploy/security-static-findings.csv. SSA analysis of main was skipped due to type errors. Independent review remains open. | final-v100-release/govuln-final.txt, gosec-final.json, gosec-final.log |
| Secret scan | Working tree and Git history pattern scans identified synthetic test literals; 3 working-tree matches. ZIP scan: 3 archives, 72 entries, 0 pattern matches, 71 images not visually reviewed. This cannot exclude arbitrary encoded secrets. | secret-final.json; zip-final.json |
| Signed releases | Four production-key signed platform packages and exact public allowlist verified offline, including manifests, binary signatures, checksums and tamper rejection. Native execution is limited to available platforms. | v100-final-signed/; v100-public-final/SHA256SUMS |

Final private source snapshot and per-member hashes are in hcm-release-verification/v100-private-source-final/. Public candidate is hcm-release-verification/v100-public-final/. These directories are outside the repository. Earlier similarly named candidates are superseded.

No automatic remote deletion is claimed. The adapter cannot atomically compare identity, expiry and assignment while deleting. The implemented authorized review preserves active or renewed clients and requires external reconciliation. Live deletion, tunnel termination, real payment and Telegram delivery remain unverified.

Exact final package transfer was blocked by repeated SSH connection resets. Re-run the clean installer on the Owner's disposable host using the pinned production public fingerprint. The previous isolated systemd test establishes installer behavior for the earlier candidate only.
