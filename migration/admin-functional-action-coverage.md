# Admin Web functional action coverage audit

## Scope and evidence

Reviewed the 29 routes and their existing UI handlers and server endpoints. The browser inventory records visible controls and opened action menus for synthetic Owner fixtures at 360, 768 and 1440px in both themes. It describes the fixture state, not every possible record or permission combination. See [browser inventory](C:/Users/heinh/Documents/Codex/hcm-functional-action-audit/audit-scan--1440.json), [360px](C:/Users/heinh/Documents/Codex/hcm-functional-action-audit/audit-scan--360.json) and [768px](C:/Users/heinh/Documents/Codex/hcm-functional-action-audit/audit-scan--768.json). No production or panel requests were made.

## Action inventory

All routes retain their existing refresh and applicable search/filter controls. P means the existing route permission is required. Actions below remain subject to server authorization and confirmation. Read-only records are intentionally retained.

| Page | Existing actions | Missing action or disposition | Permission and safety |
|---|---|---|---|
| Overview | Scope, filters, refresh, drill-down | No record mutation expected | P for destination |
| Server Groups | Add, edit, pause/resume, delete | Existing management sufficient | Panel management, dependent-record deletion checks |
| Panels | Add, manage, test, allocation mode, capacity, priority | Existing management sufficient | Panel permission, protected credentials, confirmation |
| Inbounds | Inspect capacity and navigate to panel controls | Edit capacity via panel management | Panel permission, no arbitrary remote changes |
| Clients | Details, protected credentials, enable/disable | Connected guarded enable/disable in Cards/List and details; renew managed keys through the owning workflow | Keys and panel permissions, fresh revision, confirmation and recent verification |
| Customers | Details, issue, wallet adjustment, key consent and free renewal | Existing linked workflows | Keys, wallet, customer and renewal permissions as applicable |
| Plans | Add, edit, search, view, delete | Connected view/edit/delete to Cards and List menus | Existing references and group-plan rules must be preserved |
| Orders | Details, search, filters, recovery link | Settlement belongs to Operations Center | Keys and recovery permissions, no duplicate charge |
| Renewals | Details and review | Recovery through owning workflow | Renewal permissions and protected financial actions |
| Free Keys & Redeem Codes | Create batch, details, copy, edit expiry, enable/disable, history, delete | Connected all actions in Cards/List and details. Delete and edit only for proven unused codes | Keys permission, recent verification and CSRF for management, atomic reference checks, retained evidence |
| Wallet | Details, adjust | Existing adjustment review | Wallet authorization and audit, no deletion |
| Top-ups | Details, proof where present, approve/reject | Existing protected workflow | Finance permissions, no repeated settlement |
| Transactions | Details, search, filters | Read-only ledger, no delete | Finance permission, immutable history |
| Payment Accounts | Add, edit, delete, QR | Connected view/edit/delete to Cards and List menus | Finance configuration permission, protect referenced accounts |
| Server Health | Read health, navigate to controls | No destructive health actions expected | Panel/health access |
| Panel Synchronization | Inspect panel and sync history, settings and conflicts | Connected global/panel schedule editing and conflict acknowledgment to existing endpoints | Existing panel permissions, confirmation, verification and audit; acknowledgment does not change remote clients |
| Transfer Review | Preview, create review, review/defer/reject, refresh evidence | Remote execution intentionally unavailable | Protected confirmation, no client or capacity mutation |
| Operations Center | Operations, recovery, audit, detail/evidence, eligible retry/reconcile, notification read | Existing guarded recovery actions | Per-operation permissions, revision and idempotency |
| Allocation History | Decisions, alerts, reservation history, older events | Read-only history | Allocation permission, no reservation deletion |
| Notifications | Details, read/unread | Mark read only changes read state | Notification permission, delivery evidence retained |
| Telegram Bot | View and edit bot settings | Polling governed by existing settings | Protected bot configuration, no token disclosure |
| Support Inbox | Open, mark read, review/send reply | Existing confirmation flow | Support permission, preserve drafts |
| Message Templates | Edit, preview, save | Existing validation and variables | Template permission, no content changes |
| Backup & Restore | Verify encrypted archive, offline restore guidance | Browser restore intentionally unavailable | Privileged offline restore, preserve recovery key |
| Admin Accounts | Create, edit, permissions, Telegram link | Existing protected workflows | Owner authorization, preserve audit and account safeguards |
| Security & Audit | TOTP, recovery codes, sessions, revoke other sessions, policy, events | Existing security workflows | Reauthentication and Owner policy restrictions |
| My Profile | Edit profile, change password | Existing account workflows | Authenticated self, upload validation |
| Feature Modules | Navigate to modules | Navigation hub, no duplicate management controls | Destination permissions |
| Settings | Edit settings, configuration audit, links to owning controls | Existing settings workflows | Owner configuration permissions and audit |

## Redeem management implementation

The protected POST endpoint `/api/console/redeem-codes/manage` supports history, expiry editing, enable, disable and delete. Codes travel in the request body. All actions require keys permission, valid Origin/CSRF and recent verification. History is paginated. Existing key terms and single-use rules remain unchanged.

The server checks usage, claims, operations, shared templates and assigned clients inside an immediate transaction. Deletion retains the template and redemption evidence, records an administrator audit using a code hash, and prevents replay of a partially deleted batch. Used codes can be disabled. The UI hides delete for known referenced codes and the server rechecks every request. No schema changes were made.

## Final action-menu refinement

The shared record menu now uses left-aligned icons and labels, including an eye for details and a history icon for history. Existing semantic action colors and compact spacing are retained. Client access changes read a fresh revision, require confirmation and session verification, and verify the resulting state. Direct deletion now rejects clients referenced by recorded orders or free keys, including completed records. Use the owning revocation workflow for managed clients.

The audit covers all 29 routes above. Read-only ledgers, security evidence and allocation history have no delete action. Browser restore and remote transfer execution remain intentionally unavailable. Direct edits to managed VPN terms are not exposed in the client menu; renewal and other owning workflows retain accounting and identity safeguards. No new schema was introduced.

## Verification

The focused browser test exercised Redeem Cards/List, menu contents, copy, details and edit opening at 360/768/1440px in Light/Dark using a synthetic clipboard. It checked overflow, the delete icon, and no mutation requests. It also checked plan and payment-account menus in both views. [Desktop](C:/Users/heinh/Documents/Codex/hcm-functional-action-audit/redeem-actions-Cards-1440-dark.png) · [Mobile](C:/Users/heinh/Documents/Codex/hcm-functional-action-audit/redeem-actions-List-360-light.png).

The global scan completed 182 checks with zero failures. The interactive run without screenshot capture passed 206 checks with zero failures and zero synthetic writes. The initial screenshot-enabled run had four capture timeouts. Focused Go tests passed for redeem management, F05 workflows and shop contracts, including authentication, permission denial, CSRF, reauthentication, used/in-flight deletion rejection, audit retention and batch replay rejection. Browser fixtures do not prove live clipboard access or live staging behavior. No production or remote panel was contacted.

The final interactive global run passed 412 checks, with zero failures and zero synthetic writes, across 360, 390, 768, 1024, 1440 and 1920px in both themes. Focused local browser checks passed for menu alignment, detail/history icons, Redeem Cards/List and guarded client disable. The VPN fixture was updated to provide timestamped history and scoped catalog identifiers. Focused Go checks passed for client dependency protection, synchronization, redeem and shop contracts. The browser run covers synthetic Owner data; permission-specific live workflows still require staging verification.

[Desktop menu](C:/Users/heinh/Documents/Codex/hcm-functional-action-audit/redeem-actions-Cards-1440-dark.png) · [Mobile menu](C:/Users/heinh/Documents/Codex/hcm-functional-action-audit/redeem-actions-List-360-light.png)
