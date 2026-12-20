# Phase E+07 API Contract: Automatic Renewal & Customer Financial Protection

Development contract for the future Phase F interface. Only customer-consented,
per-key automatic renewal is supported. Recurring automatic purchases,
purchase mandates, purchase controls, and purchase scheduling are permanently
out of scope. Customer-initiated checkout remains supported by the existing
shop APIs and is not an automation mandate.

The server rechecks consent, owned key identity, renewal eligibility, selected
group plan and its immutable price revision, wallet state, and capacity before
each renewal. Renewal consent never authorizes a purchase or another key.

## Customer Mini App

All routes require exactly one `X-Telegram-Init-Data` header. The server
validates Telegram's HMAC signature and `auth_date` (at most 300 seconds old
and no more than 15 seconds in the future), then derives the customer ID from
the signed Telegram user. Client-supplied customer IDs are ignored. Requests
require exact `Origin` matching the configured public HTTPS Mini App origin;
writes also require the CSRF token returned by the list route. Never put
initData or CSRF tokens in URLs or logs.

### `GET /api/customer/automation`

Returns the signed-in customer's own supported renewal mandates and a CSRF
token. Historical purchase mandates are not executable purchase grants and
are not returned as automation settings after migration; historical financial
and execution rows remain available through transaction history endpoints.

```json
{
  "csrf_token": "<opaque HMAC token>",
  "consent_revision": "e07-v1",
  "mandates": [{
    "id": "<mandate id>", "kind": "renewal",
    "key_kind": "o|f", "key_id": 1,
    "group_id": 1, "group_plan_id": 1,
    "approved_price_mmk": 1000, "plan_revision": 1,
    "trigger_kind": "expiry|quota|expiry_or_quota",
    "trigger_value": 7, "quota_gb": "10", "validity_days": 30,
    "device_limit": 2, "data_policy": "add|replace",
    "time_policy": "add|replace", "frequency_minutes": 1440,
    "max_per_execution_mmk": 1000, "spending_limit_mmk": 3000,
    "max_executions": 3, "notification_enabled": true,
    "consented_at": "<RFC3339Nano>", "state": "active|disabled|suspended|revoked",
    "next_eligible_at": "<RFC3339Nano>", "last_result": ""
  }]
}
```

### `POST /api/customer/automation/mandates`

JSON fields: `idempotency_key` (16–128 chars), `kind` (must be `renewal`),
`key_kind` (`o|f`), `key_id`, `group_id`, `group_plan_id`, `trigger_kind`
(`expiry|quota|expiry_or_quota`), `trigger_value`, `frequency_minutes`,
`data_policy`, `time_policy`, `max_per_execution_mmk`, `spending_limit_mmk`,
`max_executions`, optional `notification_enabled`, `consent: true`, and current
`consent_revision`. The key must belong to the authenticated customer and the
plan must be active in the key's server group. The current price and terms are
snapshotted; later price changes require new consent.

Response: `201 {"mandate_id":"...","state":"active"}`. Replaying the same
customer/idempotency key and identical request returns the same mandate;
changed terms return `409`. A `kind: "purchase"` request returns `400` and
creates no mandate.

### `POST /api/customer/automation/mandates/{id}/revoke`

Empty body. A customer can revoke only their own mandate. Returns `204`; a
foreign or missing ID returns `404`. Revocation prevents an unstarted remote
renewal. An already-issued remote operation is reconciled without changing the
original target or repeating a charge.

### `GET /api/customer/automation/executions`

Returns up to 100 newest execution summaries for the validated customer:
`id`, `mandate_id`, historical `kind`, `state`, `amount_mmk`, `claimed_at`,
`completed_at`, and a non-secret `error_code`. Historical purchase rows may
appear here as read-only history only; they cannot be retried or recreated.
Telegram `/automation_history` is scoped to the server-verified customer ID
and shows the latest 20 records.

## Admin Web App

Admin routes use the existing session cookie and current permission checks.
Reads require `keys`; writes require exact Admin Web App `Origin`, session
CSRF, recent password verification, and an active session. Global settings are
Owner-only. All changes are audited. No panel/VPN credentials or subscription
links are exposed.

### `GET /api/admin/automation/policy`

Returns `enabled`, `renewal_enabled`, retry/cooldown and renewal frequency and
spending bounds, maximum execution count, missed-schedule policy, and update
timestamp. There is no purchase-enable field.

### `POST /api/admin/automation/policy` (Owner only)

Form fields: `csrf`; `enabled` and `renewal_enabled` (`0|1`); `max_retries`
0–5; `retry_cooldown_minutes` 15–10080; `min_frequency_minutes` at least
1440; `max_frequency_minutes` no more than 525600 and not below the minimum;
`max_per_execution_mmk` positive and at most 1,000,000,000,000;
`max_spending_limit_mmk` no less than the per-execution bound and no more than
1,000,000,000,000; `max_execution_count` 1–365. A legacy
`purchase_enabled` field is rejected with `400`; no purchase setting is
returned or persisted as enabled.

### `GET /api/admin/automation/mandates`

Returns up to 500 newest mandate records for authorized review. Legacy
purchase mandates, if shown for audit, are labeled historical/suspended and
cannot be reactivated. Renewal-only suspend action remains protected.

### `GET /api/admin/automation/executions` and `/api/admin/automation/audit`

Return bounded read-only execution and audit history. Historical financial
records remain intact. No endpoint retries or starts a recurring purchase.

### `POST /api/admin/automation/mandates/{id}/suspend`

Form fields: `csrf` and a 3–256 character reason. Owner/Admin with `keys`
permission may suspend an active mandate; the operation is audited. It cannot
cancel or rewrite an uncertain remote renewal.

## Errors and operational notes

- `401`: invalid/missing session or Telegram authorization.
- `403`: Origin, CSRF, recent verification, role, or permission rejected.
- `400`: malformed or out-of-policy request, including any recurring purchase.
- `404`: mandate absent from caller's allowed scope.
- `409`: changed consent terms, stale authorization, or duplicate conflict.
- `503`: storage/service unavailable; callers must not infer success.

Automatic renewal uses existing wallet, renewal, capacity reservation, and
recovery transactions. Unknown remote outcomes retain the original operation
and target; they are not blindly retried or reallocated. Migration to schema
v20 disables the legacy purchase policy and suspends historical purchase
mandates. Reserved purchase operations are refunded only when durable state
proves no remote attempt occurred; uncertain operations retain their
reservations. Restore quarantines active consent, disables the legacy purchase
flag, and requires fresh customer validation. Historical orders, wallet ledger,
and automation history are preserved. Telegram may accept a request while its
response is lost, so retries can duplicate a message; exactly-once external
delivery is not guaranteed.

This contract is for Phase F integration, not a substitute for server-side
authorization. Render server data as text and keep secrets outside browser
code.
