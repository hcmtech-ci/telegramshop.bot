# Phase E+07 acceptance criteria (Owner-revised scope)

Phase name: **Automatic Renewal & Customer Financial Protection**.

Recurring automatic purchases are permanently removed. E+07 does not provide
purchase quantity/batching, purchase mandates, purchase scheduling, customer
purchase automation controls, Admin purchase settings, or frontend contracts
for recurring purchases. Customer-initiated checkout remains an independent
existing feature.

## Required implementation

- Customer can explicitly authorize, inspect, and revoke automatic renewal for
  one of their own existing keys.
- Renewal may be triggered by date, remaining data, or either rule; the
  customer-approved data/time policy, group plan, price revision, spending
  limit, and execution count are snapshotted.
- Renewal reuses the existing key identity and existing financial, wallet,
  provisioning, capacity, idempotency, recovery, and pricing protections.
- Deactivated or revoked authorization cannot begin a new remote mutation.
- Historical purchase mandates/executions and financial records remain
  auditable. Schema v20 migration disables the legacy purchase flag and
  suspends purchase mandates. A restored archive cannot reactivate that flag
  or start a purchase. Pending operations are refunded only if durable state
  proves the remote operation never began; uncertain outcomes retain their
  original operation identity and capacity reservation.
- Admin settings expose renewal policy only. The public Mini App contract
  accepts only `kind=renewal`; history may expose old purchase executions as
  read-only records.

## Acceptance commands

Run three times on Linux against isolated synthetic data:

```sh
cd migration/go-prototype
SHOP_PHASE_B_DIR=<isolated-synthetic-phase-b-fixture> \
  go test -p 1 -run '^(TestAutomation|TestHistoricalV18StageAdvancesToAutomationV20|TestFinanceRoutes|TestGroupPlansAPIRequiresPlanPermissionCSRFAndAudits|TestTelegramRenewalOffersRemainBoundToExistingKeyGroup)$' \
  -count=1 -timeout=30m
```

Run the encrypted historical/current restore and recovery regressions, then:

```sh
SHOP_PHASE_B_DIR=<isolated-synthetic-phase-b-fixture> go test -p 1 ./... -count=1 -timeout=30m
go vet -p 1 ./...
gofmt -d <all changed Go files>
git diff --check
git diff --cached --check
```

Do not checkpoint if a required restore/test gate fails. Race detection,
power-loss durability, performance, independent source audit, and live staging
Telegram/3x-UI interoperability remain production release gates.
