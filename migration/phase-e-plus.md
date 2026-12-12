# Phase E+ Progress

## Current Owner-approved scope — E+05 (2026-12-12)

The Owner has permanently removed automatic key deletion from the project requirements. This decision supersedes the historical automatic-cleanup blocker recorded below; it is a scope revision, not a safety bypass. E+05 acceptance is limited to expired-key detection, retention tracking, expiry reminders, read-only remote status validation, administrator manual review, renewal and capacity interlocks, and audit history. No API, UI contract, restored setting, or runtime startup may enable a remote deletion operation.

The v16/v17 schema, historical review events, and old cleanup-operation rows remain intact for database and encrypted-archive compatibility. Existing shared protections remain: incomplete or uncertain remote outcomes do not release capacity, and renewal is blocked while a legacy operation is in a processing, retry, uncertain, review, or historical-deleted state. A historical database state is not proof of current remote deletion.

### Revised Phase F contract

All endpoints below use the active Admin Web session and `panels` permission. Writes also require exact Origin, CSRF, Owner role, and recent security verification where the existing handler requires it. Customer Mini App authentication is not accepted. Responses are no-store and must not include UUIDs, emails, subscription links, panel credentials, or other VPN secrets.

- `GET /api/key-retention/settings` returns `retention_days` (1–3650), `expiry_lead_days` (up to 16 unique offsets, 0–3650), `potentially_affected_keys`, and `revision`.
- `POST /api/key-retention/settings` accepts `retention_days` and `expiry_lead_days` as form fields (the array is JSON text), plus `csrf`. Lowering retention additionally requires `confirm=true`, `expected_affected_keys`, and `expected_revision`; stale confirmation returns 409. Successful writes are audited. No enable/disable deletion control, cleanup lead schedule, deletion notification toggle, automatic availability flag, or panel deletion mode is exposed.
- `GET /api/key-retention/preview/{kind}/{id}` accepts `kind=order|free` and a positive managed key ID. It is read-only and returns ownership-safe local identifiers, renewal/review status, panel connectivity, freshness, verified expiry when available, expired duration, retention deadline, and blocking reasons. Missing key returns 404; unavailable or stale evidence is unknown, never eligible for any destructive action.
- `GET /api/key-retention/history?offset=0` returns at most 50 redacted retention/review records. Historical states `deleted` and `confirmed_deletion` are surfaced as `historical_unverified`, never as current remote facts. Ambiguous legacy states are surfaced as `manual_review_required`.
- `POST /api/key-retention/review/{kind}/{id}` records only `pending_review`, `reviewed`, `deferred`, `rejected`, `awaiting_remote_status`, or `manual_intervention`. Require `expected_state`, `expected_revision`, `confirm=true`, CSRF, appropriate current permissions and recent verification. The internal legacy DB state `awaiting_external_verification` is mapped to `awaiting_remote_status`. `confirmed_deletion` and any remote delete action are rejected/unavailable. Review is advisory and cannot release capacity or override renewal interlocks.
- Common errors: 401 unauthenticated; 403 authorization, Origin, or CSRF failure; 400 malformed input; 404 unmanaged/missing key; 409 stale confirmation or conflicting state; 503 unavailable storage/panel evidence. The former `/api/key-cleanup/*` and `/api/panels/{id}/cleanup-policy` routes are not mounted.

### Revised E+05 acceptance criteria

- Preserve all historical DB schemas, rows, and encrypted archive migrations without deriving remote state from archived data.
- Show detection and retention information only when supported by verified local ownership and fresh remote observation; otherwise show unavailable/manual review.
- Require fresh expiry/renewal/policy validation before sending managed expiry reminders, including after restore; obsolete queued notices are retired or deferred.
- Preserve renewal/capacity interlocks and audit history for uncertain legacy records.
- Keep remote deletion code unreachable from application runtime and provide no deletion controls in future UI contracts. E+05 no longer requires or promises automatic deletion, deletion reconciliation, or capacity reclamation by deletion.
- Preserve mandatory independent audit, Linux restore, race detection, power-loss durability, performance, and live interoperability gates.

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

## E+03 automatic allocation and overflow

- Verified a clean redesign/go-core-v2 tree at 6296751d993d4bb4238cb22b33263b7daa73cb3c.
- Started the internal allocation primitive in allocation.go. It uses group membership and active status, eligible inbound snapshots, stable ID ordering, and the E+02 transactional capacity guard. It reruns local eligibility in the write transaction and performs network reads outside it. No production callers are wired yet.
- Resume point: add the registered additive priority and allocation-history migration; order candidates by configured priority then stable ID. Separate candidate reservation errors from caller errors and resolve existing reservations before candidate selection so retries retain the original target. Add deterministic synthetic tests before wiring checkout, manual/free issuance, and redeem. Then add the protected APIs and run the full E+03 verification matrix. Do not checkpoint this partial work.

### E+03 allocator review and retry guard

- Verified HEAD 6296751d993d4bb4238cb22b33263b7daa73cb3c and preserved the existing untracked allocation.go and progress edits.
- allocation.go now detects an existing durable operation before reading candidates and checks again inside the reservation transaction. Every hold state protects the original target, including released holds. Callers must resolve the existing operation through their own recovery path. Claim errors stop selection and roll back the hold even if the caller returns a capacity error.
- Added allocation_test.go for stable inbound order, same-panel overflow, confirmed full, duplicate operation rejection, and transactional rollback after claim failure. PASS: go test -run '^TestAllocateInGroupOverflowAndReplay$' -count=3 (15.045s).
- Next action: add the registered v13 priority/history schema and wire configured priority ordering. Then integrate caller-specific replay and recovery with checkout/manual/free/redeem, add the protected APIs and remaining regression/restore tests, and run full verification. No production caller is wired yet and no checkpoint is warranted.

### E+03 priority schema and ordering

- Added allocation_schema.go with v13 panel and inbound priority tables. Lower number wins, missing values default to 1000, numeric IDs break ties. Registered fingerprint f8eac5ca67b522f9646a7b41ddfbd287c0ccf10ac3b54c4ae3d3a71063b0d6f1 and wired startup and staged restore. No production records were accessed.
- Modified allocation.go, allocation_test.go, application.go and schema_registry.go. PASS: go test -run '^TestAllocateInGroupOverflowAndReplay$' -count=3 (10.001s), including repeated migration preserving an inbound override.
- Added a cross-panel priority, overflow and group isolation regression. Next: collect its result, extend encrypted archive assertions to cover v13 overrides, then integrate checkout with local wallet/order writes in the allocator transaction. Manual/free/redeem, allocation history, protected priority APIs, recovery tests and full verification remain pending.

- PASS: go test -run '^TestAllocateInGroup' -count=3 (13.837s). Custom panel ordering, same-group cross-panel overflow, and no cross-group reads verified.
- PASS: go test -run '^TestVersionAwareArchives$' -count=1 -timeout=8m (20.355s). Historical archives advance to exact v13 with empty priority overrides; encrypted v13 archive retains custom panel and inbound priorities and the existing preservation assertions. Updated schema_registry_test.go.
- Checkout resume point: provisioning.go checkoutWithTarget currently generates identity inside the wallet/order transaction. Extract the shared order-write path so grouped checkout can generate a stable identity before candidate selection and pass its writes as the allocator claim. Record selected group durably for token replay; on errAllocationExists resolve the existing checkout and verify its request parameters. Keep legacy target checkout and renewal behavior intact. Group selection UI/adapters and checkout integration have not been modified.

### E+03 grouped checkout backend

- Extracted writeCheckoutOrder from the legacy checkout transaction and reused it for grouped checkout. The allocator writes the durable capacity hold, allocation decision, wallet/ledger action, order, and provisioning operation in one transaction. The replay query verifies customer, plan, quoted price, and originally selected group.
- Added allocation_decisions to unreleased v13, replacing the interim development fingerprint with 49185af3a69241317eb36429a0cf9f4a5e9d769d6f73608b7d45abe5b8125b75. It stores operation/group/panel/inbound and time; group reassignment cannot change an old operation's group binding.
- Added authenticated GET /api/customer/server-groups and group_id support for POST /api/customer/checkout. Existing explicit-target checkout is preserved. The customer-facing Telegram and Mini App selection controls are not wired yet.
- Changed allocation.go, allocation_schema.go, allocation_test.go, customer_finance_http.go, provisioning.go, schema_registry.go and this log.
- PASS: go test -run 'TestAllocateInGroup|TestCheckoutAndReconciliation|TestVersionAwareArchives' -count=1 -timeout=8m (24.050s); go test -run 'TestCheckoutGroupReservesOnce' -count=3 -timeout=5m (7.053s); go vet ./... and formatting/diff checks.
- Next: finish Mini App/Telegram group selection and add protected grouped checkout route tests, then refactor manual issue and redeem claims into the allocator transaction. Add management permissions, priorities, preview, summaries and history routes; extend archive assertions for allocation_decisions; complete concurrency/restart/failure verification. No local checkpoint until E+03 is complete.

- Full suite launched: go test ./... -count=1 -timeout=15m, authorized Windows synthetic fixture run, session 25837. Collect its exit result before rerunning. Final gofmt -d on all changed Go files produced no output, and git diff --check passed.

### E+03 Telegram customer selection

- Retrieved session 25837 before edits: full synthetic Windows Go suite PASS (116.950s), go test ./... -count=1 -timeout=15m.
- telegram_handlers.go now shows active group choices when capacity is wired, redirects old explicit-target buttons to group selection, and uses the Telegram chat and prompt message ID for idempotency across repeated taps. It reads the reserved target from the durable provisioning operation for admin notification. telegram_migrations.go supplies Burmese prompt defaults.
- No customer Mini App frontend calling the Go route was found in the Go module. The authenticated group-list and group_id checkout API from the preceding substep remains available.
- Next: collect focused session 8065 (go test -run 'TestTelegram|TestCheckoutGroupReservesOnce|TestAllocateInGroup' -count=1 -timeout=8m), add direct mocked group callback coverage, then wire manual/free/redeem issuance into the allocator, add protected management endpoints and finish verification.
- Session 8065 PASS (17.650s). Next action is the direct mocked Telegram group callback regression, then manual issuance. Final gofmt -d and git diff --check passed for the Telegram edits.

### E+03 callback coverage and grouped manual issuance

- Telegram callback test added in telegram_bot_test.go. First run exposed a missing injected clock in the mock bot fixture; fixed the fixture without changing assertions. PASS three times for legacy target button redirect, inactive group, unavailable capacity, and duplicate clicks sharing one debit and hold.
- manual_issue.go accepts a group-bound draft. The existing permission and verification checks run before its transactional writes. Allocation supplies the target and identity to the existing order, user creation, wallet and audit logic. A replay loads the persisted target from the provisioning operation; it does not select another panel. manual_issue_http.go accepts group_id in place of panel_id/inbound_id on the protected preview endpoint. Existing explicit-target drafts are supported.
- allocation_test.go verifies free issuance for an unknown Telegram ID, wallet-charged issuance, unauthorized actor rejection, and duplicate confirmation returning the same order and target. This verifies local reservation, not live provisioning.
- PASS: go test -run '^TestManualIssueGroupReservesFreeAndPaid$|^TestTelegramCheckoutGroupCallbacks$|^TestFinanceRoutes' -count=3 -timeout=8m (19.060s). The earlier full suite predates these changes and is not final verification.
- Phase F frontend contract: authenticated GET /api/customer/server-groups returns id, name, country_code; POST /api/customer/checkout accepts group_id with plan_id, price_mmk, and idempotency_key. Keep the key stable across retries and omit panel_id and inbound_id for grouped checkout. Group routes still need dedicated authenticated response-contract tests.
- Exact next action: integrate the redeem/free-key claim transaction with allocateInGroup, preserving in-progress and uncertain targets before checking fresh capacity. Add the Admin Telegram manual group selector, protected management API, authenticated customer API tests, current-schema allocation decision archive assertions, and final full verification. Do not checkpoint yet.

### E+03 Admin Telegram group selection

- telegram_handlers.go now lists active groups for manual key issuance when capacity is configured. Group selection rechecks the Admin keys permission, flow nonce, and active group before saving a group-bound draft. The existing explicit confirmation invokes the audited allocator and provision flow. Legacy explicit target callbacks remain supported.
- Added editable Burmese group prompt and confirmation defaults in telegram_migrations.go, with required confirmation placeholders. The group confirmation includes recipient, terms and exact charge. Free and paid reservations retain the existing manual issue logic.
- PASS: go test -run 'TestManualIssueGroup|TestTelegramAdminWalletAndManualIssue|TestTelegramCheckoutGroup' -count=1 -timeout=5m (9.737s). This exercises grouped reservation and existing Telegram flows, but not the new Admin group callback directly.
- Next action: add a mock Admin group callback test. For redeem, persist explicit group binding on newly issued redeem batches while retaining legacy target rows; extract the existing claim as a callback and invoke it inside allocateInGroup. For existing operations, load their persisted target before capacity reads; retry confirmed failures only on that target and reconcile uncertain outcomes. Then add the protected management APIs, Mini App contract tests, archive/recovery assertions and final full verification. No checkpoint yet.

### E+03 Admin callback verification and allocation management routes

- Added TestTelegramAdminGroupIssueCallbacks in telegram_bot_test.go with synthetic SQLite, mocked Telegram HTTP and simulated uncertain provisioning. Verified permission denial, paused groups, linked-ID revocation between preview and confirm, capacity loss after preview, editable Burmese confirmation text, free and paid wallet effects, and repeated confirmation preserving the uncertain operation and its target. Initial mock attempted to null the Owner Telegram ID and correctly hit the schema CHECK; adjusted the fixture to relink to another synthetic ID. PASS three times (6.789s).
- Added allocation_http.go and registered routes under the existing panels permission/session/Origin/CSRF middleware in capacity_http.go. POST panel and inbound allocation-priority routes validate priority and write a capacity audit entry atomically. GET /api/allocation/decisions returns the latest 100 group/panel/inbound decisions and timestamps without operation IDs or credentials.
- PASS: go vet ./...; gofmt on changed Go files; git diff --check; go test -run 'TestCapacityManagement|TestTelegramAdminGroupIssueCallbacks' -count=1 -timeout=5m (5.961s). Existing capacity permission tests still pass; dedicated assertions for the new management routes remain pending.
- Resume: wire group-bound redeem/free keys as previously described, then build read-only summaries/preview without calling the writing snapshot helper. Add dedicated protected priority/history and Mini App contracts, current archive decision assertions, recovery/concurrency and final suite. No new checkpoint.

### E+03 group-bound redeem and free keys

- free_keys.go creates grouped free-key/redeem batches with explicit durable group bindings. A new grouped redemption claims the existing one-use code, writes the provisioning operation and event, and reserves capacity under one transaction. Failed allocation leaves the code usable. Existing operations get their persisted target before any capacity read; confirmed failures use that target, and uncertain operations retain existing reconciliation. Final delivery records the originally allocated panel/inbound on the free key. Legacy explicit-target codes retain their path.
- telegram_handlers.go and free_keys.go expose active groups for new Admin Telegram redeem batches with confirmation. Added the free_key_allocation_groups table to unreleased v13 and registered fingerprint d60041f7127b4ff9f372db9eef293dd9717c95a1ad43971e360d03997cdfd4c1 in schema_registry.go.
- PASS: go test -run 'TestRedeemBatch|TestAllocateInGroup|TestVersionAwareArchives' -count=1 -timeout=8m (27.927s). PASS: go test -run '^TestGroupedRedeemCapacityAndReplay$' -count=3 -timeout=5m (7.223s). Synthetic test verifies no code consumption when unavailable and one remote create on duplicate redemption after capacity returns.
- Next: implement side-effect-free group summary and preview using read-only reservation accounting and the same candidate ordering; add focused management and Mini App contracts, explicit allocation history and group-bound free-key archive assertions, grouped concurrency/restart/uncertain recovery, and final full verification. Direct mock coverage of the new redeem batch callbacks remains pending. Do not checkpoint yet.

### E+03 group capacity, preview, and API/restore contracts

- allocation_summary.go and allocation_http.go expose protected GET /api/server-groups/{group}/allocation-capacity and GET /api/server-groups/{group}/allocation/preview. Reuse the actual allocator's panel/inbound ordering. Summary includes configured panel and eligible inbound limits, effective capacity, fresh client/hold counts, and available/full/paused/temporarily_unavailable states. For partial panel outages, remaining counts cover fresh panels only and fresh=false marks incomplete coverage.
- capacity.go shares the existing snapshot accounting with a non-recording mode; preview does not publish the sync watermark or transition confirmed reservations. Tests verify priority selection, observed-client deduplication, no durable changes, and rejection of stale and paused capacity.
- capacity_test.go checks owner access, denied panel permission, missing session, invalid Origin/CSRF, invalid priorities, audited writes, protected summary/preview/history and response redaction. finance_http_test.go verifies authenticated Mini App group listing, stale/missing initData rejection, paused group refusal, mixed target rejection, scoped customer order reads and checkout replay with one debit.
- schema_registry_test.go verifies encrypted restoration of allocation decisions, redeem group binding and unused count in addition to existing priorities, reservations, wallet, provisioning and renewal assertions.
- PASS: focused capacity/allocator/grouped redeem (29.890s), TestAllocationPreviewReadOnly three times (9.197s), capacity management/preview (7.551s), TestVersionAwareArchives (23.911s), and TestFinanceRoutes (6.481s).
- Next action: collect full and repeated test outputs. Add explicit concurrent mixed-flow and grouped uncertain/restart tests, and targeted management assertions that existing target rows and keys are unchanged by priority writes. No checkpoint before those gates.
- Verification session 56417 runs vet, full Go suite, then repeated capacity/allocator/redeem regression tests; collect the session result before repeating.

### E+03 final stabilization

- Retrieved session 56417: full Go suite PASS (114.723s), repeated capacity/allocator/redeem regressions PASS (124.553s), both before this stabilization diff.
- allocation_test.go: barrier-synchronized grouped checkout, free manual, paid manual and redeem all compete for two slots on the same panel/inbound. At most two durable holds, exactly two winning decisions, correct charges and code use, and no duplicate redeem Create. PASS five times before the redeem state fix (34.408s); final run pending.
- Grouped checkout restart test verifies success, failure/refund and unknown outcomes against the original operation/client/group/panel/inbound, with one Create and one Reconcile. PASS three times (45.416s). Priority-change test verifies new target ordering, full-group rejection and unchanged issued key, existing allocation and renewal row. PASS three times (11.831s).
- Grouped redeem restart regression exposed an existing CAS mismatch: a freshly inserted operation was reserved in SQLite while its in-memory State was empty. free_keys.go now initializes State to reserved, letting the first claim transition once to working. free_keys_test.go verifies an interrupted grouped redeem keeps its one-use claim and reconciles the same target/identity without another Create.
- Independent direct 3X-UI writers can add clients after a remote snapshot and before a local reservation. HCM SQLite transactions serialize HCM operations only. Linux restore, race detection, power-loss, performance and live interoperability remain release gates.
- Resume: collect repeated final regression session 17196 and the final full suite; review staged source/test/docs only and checkpoint only if local acceptance passes.
- Final repeated regression session 17196 PASS (140.154s, count=5): mixed-flow concurrency, grouped checkout and redeem recovery, legacy redeem restart, and priority safety. Final full suite session 85295 still running.

- Final Windows synthetic full Go suite PASS (237.078s), go test ./... -count=1 -timeout=15m. This includes historical/current encrypted restore and existing renewal regressions. go vet ./..., gofmt -d on changed Go files, and staged/unstaged diff checks passed.
- Local E+03 acceptance complete. Next action: retain the release gates above and await explicit Owner approval before beginning E+04.

## E+04 allocation controls, drain and alerts

- Approved start on redesign/go-core-v2 at clean checkpoint 03229306b917c561416169390a46bd8bea470b1c.
- Added allocation_controls.go and v14 fingerprint 24027020faafb386dbfa90dc4aff06e8d5e06cbff62f54257b347dd3718017b2, wired startup and staged restore. Separate control tables default to active/accepting. Draining and maintenance panels and blocked inbounds are excluded from group candidate selection and preview. reserveCapacityTx also rechecks the controls inside the write transaction for new holds, including explicit-target allocation; existing matching non-released holds remain idempotent.
- Added audited panel mode and inbound accept_new POST routes in allocation_controls_http.go under existing panels permission, Origin and CSRF checks. Existing key and renewal rows are outside these writes.
- Files: allocation_controls.go, allocation_controls_http.go, allocation_controls_test.go, allocation.go, allocation_http.go, allocation_schema.go, application.go, capacity.go, schema_registry.go and schema_registry_test.go.
- PASS: go test -run '^TestAllocationControls' -count=3 -timeout=5m (15.288s); go test -run 'TestAllocationControls|TestCapacityManagement|TestCrossFlowGroupCapacityContention' -count=1 -timeout=8m (12.395s); go test -run '^TestVersionAwareArchives$' -count=1 -timeout=8m (27.225s). Archives through v13 converge to v14 and the v14 round trip retains mode and inbound controls.
- Resume point: add explicit status/read contracts and dedicated auth/audit/overflow/race regression tests for the new controls. Implement configured per-panel capacity warning and recovery state with durable episode/cooldown and the existing Owner-filtered notification outbox. Poll fresh remote capacity outside SQL and transactionally deduplicate events. Then run the final focused, full, format, vet and diff gates. Do not checkpoint partial E+04.

### E+04 durable capacity warning and recovery alerts

- Added capacity_alerts.go and v15 fingerprint d0ecb57d161c13d35058da1e88d5b48fc3e39d661dab82a829662bf7eabdeaeb. v14 remains registered. Startup and staged restore recognize v15. Added panel/inbound threshold and cooldown settings plus persisted per-scope state, observation timestamp and sequence.
- The worker polls enabled panels independently of host-monitor configuration and reads actual clients plus outstanding holds using the capacity service. Fresh monotonic samples drive warning/full/recovery. Defaults are panel 70 (clamped to effective limit), inbound seven of eight, and 900 seconds. Full/recovery transitions do not inherit warning cooldown. Editable Burmese templates are seeded only if missing.
- Owner notification rows use the existing retry outbox. Capacity delivery checks current sequence, event/state compatibility, freshness and a post-worker-start observation before sending; obsolete entries are retired. Polling/delivery errors do not block purchases or admin changes.
- Added audited POST /api/panels/{id}/capacity-alert-settings and POST /api/panels/{id}/inbounds/{inbound}/capacity-alert-settings in capacity_alerts_http.go. Forms accept warning_clients and cooldown_seconds; existing panels permission, Origin and CSRF checks apply. Warning is checked against the current configured limit in the write transaction.
- Modified capacity_alerts.go, capacity_alerts_test.go, capacity_alerts_http.go, allocation_controls.go, allocation_http.go, application.go, monitoring_worker.go, schema_registry.go, telegram_handlers.go and this log.
- PASS: go test -run 'TestCapacityAlertTransitions|TestMonitoringAlertCooldownRecoveryAndOutboxRetry|TestAllocationControls' -count=3 -timeout=8m (38.907s). PASS: go vet ./... and git diff --check after settings endpoints.
- Exact next action: add mode-change notifications, protected effective status/settings/history reads and Phase F contract. Extend v15 encrypted fixtures to assert settings, state and outbox preservation. Add dedicated concurrent observation, post-restart stale delivery, retry, API contract and mode-race tests, then run full verification. A dedicated mode notification path and final acceptance are pending; do not checkpoint yet.

### E+04 durable mode notices and v15 round trip

- allocation_controls_http.go now queues Owner-only Drain/Maintenance entered and left notifications in the audited control update transaction. Identical panel modes produce no new audit or notice. Mode notices use a separate outbox ID prefix and remain retryable after restart without remote capacity observation. telegram_handlers.go and telegram_migrations.go register editable Burmese defaults with a required panel placeholder.
- schema_registry_test.go verifies historical archives upgrade to v15; a current encrypted archive preserves controls, custom warning/cooldown, persistent alert state, pending capacity/mode outbox rows, and prior financial/provisioning/renewal assertions.
- PASS: focused controls and alert transitions (15.816s); TestVersionAwareArchives (54.067s); TestOwnerModeNoticesAndCapacityRestartDelivery three times (17.140s). The latter covers repeated unchanged mode, all four mode events, failure followed by retry, Owner recipient, and post-start fresh observation before capacity alert delivery.
- Outbox is durable with retries; an ambiguous Telegram response (or a crash after delivery but before local acknowledgement) may result in duplicate external messages.
- Automatic review rejected the proposed effective-status/settings/history read edit because the authorization wrapper was not evident in the proposed registration. That edit was not applied. Next: explicitly register the read handlers under active session and panels permission, with Origin/CSRF on mutations, and verify unauthorized, denied and authorized requests before completing Phase F contracts. Concurrent mode/allocation and monitoring tests remain pending. Do not checkpoint partial E+04.
- Full synthetic suite session 94262 is running (go test ./... -count=1 -timeout=15m, after vet and diff checks). Collect its result before rerunning.

### E+04 protected read contracts for Phase F

All routes below use the active Admin web session cookie and current panels permission. Customer Telegram initData does not grant access. Writes use form encoding, the exact configured Origin, and a valid session CSRF token. Read responses use Cache-Control no-store. Missing session returns 401; forbidden/revoked sessions, denied permission and invalid Origin/CSRF return 403. Invalid IDs or settings return 400, missing panels return 404, and internal operational errors return 503. Failed capacity samples are represented as unavailable in the read response.

| Method and path | Request or response |
| --- | --- |
| GET /api/panels/{id}/allocation-status | panel_id, enabled, configured mode, health, availability, inbound_default_accept_new, inbound_overrides, per-inbound status, and existing capacity view |
| GET /api/panels/{id}/capacity-alert-settings | Ordered scopes with inbound_id (0 is panel wide), warning_clients (null means automatic), cooldown_seconds, last_state, last_observed |
| GET /api/allocation/alerts | At most 100 redacted notices with id, kind, created_at, processed_at, failed_attempts. Processed means sent or retired, and does not independently prove Telegram delivery |
| POST /api/panels/{id}/allocation-mode | mode active, draining, or maintenance; success 204 |
| POST /api/panels/{id}/inbounds/{inbound}/allocation-control | accept_new 0 or 1; success 204 |
| POST /api/panels/{id}/capacity-alert-settings | warning_clients 1 through the configured panel limit, cooldown_seconds 60 through 86400; success 204 |
| POST /api/panels/{id}/inbounds/{inbound}/capacity-alert-settings | same fields, validated against the inbound limit; success 204 |
| GET /api/server-groups/{group}/allocation-capacity and /allocation/preview | Existing group summary and advisory candidate, respecting configured exclusions |

Administrative mode is configuration. enabled=false identifies a disabled panel. Runtime health is reachable or unknown from the current sample; unknown does not assert confirmed offline. Freshness is in the capacity view and last_observed. Availability is available, full, or temporarily_unavailable. Keep the last alert state visibly historical when its sample is stale. Default policy is panel min(70, limit), inbound max(1, floor(7*limit/8)), and a 900-second cooldown. Preview does not reserve anything; actual writes recheck eligibility. Never put these operational APIs behind customer authorization.

- Pending session 94262 PASS (271.039s), before the final read routes and concurrency tests.
- Corrected registration in capacity_http.go uses the explicit existing active-session and panels-permission wrapper. Automatic approval accepted the corrected edit. Dedicated capacity API test PASS (10.735s) with valid customer initData, missing Admin session, authorized/denied Admins, Owner, live permission changes, deactivation and session revocation. Added allocation_status_http.go and extended capacity_test.go.
- Added deterministic allocation pause interleaving and concurrent alert observation tests in allocation_controls_test.go and capacity_alerts_test.go. Collect repeated session 14888, then the final full run below before considering a checkpoint.
- Ambiguous Telegram delivery can duplicate external messages despite internal outbox deduplication. Direct external 3X-UI writes can race snapshots. Independent source audit, Linux restore, race, power-loss, performance and live interoperability remain release gates.
- Repeated concurrency, allocation mode interleaving and Owner notification retry tests PASS five times (74.784s), session 14888. Final vet, gofmt and unstaged diff checks produced no errors. Final full suite session 63062 is pending.

- Final Windows synthetic full Go suite PASS (343.043s), go test ./... -count=1 -timeout=15m. Focused security/API access checks, repeated concurrency/notification checks, historical/current restore, go vet, formatting and staged/unstaged whitespace checks passed. Only the expected Go source/test files and this progress log are staged.
- E+04 local acceptance complete. Await explicit Owner approval for E+05. Independent source audit and the Linux restore, race, power-loss, performance and live release gates remain pending.

## E+05 development history (pre-Owner revision: proposed expired-key automatic cleanup)

- Verified clean redesign/go-core-v2 at 0e89ba869d597fd015deaa63d8f021c6eb4baa3c before E+05.
- Reviewed existing reminderPass/inspectReminderKey, provisioning and renewal identity adapters, capacity reservation accounting, and strict backup registry. Existing provisioning readBack verifies UUID/email/subscription but requires enabled state and the original expiry, so it cannot directly certify expired cleanup after a renewal. Cleanup needs its own adapter read of the original identity and current expiry.
- Added key_retention.go and key_retention_test.go: additive v16 policy defaults to enabled with 10-day retention, stores reminder schedules, and defines durable operation states with one active cleanup per key. Added a clock-driven fail-closed eligibility predicate for verified date expiry. Wired startup/staged restore in application.go and schema_registry.go. Registered measured fingerprint 1103f66aa95a35d88016f6a2ac5c0a26eeb6b785981631f048d16072b5a15ea0.
- Extended schema_registry_test.go for a current encrypted archive carrying a custom retention policy and uncertain operation, and for historical archive defaults. Collect synthetic test session 91087 before rerunning.
- Exact next action: build managed key discovery from completed Go provisioning records with confirmed identity, then implement transactional renewal/cleanup exclusion and a separately mocked deletion/reconciliation adapter. Do not start deletion worker until ownership, current expiry, and authoritative absence are verified. Follow with reminders, protected reviewed policy changes, preview/history, restart and capacity tests, final verification and checkpoint.
- No remote deletion worker is connected. Existing release gates and external-panel capacity race limitation remain pending. Do not checkpoint partial E+05.
- PASS: go test -run 'TestKeyRetentionMigration|TestCleanupDue|TestVersionAwareArchives' -count=1 -timeout=8m (65.992s). Verified retention defaults and customization, exact boundaries, unsafe eligibility rejection, and v16 archive round trip for an uncertain operation. go vet and git diff --check passed.

### E+05 managed ownership and durable cleanup claim

- key_cleanup_discovery.go resolves an order/free key through a completed Go provisioning record at the exact stored panel/inbound and checks UUID, email, subscription ID and sole completed record ownership on the panel. Python-only or unmanaged rows without this proof are excluded.
- Added a transactional processing claim using current persisted policy, matching fresh remote observation, retention boundary and absence of pending/reserved/recovery renewals. The unique cleanup constraints prevent duplicate claims. Renewal approval/reconciliation and Telegram renewal requests share a transaction guard: processing/uncertain/review/deleted work blocks renewal; scheduled/eligible work can be cancelled in the renewal transaction.
- Modified key_cleanup_discovery.go, renewal_finance.go, telegram_handlers.go and key_retention_test.go. PASS: go test -run 'TestKeyRetention|TestCleanupDue|Test.*Renewal' -count=1 -timeout=8m (12.522s), TestManagedCleanupClaimGuardsRenewal three times (18.543s), go vet ./... and formatting/diff checks.
- Next action: implement a read-only version-aware adapter for current UUID/email/subscription/inbound and authoritative absence; verify the delete endpoint semantics before implementing any delete call. Build a bounded reconciliation worker isolated from normal startup, with processing-to-uncertain restart recovery, fresh post-claim checks, deletion proof before retirement/capacity invalidation, and deterministic mock outcomes. No remote cleanup worker is wired and no checkpoint is authorized until full E+05 acceptance.

### E+05 mock cleanup execution, reconciliation and capacity release

- key_cleanup_worker.go adds a disconnected cleanup worker using a conditional remote deletion contract, durable initial claim, fresh post-claim validation, one delete attempt, and authoritative absence before retirement. It transitions interrupted processing to uncertain under exclusive startup and runs bounded inspection-only reconciliation with per-item deadlines; uncertain work is never blindly resubmitted.
- capacity.go conservatively blocks new capacity snapshots/holds for a panel with processing, uncertain or review cleanup. Verified retirement retains history and client mapping, soft-deletes the key, and moves the panel watermark so old snapshots are rejected. This is intentionally panel-wide while the outcome is unresolved.
- PASS: go test -run 'TestCleanupWorker|TestManagedCleanup|TestCapacityObsoleteSnapshotAfterObservation' -count=3 -timeout=8m (32.123s); go vet ./... and gofmt/git diff checks. Mock tests exercise request timeout, restart, duplicate prevention, reconciliation without another delete, retained history and fresh capacity requirement.
- Blocker: the existing xui_clients.go deleteClient adapter sends POST /panel/api/clients/del/{email}?keepTraffic=1. A prior read cannot prevent an independent writer from replacing that email before deletion, and an email 404 is not authoritative absence of the UUID. No reviewed 3X-UI adapter capability in this checkout establishes atomic identity/expiry-conditional deletion or authoritative UUID absence. The mock contract is not a live adapter. Do not connect the worker to normal startup or fall back to deletion by email.
- Exact resume: establish a supported upstream conditional-delete/UUID-absence capability or an enforceable panel write ownership guarantee, then add a real adapter with contract tests. Extend deterministic offline/retry/concurrency safety tests and finish notifications, preview, protected settings/history, backup recovery assertions and final E+05 verification. No checkpoint.

### E+05 official 3X-UI adapter safety investigation

- v2.8.11 controller routes and session-scoped list: https://github.com/MHSanaei/3x-ui/blob/v2.8.11/web/controller/inbound.go#L29-L60 . Its service reads the inbound settings, matches the protocol client ID (ID for VLESS/VMess; password or email for other protocols), deletes associated traffic/IP records by email, and saves the inbound without an expected expiry or revision predicate: https://github.com/MHSanaei/3x-ui/blob/v2.8.11/web/service/inbound.go#L644-L725 . Enumeration is scoped to the authenticated user: https://github.com/MHSanaei/3x-ui/blob/v2.8.11/web/service/inbound.go#L26-L35 . Inbound-scoped ID selection does not eliminate concurrent renewal or replacement races.
- v3.12.0 controller lists email-based get/delete and detach routes: https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/controller/client.go#L50-L70 . Delete accepts keepTraffic, not caller-supplied identity/expiry predicates: https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/controller/client.go#L302-L324 . DeleteByEmail resolves the record ID and calls Delete, with an inbound email fallback if the record is missing: https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/service/client_crud.go#L1248-L1296 . Delete reads the record and attachments, applies per-inbound mutations, then deletes the record; a partly applied request is possible: https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/service/client_crud.go#L990-L1074 . The unpaged list queries all ClientRecord rows and reads attachments separately: https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/service/client_lookup.go#L173-L237 . It is useful for inventory but not an atomic compare-and-delete proof or, by itself, proof of local/node runtime absence.
- No verified conditional mutation path for either tag. A v3 email 404 proves neither UUID absence nor complete enumeration. HCM's SQLite lock cannot serialize direct panel edits. Options: upstream conditional deletion and authoritative reconciliation evidence, an explicitly approved panel-side component providing the same contract, or explicitly approved and enforceable exclusivity covering all writers and runtime reconciliation. No upstream or live system changes made.
- Added key_cleanup_xui.go and key_cleanup_xui_test.go. Exact reviewed v3 tag permits read-only positive identity and expiry observations; v2 is manual review and unknown versions unsupported. The optional capability guard blocks a known unsafe adapter before it can read or claim. Direct delete rejects without HTTP. The internal preview is read-only; it does not prove automatic deletion eligibility or retire absent keys. No real adapter is wired to normal runtime.
- PASS: go test -run 'TestUpstreamCleanupFailsClosed|TestCleanupWorker|TestManagedCleanup' -count=3 -timeout=8m (17.150s). Tested misleading email 404, replacement UUID, changed observed expiry, unsupported/version capability and no remote mutation. Incomplete enumeration deliberately provides no absence proof.
- Next: complete notification scheduling/deduplication, protected preview and manual review/history APIs and their tests. Keep automatic deletion blocked until a verified upstream capability or approved operational solution exists. No checkpoint.
- Added and verified retentionReminderSchedule in key_retention.go/key_retention_test.go: default offsets -3,-1,0,+7,+9, repeated offsets deduplicated, invalid leads rejected. PASS TestRetentionReminderSchedule (5.006s). Next independent substep is durable expiry reminder publication; do not send cleanup warnings while safe deletion is unavailable.

### E+05 independent expiry reminders and review API

- key_retention_notifications.go and telegram_reminders.go queue the latest due configured expiry reminder from an existing verified panel observation and confirmed HCM-owned mapping. Outbox IDs include key, confirmed expiry, policy hash and schedule time. The transaction rechecks unchanged saved payload and no reserved/recovery renewal; it retires obsolete pending expiry notices. Legacy keys without ownership evidence retain their legacy reminder path. Successful renewal and expiry policy changes retire pending retention notices. Cleanup/deletion warnings remain suppressed with no safe delete adapter. Burmese retention_expiry is editable and requires plan/expiry placeholders.
- PASS: focused reminder/renewal/capacity tests after wiring (11.867s); TestRetentionExpiryOutboxDeduplicates three times (7.240s), including a changed expiry retiring the old reminder. Ambiguous Telegram delivery may still duplicate messages externally.
- Phase F contracts, registered explicitly inside the existing live Admin session + panels guard in capacity_http.go:
  - GET /api/key-cleanup/settings: cleanup_enabled, retention_days, expiry_lead_days and cleanup_lead_days arrays, notify_deleted, automatic_deletion_available (false).
  - POST /api/key-cleanup/settings: same policy fields, URL encoded, arrays are JSON strings, boolean fields use true/false. Owner and existing sensitive-action verification required in addition to exact Origin and CSRF. Retention range 1–3650, at most 16 offsets per list, expiry offsets 0–3650, cleanup offsets 1–retention_days. Valid writes audit and return 204. Shortening or re-enabling returns 409 until an explicit reviewed impact workflow is available.
  - GET /api/key-cleanup/history?offset=0: up to 50 redacted records, ordered by updated_at descending then operation_id. Offset 0–1000000. Returns operation_id, key_kind, key_id, panel_id, inbound_id, expiry_ms, due_ms, state, attempt_count, updated_at.
  - GET /api/key-cleanup/preview/{kind}/{id}: kind order/free, positive numeric ID; returns local confirmed ownership mapping, pending renewal and operation state. It is read-only, does not confirm fresh remote expiry or permit cleanup. Missing/unmanaged key returns 404. No IDs used as VPN credentials, receipt bodies, or subscription links returned.
  - Common errors: 401 missing Admin session, 403 denied current permission/auth or write Origin/CSRF, 400 malformed settings/IDs, 503 operational failure. Automatic deletion remains disabled regardless of desired policy.
- Files: key_retention_notifications.go, key_retention_http.go, capacity_http.go, capacity_test.go, key_retention_test.go, telegram_reminders.go, telegram_migrations.go, telegram_handlers.go, renewal_finance.go, and this log.
- Existing upstream source review still has no safe identity/expiry-conditional delete or authoritative remote absence contract for either supported version. No fallback to email delete, no upstream or panel modifications. The mock reconciler remains disconnected. Next: collect API/archive session 50018 and complete protected live read-only preview (positive observations only), manual review and policy impact confirmation, additional obsolete notification safeguards, and final safety tests. Do not checkpoint E+05 while deletion remains unresolved.
- Session 50018 PASS (28.706s): protected cleanup settings/history and preview rejection, Origin/CSRF, Owner-only write, shorter-policy rejection, reminder deduplication and encrypted version-aware archives. go vet and git diff --check PASS. Full suite remains pending.

### E+05 v17 panel policy, preview and manual review

- Added key_cleanup_review.go and key_cleanup_review_http.go. v17 fingerprint 260c2b0e28973f06f181ad1ab11c2fb4dcc262bced4ace370b353cf5cb33fd3a preserves panel modes, pinned declared read-adapter version, review lifecycle, and append-only review events. Startup/staged restore recognize it. Automatic mode is rejected by both API and schema.
- Protected preview now returns verified-match boolean, positive observation expiry and timing, connectivity/freshness, desired mode, capability, renewal/operation/review state and blocking reasons. v3.12.0 read uses only the locally configured panel and a declared adapter version; no browser-provided network target. VPN UUID, email and subscription credentials are redacted. Missing/ambiguous evidence never yields eligibility.
- Phase F: GET /api/panels/{id}/cleanup-policy returns mode, declared_version, capability, potentially_affected_keys and revision. POST same route with mode manual_review/disabled, declared_version empty/v2.8.11/v3.12.0, expected_revision, expected_affected_keys, confirm=true, csrf; Owner and existing recent verification required. Counts are conservative managed-key inventory, not a count of confirmed expired remote clients. Stale revision/count returns 409; automatic/invalid input returns 400.
- GET /api/key-cleanup/preview/{kind}/{id} also returns review_state and review_revision. POST /api/key-cleanup/review/{kind}/{id} with state, expected_state, expected_revision, confirm=true and csrf requires current panels + keys permissions and recent verification. New reviews start pending_review; awaiting_external_verification requires reviewed and no pending renewal. Review is advisory and sends no remote mutation. confirmed_deletion is intentionally unavailable as a manual input.
- GET /api/key-cleanup/settings now returns potentially_affected_keys and revision. Shortening/re-enabling requires confirm=true with both expected values; the transaction rejects stale or missing confirmations. Desired global enablement cannot enable automatic deletion.
- PASS: TestCleanupReviewMigration and TestUpstreamCleanupFailsClosed (10.811s); TestVersionAwareArchives|TestCapacityManagement|TestCleanupReviewMigration (34.651s); current dedicated capacity/API test including review (5.031s). v17 archived review, events and panel settings preserved. The archive still retains prior pending/uncertain cleanup rows.
- Blocker remains: no upstream atomic conditional delete or authoritative panel/node UUID absence evidence. Email 404, mismatched identity and incomplete inventory cannot settle a deletion. Manual review annotations do not alter renewal or capacity; existing uncertain operation interlocks remain. No worker connected and no checkpoint.
- Exact resume: collect final full suite, then extend positive remote preview mock coverage and protected review history, add stronger inspection-only reconciliation evidence for supported inventory if independently verified; do not settle external deletion before complete evidence. Verify post-restore fresh observation and retry invariants before acceptance.
- Final synthetic full suite session 80169 is running (go test ./... -count=1 -timeout=15m). Collect its exit result before rerunning. gofmt -d, go vet and git diff --check completed without errors.

### E+05 safety audit and Owner decision

- Retrieved session 80169 before any new test run: full synthetic Go suite PASS (217.768s); no failures to investigate. This run predates audit hardening.
- Reviewed control boundaries: API validates panel mode and review transitions with Admin authorization, Origin/CSRF and revision checks; v17 CHECK disallows automatic mode; global cleanup_enabled expresses desired policy only; restore uses the registered schema and runtime starts no cleanup worker. Existing mock worker is the only verified automatic capability. Added a direct SQL rejection assertion to the restored v17 fixture.
- Hardened key_cleanup_worker.go to require adapter capability explicitly for both claim execution and reconciliation, and bind fresh authoritative absence to the same panel, inbound, UUID, email and subscription evidence. capacity.go now holds new allocation on retry_pending alongside processing, uncertain and review. Renewal already blocks those states. No wallet/ledger writes were added by the audit. key_retention_test.go verifies positively flagged but incomplete absence cannot retire a key or release capacity.
- PASS: go test -run 'TestCleanupWorker|TestManagedCleanup|TestUpstreamCleanupFailsClosed|TestCapacityObsoleteSnapshot' -count=3 -timeout=8m (26.399s).
- Remaining independent risks: expiry outbox deduplicates durable events and cancels known superseded messages, but does not re-observe a panel at dispatch/after restore. Ambiguous Telegram delivery can still duplicate messages. Manual review annotations are advisory; only an actual uncertain operation blocks renewal/capacity. Do not use annotations as authorization to perform external deletion. No source audit or release gate is waived by local checks.
- Owner options: (1) keep unmodified panels in read-only/manual-review mode, retain capacity on uncertain cases and continue reminders; safest now, no automatic reclamation. (2) evaluate enforceable exclusive write ownership covering every mutation path including native UI, other API writers, panel jobs and node sync. This preserves unmodified binaries only if operations can enforce the exclusion and verify durable UUID plus runtime absence; ordinary operator coordination is insufficient. (3) wait for an upstream supported atomic conditional-delete and complete reconciliation contract, or separately approve a panel-side component providing that contract. Neither is currently demonstrated and no deployment change is approved.
- Exact resume: collect the restored-schema check, then await Owner direction on the three options. Under manual-only operation, finish fresh dispatch validation and review/history tests. Under an approved deletion strategy, verify concurrent external expiry/replacement behavior and authoritative runtime absence in isolated integration before connecting a worker. No E+05 checkpoint, push, deploy or E+06.
- Restored v17 direct SQL automatic-mode rejection and historical/current archive tests PASS (24.941s). go vet, gofmt and git diff --check passed. Owner decision remains pending.

### E+05 Manual Review safe stabilization

- Owner selected Read-only / Manual Review for unmodified panels. Unsupported and unverified panels default to manual review; automatic mode is unreachable through API, schema, restore and runtime. No exclusive-write assumption or panel-side changes.
- The automatic-deletion acceptance requirement remains formally blocked. A compatible upstream capability must atomically verify identity and expiry at deletion and provide authoritative original UUID absence across the relevant panel/runtime. Email 404, HCM locks, and restored data cannot supply that proof.
- monitoring_worker.go and key_retention_notifications.go require a fresh read-only panel query for every managed retention notice, including restored pending notices. Local ownership, target, key enablement, queued status, matching expiry-policy fingerprint and renewal state are checked around the remote read. Unavailable evidence defers the row. Changed identity, expiry, or current policy retires the obsolete row. Legacy managed expiry IDs lacking that evidence are retired; unmanaged legacy notice behavior remains outside E+05.
- Durable outbox IDs still deduplicate internally. An accepted Telegram request with a lost response or process interruption before recording success can cause duplicate external delivery; exactly-once delivery is not guaranteed. The last check and network send are not one atomic action across HCM, the panel and Telegram.
- key_retention_test.go verifies absent reader/offline deferral, expiry change, fresh match, policy change during read, and restored legacy managed ID retirement. schema_registry_test.go verifies restored uncertain and retry_pending operations continue blocking renewal and allocation, pending notices survive, and automatic mode is rejected.
- Tests to collect: repeated focused session 37065, encrypted v17 session 91896, prior full/concurrency session 31884 (before legacy guard/extended archive assertions), final full suite 91780 after all code changes. Do not checkpoint before final output and diff review.
- Next after safe checkpoint: E+05 remains formally blocked until the upstream capability is demonstrated and Owner authorizes a compatible implementation. Keep the worker disconnected. Independent audit, Linux restore, race, power-loss durability, performance and live Telegram/3X-UI interoperability remain release gates. Direct external 3X-UI writes can still race capacity snapshots. E+06 requires explicit Owner approval.
- Final focused run PASS (127.902s): go test -run 'TestRetention|TestCleanup|TestManagedCleanup|TestUpstreamCleanup|TestCapacityManagement|TestConcurrentCapacityObservations' -count=3 -timeout=10m.
- Encrypted historical/current v17 PASS (76.794s): go test -run '^TestVersionAwareArchives$' -count=1 -timeout=8m from the final Go tree.
- Final go vet ./..., gofmt -d and unstaged/staged diff checks passed. Full Go session 91780 is still the checkpoint gate.
- Final go test ./... -count=1 -timeout=15m PASS (337.866s) against the final Go working tree. Separate archive/mixed-flow concurrency/grouped restart run PASS (75.053s). Focused repetitions and restored evidence checks above passed. Working tree changes are restricted to Go sources/tests and progress documentation.
- Safe stabilization accepted locally. Automatic deletion remains formally blocked and no E+06 work is authorized.

## E+05 Owner scope revision — automatic deletion removed

- Owner decision on 2026-12-12 permanently removes automatic key deletion from project requirements. This approved scope revision supersedes the earlier blocker; it does not bypass the 3X-UI safety limitation. E+05 acceptance is detection, retention, expiry reminders, read-only status verification, manual review, renewal/capacity protection, and audit history only.
- Preserved existing v16/v17 migrations, registry fingerprints, encrypted archive compatibility, database fields, and historical cleanup/review rows. No schema migration is needed. Historical `deleted`/`confirmed_deletion` values are not proof of current panel state and the new API maps them to `historical_unverified`. Ambiguous processing/retry/uncertain/review states map to `manual_review_required` and remain interlocked.
- Replaced the future API contract with `/api/key-retention/{settings,history,preview,review}`. Removed the old `/api/key-cleanup/*` and `/api/panels/{id}/cleanup-policy` routes from registration. The settings contract only exposes retention length and expiry reminder offsets; no deletion enablement, deletion notification, cleanup schedule, adapter capability, or panel mode controls. Review uses `awaiting_remote_status` publicly while preserving its legacy stored enum. No remote delete action is available.
- README roadmap now marks E+05 as the Owner-revised safe scope and requires Owner approval before E+06. The historical E+05 log remains as an audit trail but is labeled pre-revision; this current section is authoritative.
- Modified so far: `README.md`, `migration/phase-e-plus.md`, `migration/go-prototype/capacity_http.go`, `capacity_test.go`, `key_retention_http.go`, `key_cleanup_review_http.go`, and `key_retention_test.go`.
- Focused initial verification PASS: `go test -run 'TestCapacityManagementAPIRequiresPermissionCSRFAndAudits|TestCleanupReviewMigration|TestUpstreamCleanupFailsClosed|TestRetention' -count=1 -timeout=5m` (4.839s). `gofmt -w` passed for changed Go files.
- Repeated focused safety/API verification PASS: `go test -run 'Test(CapacityManagementAPIRequiresPermissionCSRFAndAudits|CleanupReviewMigration|UpstreamCleanupFailsClosed|Retention|ManagedCleanup|CapacityObsoleteSnapshot|CapacityConcurrentReservations)' -count=3 -timeout=10m` (40.235s). This covers API roles/Origin/CSRF, retired routes, retention behavior, manual review, capacity interlocks, and concurrency regressions.
- Historical/current encrypted restore PASS: `go test -run '^TestVersionAwareArchives$' -count=1 -timeout=8m` (24.087s) using the existing isolated Phase B fixture. No schema or backup registry changes were needed; archived rows/settings remain preserved.
- Full suite PASS: `go test ./... -count=1 -timeout=15m` (188.391s) against the final Go source changes with isolated synthetic historical fixtures.
- `go vet ./...` PASS. `gofmt -d` across every Go source file PASS (no differences). Staged and unstaged `git diff --check` PASS.
- Final review: only README/progress documentation plus the route handlers and focused tests listed above changed. No database, backup, secret, or generated fixture is included. No schema/registry alteration was necessary; encrypted v17 and historical archive round-trips passed.
- Local acceptance passes under the revised Owner scope. E+05 is complete as retention/reminders/manual review only; automatic key deletion is permanently out of scope. Production release gates remain independent audit, Linux restore, race detection, power-loss durability, performance, and staging/live interoperability. Do not claim production readiness.
- Exact next action: create and verify the local checkpoint `Stabilize Phase E+05 retention and manual review scope`. Working tree should be clean afterward. Then stop; E+06 requires explicit Owner approval. Do not push, merge, or deploy.
