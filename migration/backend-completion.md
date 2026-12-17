# Go backend acceptance record

| Phase | Implemented local scope |
| --- | --- |
| A–B | Go prototype, Python database compatibility, security, runtime guard, encrypted restore and operator recovery |
| C–D | Wallet, ledger, payments, order and renewal intents, panel sessions, provisioning and identity checks |
| E | Telegram customer and administrator interactions |
| E+01–04 | Server groups, capacity reservations, same-group allocation, drain and maintenance controls, capacity alerts |
| E+05–07 | Expiry and retention tracking, manual cleanup review, group-specific pricing, consent-based per-key renewal |
| E+08–10 | Panel synchronization, read-only transfer review, health metrics, global and per-panel emergency restrictions |
| E+11 | Schema v24 operation reviews, bounded history, evidence scheduling, reconciliation and compensation safeguards |

The E+11 Operations Center projects issuance, renewal, top-up, notification and capacity records with operation-specific read permissions. Review state remains separate from financial and remote state. The retry endpoint resumes only proven unstarted checkout/manual orders, uses durable attempt budgets and the shared provisioning service, and requires fresh capacity and customer eligibility. Ambiguous recovery schedules reads only. Local evidence of an eligible debit and the native operation transition govern compensation. A pending remote response can keep a hold open indefinitely. Free-key/renewal reconciliation and payment decisions retain their existing service boundaries; a generic retry cannot manufacture their eligibility.

Recovery notices reuse the existing outbox with persistent event suppression, bounded delivery attempts, active Owner validation and obsolete-event checks. History exposes redacted evidence provenance and requires revalidation before settlement. Administrator notes are never remote proof. Version 24 encrypted restore preserves review and retry history and quarantines historical queued notices. Linux final acceptance for the latest extensions is in progress; prior successful suites do not verify the current snapshot.

See [phase progress](phase-e-plus.md) for checkpoint history, [Operations Center](phase-e11-api-contract.md) for the Phase F contract, and [health controls](phase-e10-api-contract.md) for E+10 dispatch restrictions. The linked E+09 contract covers transfer preview and manual review. Remote transfer execution is unavailable. Automatic key deletion and recurring purchases are outside scope.

Phase F owns the final Admin and customer interfaces. Phase G owns production installation, updates and operational integration. Independent security and source review, full race testing, crash and power-loss tests, workload benchmarks and live Telegram and 3X-UI interoperability are production release gates.

## Private backup preparation

The tracked-name scan identified three environment examples. The ignore checks covered real environment files, SQLite databases and their sidecars, encrypted backups and Python caches. A tracked-content pattern scan found no matching private-key headers or Telegram token strings. These checks cover common signatures. Historical Git objects and arbitrary sensitive free text require a separate review before any remote transfer.
