# Migration Phase B compatibility foundation

This work stays on `redesign/go-core-v2`. The Python compatibility checkpoint is `40a45091973414391d1a61de5576420ef9d4485e`. The Go additions live beside the Phase A probe. No deployment uses them. Do not run the test suite against live database paths.

## Standalone Go foundation

`shop-go serve` mounts the authentication router and a database health endpoint. It requires absolute `ADMIN_DB_PATH` and `DB_PATH` in the same data directory, an existing Admin database, `FERNET_KEY`, an exact HTTPS `ADMIN_WEB_ORIGIN`, and a loopback `GO_ADMIN_BIND` (default `127.0.0.1:8099`). `GO_TRUSTED_PROXIES` accepts explicit comma-separated addresses. The reverse proxy must terminate HTTPS and sanitize forwarded client addresses. Running the binary without arguments still launches the original synthetic Phase A probe.

The Admin startup checks the Python baseline fingerprint. Each database can independently record baseline version 1 in `PRAGMA user_version`, preserving Python's catalog fingerprint. No production shop migration or financial write is registered at startup. The pinned fingerprints represent the generated checkpoint fixtures. Older or customized catalogs require explicit review and an approved migration.

Go takes exclusive ownership of Python's `.shop-runtime.sqlite3` rollback-mode guard for the life of the server, during offline restore, and during SSH recovery. Use exactly the same data directory and guard for both runtimes. Stop and disable Python bot and Admin units, stop Compose containers if present, and wait for Python maintenance commands to finish before starting Go. To reverse cutover, stop Go before restarting Python. Raw SQLite clients do not participate and must remain stopped. The SSH recovery command accepts an absolute path to an existing `admin.sqlite3`, uses the same directory as `DB_PATH`, and requires a privileged interactive SSH terminal and typed confirmation. No HTTP endpoint invokes it. The production installer does not register these commands or the Go server.

The offline restore command takes the exclusive runtime guard and writes a verified encrypted pre-restore snapshot. Before application writes, it publishes an operation ID in a durable marker and authenticated journal. Before SQLite commits, the journal records separate Shop and Admin fingerprints of the intended result. Fingerprints cover the catalog, table values with their types, and SQLite sequences. Both runtime entry points fail closed while the marker exists. SQLite rollback journals and one attached transaction cover activation and a confirmed rewind. A per-operation encrypted receipt records the result before marker removal.

### Operator restore and reconciliation

Use an existing local installation data directory with both databases, the original recovery key, and the verified archive. Stop both runtime services and other database writers. From a privileged Linux terminal, provide `BACKUP_ENCRYPTION_KEY` through protected process configuration and use absolute paths:

```sh
shop-go restore-start /path/to/data /path/to/intended.enc /path/to/pre-restore.enc
shop-go restore-status /path/to/data /path/to/intended.enc /path/to/pre-restore.enc
shop-go restore-recover /path/to/data /path/to/intended.enc /path/to/pre-restore.enc
```

Use a new pre-restore destination for `restore-start`. `restore-status` checks both archives and inspects the current pair without enabling SQLite journal replay. If a hot journal prevents inspection, keep all writers stopped and use the confirmed recovery command to permit SQLite recovery. `restore-recover` accepts exact match evidence for a commit or rollback. If exactly one database matches the intended restore and the other matches the pre-restore state, it requests a separate confirmation to rewind both to the verified pre-restore pair. Unknown data may contain newer transactions. Preserve both databases, any SQLite journal files, the operation journal, and both archives for offline investigation. There is no force-clear option. Legacy unbound markers require manual investigation because they cannot prove operation identity.

Windows subprocess fixtures terminate both the initial restore and a confirmed recovery between Shop and Admin writes. Both interruptions leave the marker in place. Retrying recovers a consistent pair. Physical power loss during final commit on Linux remains a release gate.

### Mandatory pre-production verification

- [ ] Native Linux build and Linux cross-build
- [ ] Shared Python/Go maintenance guard on Linux, including contending processes and lock release after termination
- [ ] Privileged interactive SSH Owner recovery with successful reset, denied access, and audit verification
- [ ] Go race detection
- [ ] Physical power-loss and filesystem durability testing
- [ ] Pure-Go versus CGO SQLite driver comparison under equivalent conditions
- [ ] Authenticated HTTP latency, archive stress peak memory, and resource measurements on 1 vCPU / 1 GiB RAM
- [ ] Live Telegram and 3X-UI interoperability on staging

## Linux rehearsal

Use a disposable Ubuntu or Debian Linux instance or container constrained by its host to **1 vCPU and 1 GiB RAM**. Provide Go 1.23+, Python 3 with venv, a C compiler and development headers, curl, GNU time, and procps. Download dependencies in that environment. From the repository root:

```sh
python3 -m venv /tmp/shop-phase-b-venv
/tmp/shop-phase-b-venv/bin/pip install -r requirements.txt
PYTHON=/tmp/shop-phase-b-venv/bin/python bash migration/go-prototype/verify-linux.sh
```

On a disposable host with a working systemd user manager and delegated cgroups, run the rehearsal under equivalent CPU and memory limits from the checkout root:

```sh
systemd-run --user --scope -p CPUQuota=100% -p MemoryMax=1G \
  env PYTHON=/tmp/shop-phase-b-venv/bin/python bash migration/go-prototype/verify-linux.sh
```

CPU quota limits aggregate CPU time to one CPU. Use a one-vCPU guest if the test must also expose exactly one logical CPU.

The script uses synthetic credentials and databases, runs the race suite, reports restore peak RSS, and samples RSS and CPU before and after 200 loopback health requests at concurrency four. It reports p50/p95 health latency, binary size, and verifies graceful shutdown. The benchmark does not include authenticated service latency or a CGO-driver comparison. For driver parity, use an isolated harness with the same binary workload, query, fixture, connection cap, journal mode, busy timeout, concurrency and warm-up. Record contention and transaction results alongside latency and RSS before making a selection.

## Reproduce

Use the repository Python requirements and a Go toolchain. From `migration/go-prototype`:

```sh
scratch=$(mktemp -d)
export SHOP_PHASE_B_DIR="$scratch/b" SHOP_FIXTURE_DIR="$scratch/a"
python -B phaseb_fixture.py "$SHOP_PHASE_B_DIR"
python -B fixture.py "$SHOP_FIXTURE_DIR"
go test -v -bench . -benchmem -cpu 1
go vet ./...
```

The Phase B generator runs the real Python shop and Admin migrations twice, creates a representative synthetic database pair, encrypts the archive using the existing Python implementation, and rehearses offline restore. Go tests open the fixture shop database read-only. The Admin fixture is disposable and Go exercises the actual Python-format session, TOTP counter and recovery-code rows. Recreate the fixture on each run because security tests consume codes. The versioned Go metadata migration is exercised in its own scratch file. Adding tables to the shared Admin database before defining a cross-version backup contract would change its Python schema fingerprint.

## Compatibility matrix

| Area | Phase B check or open work |
| --- | --- |
| Customers, Telegram identities, wallet, ledger | Numeric fixture IDs, username and exact MMK values, read-only Go queries and Python restore assertions. |
| Payments, orders, plans, renewals, VPN identities | Sample records and order/inbound/plan associations, subscription identity, quota input and timestamps from the Python migrations. No Go financial writes. |
| Panels, monitoring, KBZPay and support | Real table layouts, decrypt panel and monitor values, preserve QR BLOB bytes and Telegram attachment metadata. No real QR image or Telegram file fetch. |
| Message templates, Admin and security tables | Python-generated catalog, scrypt, protected TOTP secret, recovery hash, permission and session rows. |
| Backup | Go verifies and stages the Python archive, checks both SQLite databases for integrity, foreign keys and compatible schema, and exercises transactional restore against isolated copies. |
| Shared schema migration | Python creates and reruns the real migrations. Go recognizes the exact checkpoint schemas and records the baseline version in the existing databases. Other schema upgrades remain open. |

## Security parity

| Area | Phase B status |
| --- | --- |
| HTTP and sessions | The standalone application router covers sign-in, protected Owner and customer routes, cookie flags, exact Origin, logout CSRF, session listing, individual and bulk revocation. The route tests run on disposable databases. |
| Factors | Fixture tests exercise password-only sign-in, TOTP enrollment and local PNG QR, factor-protected Owner changes, code regeneration and disabling. Concurrent store tests accept each TOTP or recovery code exactly once. Full enforced enrollment coverage remains open. |
| Account permissions | Owner controls exercise Telegram unlinking and deactivation. Actor authorization and explicit proxy handling have isolated checks. Go Bot and Mini App service authorization are not wired. |
| Throttling and alerts | Account and IP counters and an injectable Owner notification with persisted cooldown are implemented. An HTTP fixture verified one mock delivery to the Owner and suppression of a repeat alert. Fuller endpoint throttling coverage remains open. |
| Emergency recovery | A guarded Linux SSH operator command calls the offline reset helper. An end-to-end privileged SSH rehearsal remains pending. |

## UI direction

Keep the Python Admin shell CSS variables and theme selection in `app/admin_layout.py` and Mini App assets in `app/mini_app` as references. Preserve Burmese copy and Telegram launch contracts. Port the shell and components to server HTML plus small TypeScript modules when the Go application has feature-backed routes. No framework or UI replacement is needed for the compatibility work.

## Cutover and measurement boundaries

Use an explicit session cutover: pause authentication writes, revoke existing web sessions through a reviewed migration, require fresh sign-in with the same password and factor, then allow the Go application to be the sole writer. Do not run both services as independent writers. The prototype does not execute this cutover.

The SQLite benchmark uses a warmed primary-key wallet query on the same synthetic schema. The benchmark harness and concurrency must also match for a cross-language service comparison. Two Windows Go runs measured 628–1,066 µs/read with the direct query and 887–1,022 µs/read with a reused prepared statement. Python reported 437 µs/read in a separate serial timing harness. These runs do not establish a consistent preparation benefit or relative service performance. Complete HTTP latency, identical concurrency and connection settings, and WAL and busy-timeout behavior under contention still need measuring on constrained Linux.

The prototype uses pure-Go modernc for CGO-free builds. A CGO driver such as mattn/go-sqlite3 provides a native SQLite comparison but requires a compatible C compiler and a target toolchain for cross-builds. Final selection also needs transaction and lock behavior, resident memory, binary size, and security update review. No measured CGO comparison was available here.

Legacy Fernet authenticates a complete token. The current decoder bounds ciphertext and holds decrypted ZIP bytes in memory. ZIP checksum reads are bounded and streamed. A future version can use independently authenticated chunks with unique nonces, sequence indexes, and a manifest authenticated by the same archive key. The reader should explicitly dispatch by version and continue accepting legacy Fernet archives. The small Windows restore rehearsal sampled a whole-process peak working set of 15,163,392 bytes using `PeakWorkingSet64` on a dedicated `go test -c` binary running only `TestGoRestoreActivationAndRollback`. The test binary was 15,154,688 bytes. Per-stage peaks, large archives, and production binary size remain unmeasured.

Proceed with the remaining Phase B security contracts, API enforcement and migration rehearsal before Phase C or any financial write path.

## Local results

The actual Python services created and restored an encrypted archive on a disposable SQLite pair. In Go, both a returned error before commit and actual child-process termination between database writes preserved the target balance of 123 MMK. A successful retry created a verified encrypted pre-restore archive with the 123 MMK balance, then restored the backup's 6,000 MMK balance and ledger amount and the VPN key's inbound mapping. The compatible guard is used by both runtimes. Linux cross-process verification remains pending.

The fixture-backed Go suite and `go vet ./...` passed on Windows. Python `unittest discover -s tests -p test_security.py` passed all 17 tests. Windows `go test -race` could not build because the C compiler `gcc` was missing. Docker was unavailable, WSL could not launch, and a Linux cross-build could not download two uncached dependencies because `proxy.golang.org` did not resolve. Git Bash was blocked by Windows named-object permissions. The Linux script and the 1-vCPU/1-GB rehearsal remain pending.

On Windows, the same restored fixture and warmed primary-key wallet query measured 338.18 µs/read using Python sqlite3 (median of five 1,000-read runs) and 789.31 µs/read using Go modernc SQLite (single Go CPU, 400 bytes allocated per operation). Driver behavior and timing harness differ. These local numbers do not establish comparative service performance. Windows race detection needs a C toolchain and was not run. Linux resource limits and backup peak-memory tests remain open.
