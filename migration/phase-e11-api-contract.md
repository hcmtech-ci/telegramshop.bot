# E+11 Operations Center development contract

All reads require an active Admin or Owner session. Issuance and renewal views require keys, renewals and customers permissions. Top-up views require customers, payments and wallet; capacity views require customers and panels. Notification views and the combined overview require keys, renewals, customers, payments, wallet, panels and monitoring. These permissions are checked on each request, including an already active session. Read access grants no authority to adjust wallets or settle operations.

| Method and path | Behavior |
| --- | --- |
| GET /api/recovery/operations?kind=checkout | Returns up to 50 items ordered by numeric ID and a has_more flag. Pass the last ID as after. |
| GET /api/recovery/operations/{kind}/{id} | Returns the native state, panel, inbound, customer, emergency stop indicator, classification and suggested review actions. |
| GET /api/recovery/overview | Counts pending, processing, failed, completed, reconciliation_required, open_reviews, emergency_blocked and scheduled_evidence. Counts may overlap. A scheduled evidence read is distinct from authorization to dispatch a mutation. |

Supported kinds are checkout, manual, free_key, renewal, topup, notification and capacity. List routes accept a validated native state filter and an optional positive numeric customer filter. Details also accept the customer filter; a mismatch returns 404. Invalid input returns 400, missing authentication returns 401, insufficient permission returns 403, and unavailable storage returns 503. Redemption codes, internal operation tokens, receipt IDs, notification bodies and VPN credentials are excluded. Notification projections include the monitoring/recovery outbox and the financial notification queue. IDs for notification and capacity projections are read-only local cursors, not durable external handles; refresh after restore/database maintenance. Never use them to construct financial actions. Unknown customer associations are zero and never match a positive customer filter.

Read results are diagnostic observations. Native state and classifications do not grant mutation authority. Top-ups use the existing payment decision endpoint; notification retries remain owned by the existing delivery worker; capacity holds can only be released by their owning operation after verified settlement. No generic release, refund or retry endpoint is provided for these projections. Overview totals overlap because a single business operation can also have a reservation and notifications.

An ambiguous_remote_mutation classification means fresh operation-specific evidence is required. The review_actions response is advisory. Clients must never interpret it as permission to recreate a client, release a reservation or issue compensation.

## Acceptance progress

Windows synthetic checks passed for pagination, filter isolation, sensitive value exclusion, and live-session revocation of each required permission. The details test passed for ambiguous outcomes and customer filter mismatch. Cancellation tests rejected absent or mismatched debits and uncertain holds. Concurrent cancellation produced a single refund and released the hold. The earlier three duplicate-provisioning regression runs remain recorded in the chat.

### Manual review and history

Shop v24 adds recovery_reviews and recovery_history. Review state is independent of financial settlement. POST /api/recovery/operations/{kind}/{id}/review accepts form fields csrf, revision, action, reason and request_key. Use a random 43-character URL-safe request key. The initial revision is zero. Each successful change increments the revision. Repeating the identical request returns 204. Reusing a key for different input or changing a stale revision returns 409. Writes require recent verification under the existing finance policy and are limited to 20 per actor per minute.

Actions are open, note, defer and resolve. Reasons are evidence_missing, identity_conflict, financial_conflict, awaiting_panel and verified_terminal. The server accepts resolution only for a locally terminal operation and the verified_terminal reason. Resolving a review changes only the review record. GET /api/recovery/operations/{kind}/{id}/history provides the first 50 revisions after an optional exclusive after cursor. It returns actor ID, action, reason, before and after review states, native operation state and Unix timestamp.

Windows synthetic tests exercised six settlement cases each for provisioning and renewal. Missing or mismatched debit evidence blocked compensation, uncertain remote outcomes preserved the debit, and concurrent valid compensation produced a single credit. All twelve passed three times after adding same-operation single-flight coordination. Repeatable migration to v24 passed. Final Linux acceptance is pending.

### Scheduled evidence and notifications

For an open review of an unknown issuance or a renewal in recovery, send the review action `request_evidence`. The server accepts one schedule per operation. A worker checks for due observations every 15 seconds and claims one at a time. The durable history revision coordinates workers. Five claims exhaust the schedule, including claims interrupted by a restart. The delay grows exponentially with the revision, up to 1,920 seconds plus up to 28 seconds of jitter. A ten-second deadline bounds the remote read.

The UI can display evidence_claim, evidence_unavailable, evidence_obsolete and evidence_matched from history. A match is an observation at the recorded time. Financial settlement obtains fresh evidence through the existing finance endpoint. An operator may defer the review or leave it open when observations are inconclusive. A 404 leaves the operation and its capacity hold unresolved.

### Settlement controls in Phase F

| Administrative intent | Existing route and server decision |
| --- | --- |
| Reconcile an uncertain issuance | POST /api/finance/orders/{id} with decision=reconcile. The service checks keys permission, reads the persisted target, and compares the remote identity and configured limits. |
| Cancel an unstarted paid order | POST /api/finance/orders/{id} with decision=cancel. The financial transaction checks reserved state, any capacity hold and the original linked debit. Credit, ledger entry, order update and reservation release commit together. |
| Reconcile a renewal | POST /api/finance/renewals/{id} with decision=reconcile. The renewals permission and recent verification apply. A read compares the original identity, target expiry and quota, and checks that traffic counters have not regressed. |
| Investigate automatic renewal | GET /api/admin/automation/executions and /api/admin/automation/audit. Keep execution attempts and the linked underlying renewal distinct. |
| Settle a pending top-up | POST /api/finance/topups/{id} with the existing approve or reject decision. The payments permission and the original approval transaction apply. |

The existing finance write routes require their own authorization, Origin, CSRF and recent verification. An operation review permission does not grant financial authority. A recorded evidence match cannot substitute for these checks. A concurrent reconciliation request may return 409. Refresh native state and history before taking another action.

Opening, deferring, requesting evidence and resolving a review queue notices for the linked active Owner. The same transaction stores the review event and a revision-specific outbox entry. Delivery rechecks the recipient and persists each attempt before contacting Telegram. Six attempts exhaust delivery. A lost Telegram response can cause a duplicate message. Restoring an archive quarantines historical queued review notices.

### Controlled retry and provenance

`POST /api/recovery/operations/{kind}/{id}/retry` requires keys, customers and renewals permissions, exact Origin, CSRF and recent password/factor verification. Form fields are `csrf` and a random 43-character URL-safe `request_key`. Only checkout/manual orders in durable `reserved` state with an existing original panel/inbound and an open review are eligible. Free-key and renewal reconciliation remain with their existing services; this route cannot create a new renewal or redeem claim. A reserved renewal is already dispatch-authorized and must never be treated as an unstarted order.

The transaction records the authenticated actor and request before dispatch. Identical request-key replay acknowledges the recorded request without executing it again; refresh details to obtain its result. Each operation has at most three claims, including interrupted claims. A new request before `last_claim + (30 << prior_claim_count) + (operation_id modulo 29)` seconds returns 429. Claim budgets survive restarts and encrypted restore. Retrying after an interruption requires a new explicit request and current authorization; no mutation worker blindly replays historical claims.

The shared provisioning service rechecks the customer, original target, group eligibility, current capacity, reservation state and Emergency Stop before its durable `working` transition. A concurrent duplicate cannot pass the same native-state transition twice. Uncertain results remain unknown and retain capacity; they require read-only evidence, never another create. No new debit is issued by retry. Capacity unavailable/stopped returns 503, ineligible state returns 409, and exhausted/backoff returns 429. Response loss does not establish success; inspect details/history.

History includes an `evidence` object: type, source, observed_at, freshness, operation_kind, operation_ref, outcome, actor_id and identity. Administrator review is explicitly `not_authoritative`/`not_verified`. Worker remote comparisons identify their source and observation time but always require current revalidation for settlement. Old timestamps become stale; invalid/future timestamps are marked invalid. Raw remote payloads and client credentials are never returned.

Recovery-required, ambiguous, financial-reconciliation, retry-blocked/exhausted and completed events use editable Burmese templates with required kind/ref placeholders. A serial scan materializes them into the existing Owner outbox, with a permanent event key per operation/event to suppress repeated alerts across restarts. The existing delivery worker supplies backoff and bounded attempts; no second delivery worker exists. Before sending, event notices recheck current local state and quarantine obsolete incidents. Delivery errors never replay financial or provisioning work. Telegram accepted-request/lost-response ambiguity still permits duplicate external messages. Restore quarantines archived notices; it never treats archived evidence as current remote proof.

For Phase F, show pending work in amber, processing in blue, confirmed completion in green, and unresolved outcomes in red. Include the textual state alongside the color. Keep refunds distinct from remote outcomes. Pages of audit history can supply chart points using their recorded Unix timestamps. Scope all pages and filters to the authorized server response.
