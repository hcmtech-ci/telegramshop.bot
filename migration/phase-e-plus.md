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
