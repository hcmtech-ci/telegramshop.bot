# Phase C financial foundation

Phase B checkpoint is `fa99629e8716b3a2772ab1c8feb36924b66bf118`. The current Phase C code runs against isolated fixtures and mocked services.

## Backup compatibility

| Archive origin | Shop version | Admin version | Restore behavior |
| --- | --- | --- | --- |
| Original Python | 0 | 0 | Validate the legacy manifest, migrate stage forward to the local pair, and verify integrity before activation. |
| Go Phase B | 0 or 1 | 0 or 1 | Preserve the existing Fernet/ZIP format and apply only necessary forward steps. |
| Go Phase C finance | 2 | 0 or 1 | Validate wallet action and notification tables and migrate stage forward when local checkout schema is newer. |
| Go Phase C checkout | 3 | 0 or 1 | Preserve wallet records and durable reservation state. |
| Unsupported or unrecognized | Any | Any | Refuse before modifying live application data. |

The registry ties each SQLite `user_version` to a pinned schema fingerprint. Restore checks the archive manifest against the extracted schema and validates integrity and foreign keys before and after staging migrations. An archive newer than the local target is refused. For an older archive, `restore-start` requires an explicit confirmation that replacing both databases can discard newer transactions. Existing encrypted archive framing and journaled activation are preserved.

## Financial compatibility

| Feature | Implementation |
| --- | --- |
| Wallet | Existing integer MMK balances and ledger entries. New adjustments append to the ledger in the same transaction as the balance and idempotency action. No public ledger editing endpoint. |
| KBZPay | Active account selection, proof metadata, idempotent approval, rejection, and durable outbox entries. Fixture-only service. |
| Checkout | Existing plan and order tables, reserved funds, one operation per idempotency key, reservation cancellation. |
| Provisioning | Stable operation and client IDs, atomic worker claim, timeout classification, reconciliation and confirmed refunds. Mock success must return the assigned client ID and usable key details before the order becomes visible in the existing completed-order format. |
| Renewals | Integer quota and expiry across add, replace, and keep policies. The existing renewal row holds a frozen decision. Mock reconciliation verifies client identity, limits and preserved traffic counters before settling. Uncertain requests retain the debit until the outcome can be established. |
| HTTP | `GO_ENABLE_FINANCE=1` mounts Admin wallet, top-up, order, and renewal endpoints under the runtime guard. Mutations require the corresponding permission, exact Origin, session CSRF and recent password verification. Customer finance routes require signed, fresh Telegram init data when `BOT_TOKEN` is configured. They scope wallet, checkout, order and key queries to the authenticated Telegram ID. |

## State transitions

Checkout inserts the order, reservation debit, ledger and operation together. A reserved operation can be cancelled and refunded, or claimed once before contacting the provider. A claim freezes its panel, inbound and client identifier. A timeout parks the operation for reconciliation with funds still reserved. Restart converts records left in progress into the same reconciliation state. The reconciliation path does not call remote create. Confirmed success settles without another debit. Confirmed failure returns funds once and appends a refund entry. A terminal operation produces one durable notification row.

## Next gate

The Go router accepts mock provisioning and renewal providers for the verification suite. Until a provider is wired, remote actions return service unavailable. Customers can retrieve completed key details from a protected API without the full frontend. The outbox dispatcher acknowledges notices only after its injected sender succeeds and passes a stable ID to the sender for deduplication after a crash. The live notification transport remains outside this fixture-only phase. Keep Linux, race detection, physical power-loss durability, performance, and live interoperability as mandatory release gates. Phase D covers Admin panel configuration and tested upstream integration, including distinct VPN and management hosts, encrypted credentials, and stable panel and client mappings.
