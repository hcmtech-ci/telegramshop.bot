# HCM Manager

**HCM Manager Go release:** the root [install.sh](install.sh) now starts the signed Go HCM release installer. See [INSTALL.md](INSTALL.md) for fresh installation, diagnostics and safe recovery. The older Python installer is preserved as [install-python.sh](install-python.sh); never run both pollers with the same token.

The signed installer includes the interactive `hcm` management CLI. See [installation](deploy/public-distribution/INSTALL.md), [CLI guide](deploy/public-distribution/CLI.md), and [publication steps](deploy/publication/INSTALL-AND-PUBLISH.md).

# HCM VPN Management (development repository)

HCM VPN Management is a Telegram-based VPN shop and operations system. This repository contains the Python baseline and the Go migration implementation. Go release installation is documented separately and requires isolated acceptance before any production cutover.

## Architecture

```mermaid
flowchart LR
  Customer[Customer in Telegram] -->|Bot API| PyBot[Python customer bot]
  Customer -->|HTTPS + Telegram initData| Mini[Python Telegram Mini App]
  Admin[Owner / Admin browser] -->|HTTPS| Web[Python Admin Web App]
  PyBot --> Shop[(SQLite shop database)]
  Mini --> Shop
  Web --> Shop
  Web --> Accounts[(Separate SQLite admin/session database)]
  PyBot --> XUI[3x-UI API]
  Web --> XUI
  Shop --> Backup[Encrypted application backups]
```

```mermaid
sequenceDiagram
  participant C as Customer
  participant B as Telegram bot
  participant S as Shop SQLite
  participant W as Admin Web App
  participant X as 3x-UI
  C->>B: Browse / order / top up / support
  B->>S: Read catalog, record request and wallet events
  W->>S: Configure plans, payment accounts and review operations
  W->>X: Test panel and manage/reconcile clients
  X-->>W: Panel result
  W->>S: Persist verified operation and audit history
  S-->>B: Durable customer notification work
  B-->>C: Receipt or status message
```

The shop database holds plans, payment accounts, customers, orders, wallet/ledger entries, keys, support, bot templates, and operational records. Admin credentials and sessions use a separate database. Panel passwords and backup archives are encrypted with keys supplied outside source control. 3x-UI remains the system that provisions and reports VPN clients.

## Current development status

The Owner approved the current UI designs and declared UI Design Freeze.
The [release readiness review](migration/final-release-readiness.md) records
verified work and outstanding acceptance gates. Follow the
[Go installation and rollback guide](deploy/go-release.md) for isolated release
rehearsals. Keep Telegram polling disabled until explicitly authorized.

The historical Python deployment procedures below remain available for the
existing baseline. Never run two polling consumers or share a writable database
between incompatible runtimes.

### Historical migration context

The Python application is the current supported product baseline. Its source includes the customer Telegram bot, Admin Web App, Telegram Mini App APIs, SQLite migrations, wallet and order processing, panel/inbound management, 3x-UI integration, support inbox, monitoring, and encrypted backup/restore. Deployment procedures are documented in `deploy/`; documentation does not mean every host platform or live integration has been verified in this development session.

The Go backend and Telegram Bot are an opt-in migration prototype in `migration/go-prototype`. Phase E adds Go Telegram functionality over the compatible SQLite schema. It is not yet feature parity and must not be run concurrently with the Python polling bot using the same token. The Admin Web UI, complete Mini App parity, automatic panel allocation, production installer/update system for Go, and a production cutover are not implemented as Go migration deliverables.

**Current migration phase** is F01, UI Architecture & Design System, on `redesign/go-core-v2` (shop schema v24). E+11 was locally accepted and backed up privately. The Go console foundation is served at `/console/` when running the Go prototype. Its module navigation prepares future integrations. The [F01 record](migration/phase-f.md) describes the current scope and limitations. The Python deployment remains the supported baseline.

Owner can stop all new key issuance. Authorized administrators can stop individual panels. A stop blocks affected new purchases and renewal execution before debit. Wallet top-ups remain available. A stop leaves existing clients alone and cannot cancel an already authorized network request. Pending outcomes require reconciliation. Only an authorized explicit release lifts the restriction. E+09 transfer execution remains unavailable. Automatic key deletion and recurring purchases remain excluded.

### Status labels

- **Implemented in Python source:** current bot, Admin Web App, Mini App endpoints, SQLite business/security stores, XUI adapter, monitoring and backup workflows.
- **Implemented in Go prototype:** customer-initiated group-plan checkout, wallet/key provisioning, per-key renewal foundations, server groups and automatic capacity-aware allocation, cleanup detection/manual review, encrypted backup/restore, and Telegram operations. E+08 adds opt-in panel synchronization, stale-safe capacity summaries, conflict detection, retry/restart handling, and protected APIs; local Linux acceptance is checkpointed, while production verification remains pending. E+09 adds protected, read-only transfer preview, capacity/compatibility checks, durable administrative review, and read-only evidence reconciliation. No transfer mutation is available.
- **Recurring purchase removal:** new purchase mandates and purchase-policy settings are rejected/omitted. The scheduler is renewal-only. Historical purchase mandate/execution and financial rows are retained, made inert, and reconciled conservatively during migration/restore.
- **Test status:** E+07's revised-scope regressions, encrypted restores, full Go suite, vet, and formatting passed on its final Linux source snapshot. Current E+08 source passed focused `TestPanelSync` regressions three times, encrypted historical/current restore and recovery tests, the full Go suite, `go vet -p 1 ./...`, and `gofmt` checks on the approved temporary Linux VPS. E+09 read-only transfer regressions passed three times on Linux; v21/v22 and historical encrypted restore/recovery checks, the full Go suite, vet, and formatting passed on the final source snapshot. A mocked sync test used 3 requests for one panel with one inbound and no per-client polling; its test process peak RSS was about 213 MiB (not a production runtime benchmark). The E+09 full test process peak RSS was about 574 MiB (also not a production benchmark). Local staged/unstaged diff checks pass. See `migration/phase-e-plus.md` for exact command evidence and archive fingerprints.
- **Not verified for release:** independent source audit, race detection, power-loss durability, production performance benchmarks, live Telegram, live 3x-UI interoperability, and actual VPS/HTTPS deployment. E+08 synchronization reads are not authoritative proof of remote deletion. Independent direct writes to 3x-UI can race HCM observations and capacity decisions. E+09 transfer execution is unavailable: the unmodified API lacks conditional client mutation and authoritative atomic traffic/cutover guarantees. Read-only preview and evidence do not guarantee transfer safety.
- **Planned or incomplete:** Go Admin Web UI parity, final customer Mini App UI, Go production installer/update and production cutover. Automatic key deletion and recurring automatic purchases are permanently out of scope.

## Supported installation and configuration

### Ubuntu/Debian VPS

The existing Python installer supports a guided Ubuntu/Debian deployment from a repository checkout. Read [`deploy/install.md`](deploy/install.md) before installation. Required external preparation includes public DNS for `admin.<base-domain>` and `mini.<base-domain>`, TCP 80/443 access, a Telegram bot token, and Owner credentials. The installer configures Python services, Nginx, HTTPS, database migrations, and systemd as documented. This is not a Go installer.

### Docker Compose

A Python application Compose setup is documented in [`deploy/compose.md`](deploy/compose.md), including Linux, Docker Desktop with Linux containers, and macOS instructions, persistent volumes, HTTPS proxying, and moving existing data. Platform startup still needs verification on the target host. Preserve the original encryption keys and stop services before copying SQLite data.

### Local Python development

Use Python 3.10 or newer. From the repository root on Linux/macOS:

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements.txt
cp .env.example .env
chmod 600 .env
```

Set local values in `.env` only; never commit it. At minimum, configure the Telegram bot token and Fernet key. Use the documented Owner bootstrap, trusted HTTPS origin, and Mini App URL settings when those features are needed. Initialize a disposable development database with:

```sh
.venv/bin/python -m scripts.migrate_database
.venv/bin/python run.py
```

`run.py` is the Python launcher. Database paths are configurable; defaults are under `database/`. Keep SQLite databases, sidecars, backups, uploads containing customer data, logs, virtual environments, and caches out of Git.

### Go migration prototype

From `migration/go-prototype`, use the Go version specified by its module/tooling. Go polling is opt-in and should use isolated test databases and mocked external services during development. Do not point it at production data or a live panel during local development. Review `migration/phase-e.md` for migration state and verification commands.

## Verification record and release gates

Latest focused Phase E test command passed on the Windows development host:

```sh
go test -run 'TestTelegramWalletInteractionPreviewConfirmReplayAndRevocation|TestBroadcastDurabilityRateLimitMediaCancelAndRecovery|TestReminderOutboxDeduplicatesAndHonorsMaintenanceAndPause|TestTelegramLabelDefaultsPreserveCustomizationAndCallbackIDs|TestTelegramMigrationRegistersV10|TestRedeemBatchClaimIsAtomicRestartSafeAndOneUse|TestTelegramSupportReplyTextAndMediaAreStoredIdempotently|TestLiveKeyUsageFormattingAndMiniAppButton|TestCustomerGateMaintenancePauseAndSpamWindow|TestTelegramAdminWalletAndManualIssueUseDurableServices|TestTelegram' -count=1 -timeout=180s
```

The complete Go test suite is **not passing on this Windows host**: `TestJournaledRestoreRecovery` cases, `TestStartupRejectsPendingRestore`, and `TestVersionAwareArchives` fail with hard-link `Access is denied`; `TestGoRestoreActivationAndRollback` does not reach its restore interruption point. These restore safety assertions have not been skipped or weakened. Python tests could not run because `python`/`python3` resolve to WindowsApps launchers and `py` is absent. The focused Phase E suite, `go vet ./...`, package-wide `gofmt -d`, and `git diff --check` passed on the final implementation tree.

Before any release or migration, Linux verification remains mandatory for restore activation/recovery, race detection, power-loss durability, performance, and interoperability with a staging Telegram bot and 3x-UI panel. Verify HTTPS and install/upgrade behavior on disposable VPSs. Do not treat local mocks as live verification.

## Development roadmap

The current E+11 working tree introduces shop schema v24 and an administrative Operations Center for issuance, renewal, top-ups, notification deliveries and capacity holds. Reviews have durable history and redacted evidence provenance. Controlled retry requires a proven unstarted order, fresh capacity, current authorization and a durable attempt budget. Its evidence worker performs bounded read-only checks on uncertain operations. Compensation verifies the original linked debit before adjusting a wallet. Recovery notices use the existing outbox; Telegram delivery cannot be guaranteed exactly once. The last accepted checkpoint is E+10 while final E+11 acceptance runs. See the [Operations Center contract](migration/phase-e11-api-contract.md) for supported API calls, permissions and retry limits.

1. Phase E+08 is locally checkpointed; see [`migration/phase-e-plus.md`](migration/phase-e-plus.md) and the [Phase F API contract](migration/phase-e08-api-contract.md).
2. E+09 revised read-only scope is locally checkpointed; see [`migration/phase-e-plus.md`](migration/phase-e-plus.md) and [`migration/phase-e09-api-contract.md`](migration/phase-e09-api-contract.md). Keep remote execution disabled unless the required server-side conditional mutation and authoritative cutover guarantees are independently verified.
3. E+10 passed synthetic Linux monitoring, financial concurrency, encrypted restore and focused race checks. Complete independent audit, full race, power-loss, performance, and staging interoperability gates before production release.
4. Keep Admin Web UI parity, Mini App parity, and production installer/update work planned until their phases are approved and verified.

This README describes the development repository, not a production release promise.

**Managed HTTPS recovery:** run `hcm ssl` to issue with acme.sh or import a trusted certificate after private backend setup. The installer’s `--ssl` option opens the same command. See [INSTALL.md](INSTALL.md). Existing data is not reinstalled.
