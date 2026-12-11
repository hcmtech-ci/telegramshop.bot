# HCM VPN Management (development repository)

HCM VPN Management is a Telegram-based VPN shop and operations system. This repository contains the current Python application and an opt-in Go migration prototype. The Go prototype is still under phased development; the Python application remains the supported runtime described by the existing deployment guides.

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

The Python application is the current supported product baseline. Its source includes the customer Telegram bot, Admin Web App, Telegram Mini App APIs, SQLite migrations, wallet and order processing, panel/inbound management, 3x-UI integration, support inbox, monitoring, and encrypted backup/restore. Deployment procedures are documented in `deploy/`; documentation does not mean every host platform or live integration has been verified in this development session.

The Go backend and Telegram Bot are an opt-in migration prototype in `migration/go-prototype`. Phase E adds Go Telegram functionality over the compatible SQLite schema. It is not yet feature parity and must not be run concurrently with the Python polling bot using the same token. The Admin Web UI, complete Mini App parity, automatic panel allocation, production installer/update system for Go, and a production cutover are not implemented as Go migration deliverables.

**Current migration phase:** Phase E implementation is complete in the current working tree. E5 message-template coverage and Admin Telegram interaction checks are implemented. The Windows full-suite restore failures and Linux release gates listed below remain unresolved; this is not a production release or migration approval.

### Status labels

- **Implemented in Python source:** current bot, Admin Web App, Mini App endpoints, SQLite business/security stores, XUI adapter, monitoring and backup workflows.
- **Implemented in Go prototype:** opt-in Telegram operations, customer maintenance/pause gate, durable support and broadcast operations, free-key/redeem flows, reminders, wallet/manual issuance workflows, and shared template lookup for covered messages.
- **Tested in this worktree:** focused Phase E Go tests, `go vet ./...`, package-wide gofmt verification, and `git diff --check` passed on Windows. The full Go suite was attempted and failed only in restore tests because Windows denied hard links and the restore-interruption child process did not reach its injection point. See `migration/phase-e.md` for exact failures.
- **Not verified here:** Python automated suite (no usable Python interpreter), full Go suite on Windows (restore tests fail because of hard-link permissions and interruption behavior), Linux restore/recovery, race detection, power-loss durability, performance, live Telegram, live 3x-UI interoperability, and actual VPS/HTTPS deployment.
- **Planned or incomplete:** complete E5 message catalog and Admin interaction tests, Go Admin Web UI, Go Mini App parity, production migration/cutover, installer/update automation for Go, and automatic panel allocation.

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

1. Finish Phase E5: catalog every editable Telegram-facing message, preserve custom values through migrations, and complete interaction, replay, duplicate/concurrency, and permission tests.
2. Rerun focused and full Go validation; resolve the Windows restore failures or record Linux-only verification with evidence. Run Python tests where Python is available.
3. Complete the required Linux release gates and staged interoperability checks before considering any production cutover.
4. Keep later phases (Go Admin Web UI, Mini App parity, production installer/update system, and automatic panel allocation) out of scope until Phase E is accepted.

This README describes the development repository, not a production release promise.
