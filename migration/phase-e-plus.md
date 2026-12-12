# Phase E+ Progress

## E+01 — Server Groups Only

### Starting verification — 2026-12-11

- **Branch:** `redesign/go-core-v2`.
- **Expected Phase E checkpoint:** `e18c54016d4caaa8a55f16cc6722b5945fd7754a`; current `HEAD` matches exactly.
- **Working tree:** clean before E+01 changes.
- **Database:** shared shop SQLite schema is versioned through version 10; panel records are in the existing `panels` table and management credentials remain in the existing panel integration tables. No group/location schema exists yet.
- **Backup registry:** `migration/go-prototype/schema_registry.go` currently registers shop schemas through version 10; staged archive migration is explicitly version-dispatched in `advanceStagedPair`.
- **Existing authorization/audit patterns:** panel routes require an active session, the `panels` permission, exact Origin and CSRF validation on writes, and write actor/action rows to `panel_change_audit`. Panel JSON summaries omit credentials.
- **Safety constraint:** existing panels remain unassigned until an administrator explicitly assigns them. Group pause is metadata only and must not toggle panel/key state or redirect customers.

### Completed tasks

- Baseline inspection above.
- Added the additive v11 DDL, SG/US insert-if-missing defaults, and explicit legacy-panel non-assignment behavior.
- Wired app startup to apply v11 and wired version-aware archive forward migration to the new version.
- Added authenticated Server Groups CRUD/status/delete and panel assignment/reassignment/unassignment APIs with the existing `panels` permission, active-session, exact Origin/CSRF checks, credential-free panel summaries, and transactional audit entries.
- Added focused migration/API tests. Go formatting and compilation passed after correcting the `schemaReader` interface use.
- Registered the exact v11 schema fingerprint and explicit current-Python-lineage fingerprints; unknown schema hashes still fail closed.
- Extended staged/version-aware restore migration to advance schema v11 and strengthened archive tests to assert exact v11 schema identity plus preserved wallet, ledger, and provisioning state.

### Current substep

- E+01 implementation and local test completion gate passed. Schema v11 fingerprint for historical Phase B and current Python synthetic fixtures is `dfbdd820abf70cf9bc37ee8515b985a16e2daa54aa0ccbab5b5e333644a050be`.
- Local checkpoint created on `redesign/go-core-v2`: `a58a633f1c3d87fe2874bfc2921758080cd2c652` (`Implement E+01 server groups`). Working tree was clean after the commit.

### Modified files

- `migration/phase-e-plus.md`
- `migration/go-prototype/server_groups.go`
- `migration/go-prototype/schema_registry.go`
- `migration/go-prototype/application.go`
- `migration/go-prototype/server_groups_http.go`
- `migration/go-prototype/server_groups_test.go`
- `migration/go-prototype/monitoring_migrations_test.go`
- `migration/go-prototype/schema_registry_test.go`

### Test results

- Baseline inspection commands: Git branch/HEAD/status, source search for migrations and panel routes, and review of schema registry, panel store/read routes, and application startup. Branch and checkpoint verified; worktree clean.
- The project fixture script needed a temporary, non-repository adjustment to match the current 12-column `panel_monitoring` schema; it produced an isolated synthetic pair outside the repo.
- Focused `go test -run 'TestServerGroup' -count=1 -v` PASS against current and historical synthetic fixtures. Covers additive/repeatable migration, registry/archive validation, existing financial/key history preservation, defaults/customization, CRUD, duplicate IDs, country validation, sessions/CSRF, Owner/Admin permissions, audit identity, assignment/reassignment/unassignment, multiple panels per group, delete protection, paused-group safety, and credential-free responses.
- `TestPanelMonitoringMigrationRegistersV7` PASS with the explicit current-lineage v6 fingerprint alias.
- Historical focused `go test -run 'TestServerGroup|TestVersionAwareArchives|TestPanelMonitoringMigrationRegistersV7' -count=1 -v` PASS. The version-aware restore test exercises Python, Phase B, Phase C, Phase D, Phase E, and E+01 archives; every restore converges to exact schema v11, and wallet/ledger/provisioning assertions pass.
- Full `go test ./... -count=1 -timeout=300s` PASS using the isolated historical synthetic fixture (`ok telegramshop.bot/migration/prototype 152.790s`). No restore safety assertion was skipped or weakened.
- `go vet ./...` PASS.
- `gofmt -d` on all changed Go files PASS (no formatting diff).
- `git diff --check` PASS.

### Blockers / release limitations

- Full tests passed in this Windows environment, but Linux restore/recovery, race detection, power-loss durability, performance, and live Telegram/3X-UI checks remain mandatory release gates.
- Prior Windows hard-link/restore-interruption limitations were not used to weaken assertions; Linux release verification remains required.

### Exact next action

- E+01 is complete. Await explicit Owner approval before beginning E+02. Do not push, merge, deploy, or publish.

## E+02 — Capacity Limits and Durable Reservations

### Starting verification — 2026-12-12

- **Branch/checkpoint:** `redesign/go-core-v2`, `602f0e767e646bf20b74fbc307d6c82733b843e4`.
- **Working tree:** clean before E+02.
- **Existing data source:** `/panel/api/inbounds/list` includes `settings.clients` and per-client `clientStats`; the parser already retains every config client including disabled/expired ones. Capacity will count configuration entries and must ignore `online_clients` for usage.
- **Allocation paths:** customer checkout creates a durable `go_provisioning_operations` record; Admin manual issuance uses the same provisioning service; redeem issuance uses `go_free_key_operations`. Reservations will use those stable operation IDs.
- **E+02 implementation started:** additive v12 schema, strict backup fingerprint, capacity snapshot/reservation primitives, and protected API are being added. Existing settings are preserved by insert-if-missing defaults. No production DB or real panel is used.

### Current substep

- v12 migration and schema fingerprint are registered (`11eadfc08083e877f8687a2e5f4daf4c3899522c875ad01c2d30288870bd95f1`). Capacity parser, API, concurrency-safe reservations, checkout/manual/redeem integration, and lifecycle state transitions are implemented.
- Focused `TestCapacity|TestCheckoutAndReconciliation|TestFinanceRoutes|TestManualIssueFreeAndWalletCharge|TestRedeemBatchClaimIsAtomicRestartSafeAndOneUse|TestVersionAwareArchives` PASS on historical synthetic fixtures (106.938s) before the final legacy-targetless provisioning safeguard was added. Rerun affected tests after that last integration change.

### Modified files (E+02 in progress)

- `migration/phase-e-plus.md`
- `migration/go-prototype/capacity.go`
- `migration/go-prototype/panel_models.go`
- `migration/go-prototype/schema_registry.go`
- `migration/go-prototype/application.go`
- `migration/go-prototype/finance.go`
- `migration/go-prototype/telegram_handlers.go`
- Test composite literals updated for the new optional capacity service field.
- `migration/go-prototype/capacity_http.go`
- `migration/go-prototype/capacity_test.go`
- `migration/go-prototype/finance_http_test.go`
- `migration/go-prototype/manual_issue_test.go`
- `migration/go-prototype/schema_registry_test.go`

### Test results

- `TestCapacityMigrationV12IsAdditiveAndIdempotent` PASS (historical synthetic fixture): schema v12 hash, defaults 85/8, repeat migration preserving edited defaults.
- Interim focused suite found and corrected test issues in confirmed-client identity setup and unauthenticated helper invocation; rerunning remaining focused tests now.

### Blockers / release limitations

- Direct 3X-UI changes can race an application-side snapshot and reservation. Local reservations prevent races among HCM-managed allocations, but cannot serialize independent panel administrators. The API must report this limitation and fail closed on stale or incomplete data.
- Linux restore/recovery, race detection, power-loss durability, performance, and live Telegram/3X-UI checks remain mandatory release gates.

### Exact next action

- Rerun focused tests after the targetless/legacy provisioning safeguard, then run full Go tests, vet, formatting, and diff checks. Review the complete diff and create the local E+02 checkpoint only if the implementation and focused gates pass. Do not proceed to E+03.

### E+02 completion update — 2026-12-12

- **Implementation:** v12 additive schema and backup registry; default limits 85 clients per panel and 8 per inbound; custom panel/inbound limits; stale/unavailable snapshots fail closed; actual configured-client counting includes offline, disabled, expired, direct 3X-UI, and shop clients. Active pending/uncertain reservations are included without double counting once the remote identity is visible. Lowered limits preserve existing clients and surface over-capacity.
- **Allocation integration:** checkout reserves inside the same SQLite transaction as the wallet/order hold; manual issue and redeem reserve transactionally; targetless legacy orders now perform a safe panel/inbound preflight and reserve before remote create. Verified success confirms, verified failure releases, and unknown/interrupted outcomes remain held for reconciliation. Stable operation IDs preserve idempotency. No timeout releases unknown reservations.
- **Management APIs:** active panel-authorized Owner/Admin session, exact Origin and CSRF required for writes; capacity settings and snapshots are exposed without panel credentials; changes are audited. API explicitly reports that external direct panel changes can race app synchronization.
- **Modified files:** `migration/go-prototype/application.go`, `capacity.go`, `capacity_http.go`, `capacity_test.go`, `finance.go`, `finance_http.go`, `finance_http_test.go`, `finance_test.go`, `free_keys.go`, `manual_issue.go`, `manual_issue_test.go`, `panel_models.go`, `provisioning.go`, `provisioning_test.go`, `renewal_finance_test.go`, `schema_registry.go`, `schema_registry_test.go`, `telegram_bot_test.go`, `telegram_handlers.go`, `xui_provision_test.go`, `xui_renewal_test.go`, and this progress document.
- **Focused regression:** PASS — `go test -run 'TestCapacity|TestLegacyTargetlessOrderReservesBeforeRemoteProvisioning|TestCheckoutAndReconciliation|TestFinanceRoutes|TestManualIssueFreeAndWalletCharge|TestRedeemBatchClaimIsAtomicRestartSafeAndOneUse' -count=1 -timeout=300s` using an isolated synthetic historical fixture. Covers default/custom settings, all-client counts, concurrency, duplicate operations, confirmed/released/uncertain reservations, restart recovery, fail-closed stale data, API permissions/CSRF/audit, and checkout/manual/redeem paths.
- **Targetless provisioning regression:** PASS as part of the focused suite; the mock confirms the durable reservation is present before remote create and confirmed after verified success.
- **`go vet ./...`:** PASS.
- **`gofmt -d` on changed Go files:** PASS (no output).
- **`git diff --check`:** PASS.
- **Full `go test ./... -count=1 -timeout=600s`:** FAIL due Windows environment limitations in pre-existing restore tests. `TestGoRestoreActivationAndRollback` did not reach the interruption point; restore/recovery tests and `TestVersionAwareArchives` fail creating required hard links (`Access is denied`). `TestPhaseB` also reported synthetic rate-limit DB open failure (`out of memory (14)`) during the full run. The monitoring outbox test that timed out in the first run passed in isolation (1.860s). Focused E+02 tests pass; no restore safety assertions were skipped or changed.
- **Archive compatibility:** v12 fingerprint is registered and migration-level assertions are in place, but the end-to-end historical archive test is NOT VERIFIED on this Windows sandbox because the test cannot create the required hard link. Must rerun on Linux.

### Remaining release gates and limitations

- Linux restore/recovery and historical archive compatibility; Linux race detection; power-loss durability; capacity performance benchmarks; live Telegram/3X-UI interoperability remain mandatory release gates.
- Strict enforcement cannot serialize HCM reservations against independent administrators creating clients directly in 3X-UI; a change after snapshot can race an allocation. HCM fails closed on stale, incomplete, unavailable, or ambiguous snapshots but cannot control external writers.
- E+02 implementation and focused-test completion gate passed. A local checkpoint is ready after staged-diff review; no E+03 work is authorized.

### Exact resume point

- If continuing before checkpoint: inspect staged diff and ensure only the E+02 files above are staged; run `git diff --cached --check`; commit locally as `Implement E+02 capacity reservations`; verify commit hash and clean status. Do not push or proceed to E+03.

## E+02 stabilization

- Starting checkpoint: d1c19068ea2f02e453ae8e7cdbacc7e24bd832d0 on redesign/go-core-v2, initially clean.
- Fixed a released-reservation retry that returned nil before taking a new hold. Added a retry assertion to the confirmed/released reservation test. Modified capacity.go and capacity_test.go.
- TestPhaseB constructed an unescaped SQLite URI from the temporary path. The sandbox path contains a literal #, which URI parsing treats as a fragment delimiter. Changed phaseb_test.go to reuse sqliteURI. SQLite error 14 is CANTOPEN; the text is not evidence of memory exhaustion.
- Prior sandbox restore tests had hard-link Access is denied errors. Running unchanged restore assertions outside that sandbox distinguishes the sandbox from the Windows filesystem. No restore guarantees or assertions were removed.
- PASS: go vet ./...
- PASS: go test -run 'TestCapacityConcurrentReservations|TestMonitoringAlertCooldownRecoveryAndOutboxRetry' -count=5 -timeout=10m. The earlier outbox timeout was a suite-wide deadline and has not reproduced independently.
- WSL discovery failed with 'The file cannot be accessed by the system.' Local race testing has no gcc/clang on PATH and did not reach test execution. On disposable Linux with Python fixture prerequisites and gcc, run bash verify-linux.sh from migration/go-prototype. With the same synthetic fixtures exported, also run go test ./... -count=1 -timeout=15m and go test -run 'TestVersionAwareArchives|TestJournaledRestoreRecovery|TestGoRestoreActivationAndRollback' -count=1.
- A direct 3X-UI client creation after the read can race the local transaction. SQLite only serializes HCM writers. Strict global capacity enforcement is unproven.
- Resume point: collect focused archive and full suite results, review the staged diff and commit only verified stabilization changes. Keep Linux, power-loss, performance, and live interoperability gates open. E+03 requires separate approval.

- Windows outside the sandbox: baseline full suite PASS (226.790s), including the restore tests that previously failed on hard links. This isolates the failure to the sandbox path or policy, not a general inability of Windows to create hard links.
- Windows outside the sandbox after the fixes: PASS (128.679s), go test -run 'TestCapacity|TestLegacyTargetless|TestCheckoutAndReconciliation|TestManualIssue|TestRedeem|TestVersionAwareArchives|TestPhaseB|TestGoRestoreActivationAndRollback' -count=1 -timeout=12m.
- Historical archive coverage confirms exact v12 schema, wallet/ledger consistency, and reserved provisioning operation counts. The archive fixture does not independently assert round-trip values for custom group/capacity settings and capacity reservations. Add those assertions before declaring complete archive preservation.
- Capacity review follow-up: a newer snapshot can move a confirmed hold to observed before a concurrent allocation consumes an older snapshot that lacks the client. Add a deterministic interleaving regression and reconcile snapshot ordering before treating local concurrency as fully verified.

- Final Windows full suite outside sandbox: PASS (254.578s), go test ./... -count=1 -timeout=15m.
- Next action after stabilization checkpoint: reproduce the overlapping-snapshot capacity issue with a deterministic test, then verify customized v12 archive contents and run the Linux gates. E+02 is not ready for E+03.

## E+02 final stabilization

- Starting checkpoint: 545416a3e5782c7421e34543fbe06ecc2194fc0e on redesign/go-core-v2, initially clean.
- Reproduced before the fix: TestCapacityObsoleteSnapshotAfterObservation failed with "obsolete snapshot must fail closed, got <nil>". The test orders transactions deterministically: old snapshot, confirmed hold, newer observation, delayed old allocation.
- Reused the durable per-panel sync timestamp as a watermark. The view rejects older samples before publishing or recording observations. Allocation checks that watermark in the same SQLite write transaction as reservation insertion. Existing operations keep their idempotent result. The panel client returns rows with their timestamp under the same lock. Remote network reads stay outside database writes.
- Extended the version-aware encrypted restore test to check custom group metadata and assignment, panel and inbound overrides, reserved/observed/uncertain holds, operation IDs, and historical account, ledger, key and renewal records.
- Files: capacity.go, capacity_test.go, xui_client.go, schema_registry_test.go, and this log.
- PASS: go test -run 'TestCapacity|TestLegacyTargetless' -count=1 -timeout=8m (42.908s).
- Direct 3X-UI writers can still create clients between the snapshot and allocation. The database serializes HCM transactions only; strict global enforcement is not guaranteed.
- Resume point: collect final full suite, archive, repeated concurrency, vet, formatting and diff results. Commit only after verification. Linux race, restore, power-loss, performance and live interoperability remain release gates.

- PASS: go test -run '^TestVersionAwareArchives$' -count=1 -timeout=8m (64.306s), including all new preservation assertions.
- PASS: go test -run 'TestCapacityObsoleteSnapshotAfterObservation|TestCapacityConcurrentReservations' -count=5 -timeout=10m (71.054s), go vet ./..., gofmt -d on all changed Go files, and git diff --check.
- Race detection NOT VERIFIED. With CGO_ENABLED=1, the Windows command exited at setup with "cannot find package", gcc/clang were absent from PATH, and WSL discovery failed with "The file cannot be accessed by the system." On disposable Linux with the Python fixture dependencies and gcc, run bash verify-linux.sh from migration/go-prototype.
- Resume point: collect the final full suite result from session 21580, then review and commit this stabilization diff if it passes.

- PASS: go test ./... -count=1 -timeout=15m (226.982s) on Windows outside the sandbox using the isolated synthetic historical fixture.
- Implementation and local verification complete. Next action: run the Linux release gates and obtain explicit Owner approval before starting E+03.
