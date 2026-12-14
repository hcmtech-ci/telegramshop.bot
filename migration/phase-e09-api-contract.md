# Phase E+09 transfer API contract (implemented read-only API)

This documents the implemented protected read-only preview, review, and
reconciliation APIs for Phase F integration. It does not claim remote transfer
execution is implemented. Until an adapter can prove safe remote mutation
semantics, the current 3X-UI adapter reports execution as unavailable. A
preview is advisory and never reserves capacity or changes remote/local key
state.

All routes belong to the Admin operational API and require an active Owner or
Admin session with the existing `panels` permission. Customer Telegram
`initData` is never accepted. Reads use `Cache-Control: no-store`. Every write
requires the configured exact `Origin`, a valid session CSRF token, the
existing recent-security-verification policy, bounded request bodies, and an
audit record. No response or audit event may contain panel credentials, raw
VPN UUIDs, subscription links, or unnecessary client secrets.

## Implemented routes

All endpoints require an active Owner/Admin session with the existing
`panels` permission. The common protected route registrar enforces exact
Origin, session CSRF for writes, bounded form bodies, and no-store responses.
Review creation, decisions, and reconciliation additionally require recent
security verification. The server revalidates stored ownership and current
state. Customer Mini App authentication is not accepted.

The additive shop migration advances schema v21 to v22, creating
`go_transfer_reviews` and `go_transfer_review_events`; it is registered for
normal startup and version-aware encrypted restore. Repeated migration
preserves existing business and review data. Historical v21 archives receive
the new empty review tables without fabricated transfer history.

| Method and route | Inputs / result | Side effects |
| --- | --- | --- |
| `GET /api/transfers/capabilities` | Reports adapter `official_3x_ui_client_api`, `execution_enabled:false`, capability booleans, reason, and required guarantees. | Read-only. |
| `GET /api/transfers/preview?key_kind=order\|free&key_id={id}[&destination_panel_id={id}&destination_inbound_id={id}]` | Fresh source client and traffic/expiry/device values; same-group destinations, capacity, compatibility warnings, revision and blockers. Panel/inbound filters must be supplied together. | Read-only; no reservation, order, wallet, client, or key changes. |
| `GET /api/transfers/reviews[?limit=1..100]` | Most recently updated review records. | Read-only. |
| `POST /api/transfers/reviews` | Form fields: `key_kind`, `key_id`, `destination_panel_id`, `destination_inbound_id`, `preview_revision` (64 hex), `idempotency_key` (16–128 safe characters), `confirm=CREATE REVIEW`. | Creates local review/event/audit rows only; idempotent for a matching operation. No capacity hold or remote mutation. |
| `GET /api/transfers/reviews/{review_id}` | UUID-shaped review ID; returns record and up to 100 events. | Read-only. |
| `POST /api/transfers/reviews/{review_id}/decision` | `expected_status`, `expected_revision`, `decision=reviewed\|deferred\|rejected`, `confirm=REVIEW`. | Optimistic revision transition plus audit event; never executes transfer. |
| `POST /api/transfers/reviews/{review_id}/reconcile` | `confirm=RECONCILE READ ONLY`. | Reads complete source/destination inbound client lists; persists redacted evidence and audit event only. |

There is deliberately no transfer execution, cancel, or retry endpoint. Review
creation checks the preview revision and the current key target, group,
renewal/cleanup interlocks, recommended destination, and fresh capacity. A
stale revision returns `409 preview_stale_refresh_required`.

## Preview and evidence contracts

The preview contains `execution_enabled:false`, `execution_reason`, the
managed key kind/id and customer identity, source panel/inbound/group, source
observation time, upload/download/used bytes, quota and remaining bytes,
expiry, device limit, a redacted client fingerprint, stable preview revision,
blocking reasons, and destination candidates. Candidate values distinguish
availability, compatibility, warnings, capacity (`status`, `fresh`,
`observed_at`, maximum, actual, reserved, available, full, inbound detail),
`connection_url_preservable:false`, and `customer_action_required:true`.
No UUID, subscription link, panel credentials, or full client email is
returned.

Availability can be `available`, `full`, `temporarily_unavailable`,
`paused`, or `incompatible`; capacity status is `available`, `full`, or
temporarily unavailable via freshness/blocking fields. Stale or incomplete
observations are never presented as available. Preview is advisory and does
not reserve capacity; confirmation always rebuilds it.

Reconciliation checks complete enumeration and the original UUID/email/
subscription/inbound association for both panels. Incomplete, conflicting,
moved, or unavailable evidence is reported as such. Evidence does not prove
that the destination is active, does not authorize remote changes, and never
changes wallet, key mapping, capacity reservations, or financial history.
An email lookup/404 is not used as deletion or absence proof.

Review states include `pending_review`, `reviewed`, `deferred`, `rejected`,
and `reconciliation_required`. Records and events bind actor identity, source
and destination IDs, original client fingerprint, preview revision, state
revision, evidence, and timestamps. They do not represent a transfer
operation or reserve resources.

## Authentication, permissions, and errors

`401` means no active session; `403` means missing `panels` permission or
invalid Origin/CSRF. The shared route guard uses its existing plain-text
responses for these boundary rejections. Transfer handlers return JSON error
codes: `recent_security_verification_required` for missing required recent
verification, and `400` covers invalid identifiers, forms, confirmation
text, limits, and enum values. Revoked sessions and deactivated users are
rejected by the shared route guard. Mutations use fresh role/session checks
and revision-guarded transitions;
`404` covers an unknown review; `409` covers stale preview/revision, current
state or interlock conflict, conflicting idempotency use, or capacity/source
change; `502` covers panel protocol/evidence failures; `503` covers panel
connectivity or storage unavailable. Responses contain stable error codes,
not upstream exception details or credentials.

## Adapter limitation and Phase F guidance

The official unmodified 3X-UI integration does not provide the required
conditional remote mutation and authoritative cross-panel traffic migration
guarantees. Therefore execution remains a constant-disabled capability, not
a setting. Local locks cannot fence direct writes made by another panel
administrator. The implemented preview/review workflow is read-only and must
not be presented to customers as a transfer feature. Phase F should label
preview as advisory, show compatibility warnings and blockers, and state that
customer action is required and existing connection links are not guaranteed
to survive a server/endpoint change.
