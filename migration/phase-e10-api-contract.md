# E+10 and Phase F dashboard contract

The Go finance runtime serves these same-origin endpoints under /api/health. All require a live Owner session or an active Admin with **both** panels and monitoring permissions. Recheck permissions on every request. Use the existing session cookie, no-store responses and TLS reverse proxy. Writes require exact Origin, CSRF form field csrf, recent account verification under the existing factor policy and a second authorization check inside the shop transaction. Global changes require Owner. No new mandatory 2FA.

## Reading state

| GET suffix | Response |
| --- | --- |
| empty, optional ?after=positivePanelID | Up to 50 reports in panel ID order. Continue after the last Panel. |
| /global or /{panelID} | One report. Global scope has Panel 0 and aggregate pending counts. |
| /{panelID}/samples or /{panelID}/hours | Newest first, up to 240 objects with cursor (Unix seconds) and data (sample or bucket). |
| /{panelID}/alerts | Up to 100 transitions with cursor (event ID) and data {at,event,queued}. Queue intent does not prove delivery. |
| /{scope}/audit | Up to 100 emergency events with cursor (revision) and data {at,active,actor,username,reason}. Pair activation and release in scope order. |

Series accept ?before=positiveCursor, exclusive. Treat audit text as plain text. All times are UTC seconds. The report fields are Panel, Mode, GlobalStop, PanelStop, StopRevision, Policy, Monitoring, Fresh, Latest, PendingOrders, PendingFree, PendingRenewals and Conflicts. Counts are advisory, scoped to recorded targets. Refresh before release. Untargeted orders appear in global totals. StopRevision belongs to the requested scope. Display administrative mode (active, disabled, maintenance or draining) separately from both stop flags and observed health. Never infer authorization from these cards.

Latest includes At, Next, State, API, LatencyMS, Host, Metrics, Errors, Streak, Current, Retries and HostWatermark. Host uses the existing read-only HTTPS /metrics schema with optional cpu_cores. Show nulls and absent series as unavailable. API values include reachable, unreachable, rate_limited, credentials, authentication_failed, unsupported, invalid_response and unknown. A reachable API alone proves neither VPN availability nor Xray health. Offline means sustained management API unreachability only. A failed request cannot prove that existing sessions ended.

Use At for sample time and Host.sampled_at for the independent host timestamp. The agent accepts readings aged up to 25 seconds and up to 5 seconds ahead at ingestion. Treat agent values beyond this window as historical. Fresh requires active monitoring, valid latest data and age within two polling intervals. Show stale or unknown for invalidated or absent observations. Never plot missing data as zero. Use Metrics.cpu, ram, disk (percent), ram_available_bytes, disk_available_bytes, rx and tx (bytes per second), latency_ms and api_up, panel_up, xray_up (0/1). Host provides totals, usage, uptime_seconds, service states and optional core count. For charts use bucket Mean and Count per available metric. Averages of up indicators describe observed availability only. Display gaps between observations.

## Writing state

POST /{scope}/{action} with application/x-www-form-urlencoded up to 8192 bytes. Scope is global or a positive decimal panel ID. Send revision, csrf and confirm equal to the uppercase action plus one space and the scope, for example STOP 7. Refresh after 204. Missing authentication returns 401, denied access or bad Origin/CSRF/verification 403, invalid input 400, missing panel 404, stale revisions 409, excessive settings writes 429, unavailable storage 503. Do not auto-retry conflicting actions.

- stop and release require StopRevision and a nonblank reason of at most 500 bytes without control characters. Do not put secrets in reasons. Repeating the current state succeeds without another event. Only an explicit authorized release changes an active stop. A panel release cannot clear a global stop.
- settings requires Policy.Revision and settings containing a complete JSON object. Server-managed Revision and GlobalRevision are read-only. Save each panel independently. Global Enabled gates all scheduled probes. Existing panel overrides are complete policies. Newly configured panels start disabled.

```json
{"Enabled":false,"Interval":60,"Failures":3,"Cooldown":15,"DetailHours":24,"HourlyDays":7,"Warning":[80,80,80],"Critical":[95,95,90],"Hysteresis":5,"Recipients":"owner"}
```

Interval 15–3600 seconds, Failures 2–10 consecutive observations, Cooldown 1–1440 minutes per transition type, DetailHours 1–48, HourlyDays 1–30. Thresholds are integer percentages in CPU, RAM, disk order. Require 1–20 points of Hysteresis below each warning and warning below critical at most 100. Recipients are owner, panels (Owner plus eligible linked Admins) or off. Settings writes limited to 20 per actor per minute. Health events use editable health_ templates with {panel} and {event}, Burmese fallback and English-compatible text. Notifications recheck recipient authorization, back off and stop after six failed sends. Ambiguous Telegram responses may duplicate delivery.

## Operational boundaries

- The two-worker scheduler polls one panel at a time per panel ID. Normal polls use one authenticated GET /panel/api/server/status plus at most one agent GET, with session setup or refresh as needed. No per-client polling. Unsupported endpoints cannot establish health. The [v3.12.0 controller](https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/controller/server.go) exposes status but the [service](https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/service/server.go) caches readings. Use the timestamped agent for host evidence. Rotate the agent hash and corresponding encrypted panel token together through the existing secure configuration. No credentials in dashboard requests. Phase G owns installation.
- Failed API probes back off with jitter up to one hour. Consecutive samples establish warning, critical, offline and recovery, with resource hysteresis. Unknown capabilities are separate from confirmed outages. Monitoring never activates or releases stops. Disabling telemetry leaves E+08 sync, E+04 capacity checks, on-demand reads and financial validation intact.
- SQLite write serialization orders emergency activation and financial dispatch authorization. A committed stop prevents subsequent issuance authorization. Work already authorized can reach the remote server later. A stop cannot revoke an in-flight network request. Existing clients, quotas, connections, payment history and completed orders remain untouched by the stop.
- Global stop excludes all targets. Panel stop permits only normal same-group fallback for new allocation. Customer checkout, manual grants, wallet issuance and redeem cannot acquire a prohibited new reservation or debit. Held orders keep their original identity and require normal checks for dispatch. Unknown outcomes retain holds pending reconciliation. No blanket refunds. Only proven failure uses existing idempotent compensation. Top-ups remain available.
- Affected manual renewal execution returns temporary unavailability before debit. Automatic renewals retain consent and resume normal evaluation after release. No catch-up charge or free extension. Sync and read-only transfer review cannot clear stops or execute transfers. External changes in 3X-UI remain outside SQLite coordination.

## Shop migration v23

After a scope has experienced a stop, dispatch against an existing hold requires a new inbound snapshot, matching stop revision, eligible original panel and inbound, active original group if assigned, customer block check and capacity including all other holds. The existing hold is counted exactly once. A second stop/release during that read invalidates the check. The conservative rule continues for subsequent holds on that scope. For a scope with stop history, an ambiguous create followed by email lookup 404 remains unknown for operator investigation. No new create is inferred from that 404. This may delay settlement and adds an inbound read to dispatch. It never moves the operation to a different target.

Registered after v22. New tables health_policy, health_audit, emergency_events, health_latest, health_samples, health_hours and health_events use existing encrypted pair backups. Legacy configured agents import once with the pre-existing interval and alert preference, a minimum of two failures and warning bounds 6–99. Empty installations default off. Restart and restore invalidate latest evidence. Restored pending health notices are quarantined. Normal restore refuses to clear a live stop. Resolve conflicting restrictions through authorized review before restore. Exact recovery uses the journaled pre-restore pair.

At 60 seconds expect at most 1,440 detailed samples per continuously monitored panel per day and 168 hourly rows per week. At minimum interval and maximum retention allow 11,520 samples and 720 hourly rows per panel. Pruning runs when new samples arrive. Stopped collection leaves a bounded tail. Capacity planning must include indexes, transition records, durable audit and outbox storage. No customer or financial history is pruned.
