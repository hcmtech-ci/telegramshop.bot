# Owner requirement audit

Scope covers the original Phase A–G roadmap, subsequent Owner revisions, and
the accepted UI freeze. Evidence is synthetic unless explicitly identified as
isolated live evidence. Historical tests establish their recorded snapshot only.
The [final acceptance checklist](final-acceptance-checklist.md) retains the
original Owner dispositions and live-test boundaries.

## Compatibility, finance and upstream

| Requirement | Implementation / evidence | Disposition |
| --- | --- | --- |
| A — Python baseline, schema and format inventory | phase-a; TestPythonCompatibility, TestPythonBaselineMigrations | Verified with fixtures |
| B — password hashes, encrypted secrets, TOTP, recovery, session rotation | security_store, factor_controls; TestHTTPAuthentication, TestHTTPFactorAndOwnerControls, TestConcurrentFactorConsumption | Verified |
| B — CSRF, origins, throttling, permission checks | request_security, security_controls; TestRequestSecurityPrimitives, TestSystemConsolePermissions, TestMissingAdminPolicyFailsClosed | Verified |
| B — single writer and interrupted restore | runtime_lock, restore_recovery; TestRuntimeGuardCompatibility, TestJournaledRestoreRecovery, TestGoRestoreActivationAndRollback | Verified with synthetic databases |
| B — encrypted archive compatibility and retention | TestVersionAwareArchives, TestBackupDecompressionLimit, TestSystemBackupDeliveryIsolation | Verified locally; real delivery deferred |
| C — wallet ledger, top-ups, approvals and refunds | TestFinancialTransactions, TestFinanceRoutes, TestCheckoutAndReconciliation | Verified |
| C — durable intents, uncertain outcomes, no duplicate charges | TestXUIProvisionSettlesOnlyAfterVerifiedReadback, TestRecoveryCompensationEvidence, TestRecoveryRemoteCompensation | Verified with mocks |
| C — renewal modes and same client | TestRenewalLimitPolicies, TestCustomGroupRenewalSettlement, TestRenewalFinancialRecovery | Verified |
| D — authenticated panel management, encrypted credentials, strict transport | TestPanelAuthentication, TestPanelTransportPolicy, TestXUILoginCSRF | Verified with mocks |
| D — v3.12 VLESS identity, subscription and renewal | TestV3ClientReadEditDeletePreservesIdentityAndTraffic, TestXUIConnectionComparison; F09-E live report | Isolated live accepted |
| D — unsupported protocols and multi-inbound writes | Capability checks and phase-d matrix | Explicitly unsupported; no unsafe fallback |
| E — customer registration, catalog, wallet, purchase, top-up, history, support | telegram_bot and telegram_phasee tests, TestMiniSessionAndIsolation | Mock verified; live Telegram deferred |
| E — Admin identity, permissions, approval, manual issue, support and backup delivery | TestTelegramAdminWalletAndManualIssueUseDurableServices, TestTelegramTopupApprovalIsIdempotentAndPermissionChecked, TestSystemBackupDeliveryIsolation | Mock verified; actual delivery deferred |
| E+01–04 — groups, limits, allocation, overflow, durable reservations, alerts | TestCrossFlowGroupCapacityContention, TestCapacityConcurrentReservationsIdempotencyAndRecovery, TestCapacityAlertTransitions | Verified; external panel writers can race observations |
| E+05 — expiry, reminders, review without automatic deletion | TestCleanupDueRequiresConfirmedExpiry, TestPublicRetentionStateDoesNotInferRemoteDeletionFromHistory | Verified; automatic remote deletion excluded by Owner |
| E+06 — group plans, prices, revision checks | TestGroupPlansAPIRequiresPlanPermissionCSRFAndAudits, TestTelegramGroupPlanPurchaseSnapshotsServerPriceAndReplays | Verified |
| E+07 — customer-owned renewal consent and revocation | TestAutomationMiniAppConsentIsAuthenticatedScopedAndIdempotent, TestRevokedConsentBlocksClaimAndCharge | Verified; recurring purchases excluded |
| E+08 — bounded synchronization, stale evidence and retry | TestPanelSyncMockedRemoteCompletePartialRetryAndDisabled, TestPanelSyncInterruptedJobRecoveryIsIdempotent | Verified; absence never proves deletion |
| E+09 — transfer preview and review | TestTransferPreviewAndReviewAreReadOnlyAndProtected, TestTransferCapabilityIsExecutionDisabled | Verified; remote execution intentionally unavailable |
| E+10 — monitoring, emergency stop and freshness | TestHealthRoutesAndSamples, TestEmergencyCrossFlow, TestMonitoringPollerHasBoundedWorkersAndSkipsInflightPanels | Verified with mocks; live agent deployment separate |
| E+11 — operation evidence, bounded retries, compensation | TestRecoveryUnstartedRetrySafety, TestRecoveryConcurrentRetryDispatch, TestRecoveryEvidenceRetryLimit | Verified; ambiguous operations remain read-only |

## Interface and final acceptance

| Requirement | Implementation / evidence | Disposition |
| --- | --- | --- |
| F01–03 — branded navigation, themes, compact dashboard and charts | phase-f; console UI, browser and Node checks | Owner-approved design frozen |
| F04 — panel, inbound, client and group management; compact responsive controls | console panel modules; TestPanelManagement, TestPanelClientAuthorizationEditAndDeleteDependencies | Verified synthetic; real panels separately gated |
| F05 — plans, orders, renewals, redeem, wallet, payments | TestConsoleF05Workflows, TestConsoleRedeemManagement, TestConsoleShopContracts | Verified |
| F06 — operations, notifications, allocation and evidence | TestConsoleF06NotificationLinks, TestConsoleHistoryAccessAndUnread | Verified; mark read does not change delivery |
| F07 — profile, admins, settings, security, support and encrypted backups | TestSystemConsolePermissions, TestSystemWebSupportReply, TestBotSettingsProtectedCredentials | Verified |
| F08 — three customer presets, signed launch, ownership, purchases and key details | TestMiniSessionAndIsolation, TestMiniCheckoutAndRedeemReplay; corrected Home approved | Synthetic verified; actual Telegram launch deferred |
| F09-A–D — Overview, Spectrum and panel sections | panel overview and monitor Node tests, TestDashboardCountsRequireCompleteIdentity | Approved designs preserved |
| F09-E — masked key and subscription, same identity, copy/QR and settlement | TestCredentialPreviewDoesNotExposeCredentials, TestTelegramResultCopyButtons, F09-E live report | Isolated live accepted; public HTTPS per panel deferred |
| Global UI — centered dialogs, drafts, semantic actions, floating labels, image previews, responsive themes | admin UI coverage documents and browser audit; 30 Node checks | Design Freeze approved; preserve designs |
| FA-01 — source-backed and custom renewal without fabricated plan IDs | TestCustomGroupRenewalSettlement, TestRenewalSchemaMigration | Owner accepted v28 migration and isolated live |
| FA-02 — lost ledger | final acceptance evidence investigation | Owner accepted unrecoverable / settlement unknown; no speculative charge or refund |
| FA-03 — free renewal, disable, consent withdrawal | TestFreeRenewalAuthorizedAndReconciled, TestRevokedConsentBlocksClaimAndCharge | Owner accepted; new connections denied, existing tunnels may persist |
| FA-04 — four finite/unlimited modes and explicit prices | TestUnlimitedTermModes, TestUnlimitedCheckoutModes, TestUnlimitedSchemaMigration | Owner accepted v29 and isolated expiry/quota tests |
| FA-05 — bot customer/admin, Mini App, financial and allocation workflows | Telegram and Mini App tests above; staging runbook | Mock verified; live bot, single external consumer and real launch deferred |
| FA-06–09 — remaining security and operational gates | Security, backup, release and live gates below | No complete independent milestone specifications recorded; FA-08 existing-session termination remains unresolved |
| FA-10A — final UI audit and Owner design approval | admin-final-ui-ux-audit and approved design references | Owner approved UI Design Freeze; fresh-host manual accessibility remains deferred |
| Host cumulative RX/TX — actual kernel counters and scope | host_monitor_agent, TestMonitorCumulativeCounters, host-counters.test.mjs | Implemented optional current counters; older agents report unavailable, no inferred history |
| Phase G — signed releases, installation, backup and rollback | TestSignedReleaseVerification, TestReleaseLifecycle, Linux lifecycle rehearsal | Local/isolated verification; persistent boot and power loss require disposable VM |
| Low-resource workload | isolated Linux measurements and wallet benchmark | Limited synthetic evidence; sustained production workload not established |
| Public HTTPS, payment providers, real Telegram, fresh VPS | live verification runbooks | Owner-controlled credentials and approvals required |
| Security, legal and compliance | static findings inventory and security review | Automated triage complete; independent security and legal review remain Owner gates |

## Boundaries

The existing-session revocation limitation cannot be resolved by deleting
cached configuration. No shared VPN service may be restarted for a single
client. Host totals are kernel counters since interface reset, may include
non-VPN traffic, and can reset or change when interfaces change. They do not
provide historical byte totals. Schema v29 remains unchanged.
