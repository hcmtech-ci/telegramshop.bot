# Phase E+08 synchronization API contract (development)

These routes are part of the Go migration prototype, not the supported Python
production application. They are mounted inside the Admin operational API.
Every route requires an active Admin session and the `panels` permission.
Customer Telegram `initData` is not accepted. Reads are `Cache-Control: no-store`.
Every `POST` additionally requires the configured exact `Origin`, a valid
session CSRF token, and a form body no larger than 8 KiB. No API returns panel
passwords, bot tokens, VPN credentials, subscription links, or raw client UUIDs.

## Routes

| Method and route | Behavior |
| --- | --- |
| `GET /api/sync/settings` | Read global policy. |
| `POST /api/sync/settings` | Update global policy; audited. |
| `GET /api/panels/{id}/sync-settings` | Read panel policy and runtime scheduling fields. |
| `POST /api/panels/{id}/sync-settings` | Update panel policy; audited. |
| `POST /api/panels/{id}/sync` | Start a rate-limited manual observation and return its result. This is allowed while automatic sync is disabled. |
| `GET /api/panels/{id}/sync-status` | Read policy, observation freshness, capabilities, inbound snapshot, open conflict count, and capacity summary. |
| `GET /api/panels/{id}/sync-history` | Return the latest 100 panel sync records. |
| `GET /api/sync/conflicts?panel_id={id}` | List up to 500 safe conflict records, optionally filtered by panel. |
| `POST /api/sync/conflicts/{id}/acknowledge` | Acknowledge an open conflict; audited. |

## Settings fields and validation

Global GET returns `automatic_enabled`, `interval_seconds`,
`timeout_seconds`, `retry_limit`, `retry_cooldown_seconds`, and
`max_concurrency`. Global POST accepts those same fields as form values; the
boolean is exactly `0` or `1`.

Panel settings additionally include `panel_id`, `failure_count`,
`next_sync_at`, `last_attempt_at`, `last_success_at`, `status`,
`last_error_code`, `evidence_fresh_until`, and `revision`. Panel POST accepts
`automatic_enabled`, `interval_seconds`, `timeout_seconds`, `retry_limit`,
and `retry_cooldown_seconds`.

Intervals are 60–86,400 seconds, request timeouts 2–30 seconds, retry limits
0–8, cooldowns 15–3,600 seconds, and global worker concurrency 1–2. Defaults
are disabled, 900 seconds, 8 seconds, 3 retries, 60 seconds, and concurrency
1. New and existing panels default to automatic sync disabled. Global and
panel policies are independent; both must be enabled to schedule work. GET
settings calls do not create per-panel rows; a missing row is returned as
conservative defaults. A row is persisted when an authorized POST saves the
policy or a sync job starts.

## Status and data semantics

Panel scheduler status is `disabled`, `idle`, `running`, `succeeded`,
`partial`, or `failed`. Error codes are bounded identifiers such as
`panel_unavailable`, `authentication_failed`, `timeout`, `rate_limited`,
`incomplete_response`, `unsupported_response`, `storage_error`, or
`cancelled`; internal exceptions are not returned. Manual requests are
limited to one per panel per 30 seconds. Concurrent work for one panel returns
HTTP 409. External 3X-UI changes can race an observation.

`sync-status.evidence` includes `observed_at`, `fresh`, `age_seconds`,
`complete`, `client_count`, `managed_client_count`, observed `inbounds`, and
adapter `capabilities`. Missing or unsupported capability values remain
unavailable; in particular, API version is currently reported as
`unavailable` where the adapter cannot verify it. Each observed inbound
includes its ID, name, protocol, port, enabled state, allocatable state,
observed client count, and an optional online count. `online_count: null`
means unavailable, not zero.

`sync-status.capacity` reports `temporarily_unavailable` with `fresh:false`
until a complete recent observation exists. Fresh summaries contain the
existing panel capacity view: configured/effective limits, actual clients,
pending reservations, available clients, utilization, full/over-capacity
flags, and per-inbound equivalents. Observed clients and reservations are
accounted for by the existing capacity service; sync preflight does not
reconcile or mutate reservation state. A stale snapshot is never represented
as available capacity.

History has `trigger`, `status`, timestamps, inbound/client/conflict counts,
and a safe error code; at most 100 rows are returned and completed history is
bounded in storage. Conflicts contain a stable local record ID, panel and
inbound IDs, conflict kind/severity/state, sanitized details, first/last-seen
timestamps, and occurrence count. Raw remote UUIDs, emails, subscription IDs,
and panel credentials are not part of conflict responses. Conflict kinds
include missing/moved/changed managed clients, counter resets/anomalies,
enablement changes, missing inbounds, capacity changes, unmanaged clients,
and incomplete observations.

## Errors and frontend guidance

Common responses are 400 for invalid IDs or settings, 401 for missing or
invalid authentication, 403 for permission/Origin/CSRF failure, 404 for an
unknown panel/conflict, 409 for concurrent or recently repeated manual work,
429 for a panel rate limit, 502 for remote panel/protocol failures, and 503
for unavailable synchronization/storage. Clients should treat all failure
responses as non-authoritative and refresh status before displaying capacity.

Phase F should show configured policy separately from observed runtime health
and capacity, display stale/unknown distinctly from zero, and treat preview or
status capacity as advisory. It must not infer remote deletion or perform
automatic repair, recreation, relocation, financial changes, or client
identity changes. Manual sync is a read/observation operation; conflict review
does not authorize destructive panel operations.
