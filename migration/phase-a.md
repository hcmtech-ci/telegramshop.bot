# Migration Phase A

The Python implementation remains the compatibility baseline. The local checkpoint on the Go branch is `40a45091973414391d1a61de5576420ef9d4485e`. Keep a single production writer and a single Telegram consumer during any future cutover. The prototype binds only to loopback and creates its own disposable database. It has no production configuration, credentials, bot polling, or provisioning endpoints.

## Feature parity inventory

| Area | Python baseline | Go acceptance gate |
| --- | --- | --- |
| Customer bot and Mini App | Shop, signed Telegram launch, wallet, top-ups, keys and copy actions, orders, renewals and support | Keep callback/deep-link workflows and numeric ownership. Port Mini App assets incrementally and test signed requests and isolation. |
| Admin bot and web | Customer list, manual issuance, free keys and codes, Panel/Inbounds, payment approvals, plans, KBZPay QR, support and media, configurable messages and broadcasts | Replay equivalent fixture workflows and role checks. Preserve enabled settings, copy links, Burmese text, and audit history. |
| Security | Scrypt, optional encrypted TOTP and Owner enforcement, one-time recovery, session rotation, CSRF, throttling, verified Telegram bindings, proxy handling and SSH recovery | Interchange tests for hashes and ciphertext; behavioral tests for policy, replay, revocation, reauthentication and emergency recovery. |
| Financial storage | Wallet ledger and guarded top-up and checkout, durable renewal and manual issuance. Ordinary purchase recovery and mandatory wallet-adjustment reasons remain gaps. | One SQLite writer per transaction; durable provisioning intent and stable client identity, reconcile before retry, reasoned adjustments and concurrency tests. |
| Panel/keys | 3x-UI session reuse, panel-wide and attributed online counts, key quota and expiry, strict web URL checks | Keep subscription and UUID identifiers, preserve counters, handle outages independently, treat ambiguous data as unavailable. Test against sanitized responses from supported versions. |
| Dashboard and UI | Compact Admin shell, customer Mini App, themes and branding | Reuse CSS tokens, Burmese copy, key cards and navigation patterns. Add Groups, Clients, dense Inbounds, usage bars, sorting and scoped bulk operations as new work. Unavailable stays distinct from zero. |
| Renewals | Existing add/replace data and time policies with confirmation | Preserve existing policies and history; add keep/unlimited options only with explicit integer-limit and reconciliation tests. |
| Backups and restore | SQLite backup API, Fernet v1, Owner delivery slots, 15-minute and daily retention, offline restore | Compatibility both ways, daily at 06:30 Yangon, bounded memory and upload size, schema checks and lockout-safe restore. Keep panel backups separate. |
| Packaging and updates | Ubuntu/Debian systemd, Nginx, optional Compose. No signed update service. | Stage signed immutable artifacts with detached verification, isolate updater privilege, preserve data and require reconciliation before unsafe rollback. |

## Data formats and risks

- Two SQLite files, WAL/foreign keys, historical additive migrations, signed 64-bit wallet and traffic counters, JSON key metadata and intent payloads. Keep CSS/TypeScript conversions exact for integer identifiers and MMK.
- Admin password hashes are `scrypt-v1:<hex salt>:<hex hash>` using N=131072, r=8, p=1, 32-byte output. Bound concurrent password hashing because a single derivation uses about 128 MiB of working memory.
- Panel and monitoring credentials and TOTP seeds use Fernet with the application key. Backups use a separate Fernet key over a ZIP with two SQLite copies and a versioned manifest with hashes and schema identifiers. Recovery-code and session-token hashes use SHA-256. Do not replace legacy hashes or rotate keys during cutover.
- A full backup may allocate multiple copies of large byte strings. Measure peak memory and limit backup/concurrent authentication work before a 1 GB cutover. Retain strict archive member and schema allowlists. Never trust a successful panel response and a local financial commit as a single transaction.

## Proposed structure and dependencies

Use one Go module with `cmd/shop`, `internal/{auth,store,wallet,orders,keys,panels,telegram,backup,httpapi}`, and `web/{admin,mini}` with compiled embedded assets. Keep the updater separate and restricted. Prefer the Go standard library for HTTP, scheduling, SSE, crypto primitives and ZIP, one pure-Go SQLite driver, and Go scrypt support. The prototype probes modernc SQLite and x/crypto scrypt, using provisional versions for the spike. Review and pin supported versions before production. Select a vetted Fernet implementation before shipping any decoder. Node/TypeScript are build-time tools only.

## Validation commands

Generate vectors with the existing Python cryptography dependency into a new temporary directory using `python fixture.py <new-temp-dir>`. Set `SHOP_FIXTURE_DIR` to that absolute directory, then run `go test -v -bench . -benchmem -cpu 1` from `migration/go-prototype`. The ZIP fixture is a format probe, not a production backup or a restore test. Run `go run .` and request `http://127.0.0.1:8099/health` for a disposable HTTP smoke check.

Recommended order after approval: compatibility fixtures from the actual Python migration chain, security contracts, read-only panel/overview, durable wallet and provisioning, customer/Admin workflow parity, UI, backups, signed updater, then resource and cutover rehearsals on a 1 vCPU / 1 GB Linux host.

## Initial results

Windows amd64, Intel i7-8665U, Go 1.27.4. Python SQLite primary-key balance reads had a median of 15.86 µs across five runs of 50,000 reads. The Go driver probe with one Go CPU measured 37.85 µs per read and 416 allocated bytes per operation. The probe's loopback health check returned HTTP 200, first observed after 3.60 seconds including the PowerShell client and polling. The process working set at that check was 15.6 MiB and its CPU time was about 0.016 seconds. These are local measurements of a synthetic workload, with distinct drivers and harnesses. They do not establish service performance or a Go speedup.

One interoperability test passed for a Python-produced SQLite row, scrypt verifier, Fernet token and v1-style ZIP member checksums. Full application-schema backups and restore, live panel and Telegram behavior, concurrent financial operations and Linux VPS resource limits are unverified in the prototype.
