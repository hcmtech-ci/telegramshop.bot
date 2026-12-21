# Phase F01 — UI architecture and design system

The Go prototype serves the embedded console at `/console/` on its existing origin. Native HTML, CSS and JavaScript modules require no package manager or runtime frontend service. Go embeds the assets for Linux AMD64 and ARM64 builds and future container packaging.

The shell includes a responsive navigation menu, system/light/dark themes, compact cards, form controls, tables, dialogs and status components. The module registry covers overview, infrastructure, customers, finance, renewals, operations, notifications and security. Most modules are placeholders for later Phase F work. The overview reads the existing protected operations summary when permissions allow it. No synthetic metrics appear in the live interface.

Session cookies remain secure and HTTP-only. The server provides current permissions and a CSRF token through `GET /api/console/session`. The browser keeps session information in memory. Only display theme and resource profile preferences use local storage. The existing backend independently authorizes requests. Display profiles are Lightweight, Standard, Advanced and Custom. These preferences do not disable security or financial safeguards. Runtime resource tuning is planned.

The design reference videos were not present in the repository. The design uses an original layout and system fonts with Myanmar text fallback. Full Burmese localization, complete module screens, browser accessibility audits and native/container deployment verification remain for later work.

F01 verification includes Go console routing and unauthenticated access tests, JavaScript syntax checks, Go regressions and Git checks. Schema v24 remains unchanged. Automatic deletion, recurring purchases and remote transfer execution remain excluded. Production release gates from E+11 remain outstanding.

Windows passed the focused console test (4.963s), full Go suite (178.091s), and go vet. JavaScript modules passed node --check. The Node structure test passed permission visibility, profile validation and accessibility markup assertions. Git diff checks passed. Browser accessibility and viewport checks remain unverified because Playwright and axe were unavailable. Native Linux and container builds on AMD64 and ARM64 remain unverified. The reference videos were absent from the checkout. F02 remains pending.

## F02 — Sidebar, navigation and layout

The console now groups navigation under VPN Management, Shop Management, Finance, Operations, Communication and System. Desktop collapse and group expansion preferences persist locally. Mobile navigation slides out and supports Escape and focus return. The header includes breadcrumbs, theme selection, profile and sign out, notifications navigation, and a read-only Emergency Stop indicator for accounts with panels and monitoring permissions. Navigation is filtered using current server permissions and refreshed on focus and navigation. Unsupported screens display a placeholder. Existing backend authorization remains authoritative.

The layout adds reusable header, action, filter and drawer styles. Reduced-motion preferences disable transitions. No schema changes. Reference videos 2241.mp4 and 2242.mp4 were absent from the checkout and were not reviewed.

Edge synthetic browser checks passed at 360, 768, 1024, 1440 and 1920 pixels for all themes, sidebar state, overflow, direct navigation after permission revocation, session expiry and browser exceptions. Screenshots are stored outside the repository at C:\Users\heinh\Documents\Codex\work-go-phase-e\previews\f02. These are synthetic previews. Full screen reader testing and live deployment remain unverified.

Verification commands include node console-browser-check.mjs with CONSOLE_BROWSER and CONSOLE_PREVIEWS set, node console-ui-check.mjs, and git diff --check. The browser check runs a local mock server and an isolated Edge profile.

Final F02 checks: full Go suite passed (174.912s), go vet and gofmt passed, Node syntax and UI structure checks passed, and Edge browser checks passed at all five widths. Keyboard Escape and mobile focus return were checked. Git diff checks passed.
The sidebar links represent module destinations. Detailed module screens remain reserved for later phases; the existing overview and display settings remain available. No live services or production data were used. Actual screen-reader testing, native Linux/container builds and live deployment remain unverified.
Synthetic previews: console-360.png, console-768.png, console-1024.png, console-1440.png and console-1920.png in the external preview directory above.

## F03 — Overview, charts and appearance

The dashboard uses protected panel, capacity, health, recovery and finance summaries. Finance aggregates require payments, wallet and keys permissions. Completed order value is gross order value, not net revenue. Client counts are unique per panel; counts summed across panels can overlap. Inbound traffic counters and host transfer rates are distinct. Host readings older than 25 seconds are stale. The health list is limited to the first 50 panels; selecting a panel fetches its individual report. Missing or incomplete readings are shown as unavailable. No production metrics are seeded.

The lightweight SVG components support line, area, bars, dual series and capacity/progress displays, with bounded history, keyboard/touch summaries and expansion dialogs. History is available for a selected panel using existing sample/hour endpoints. Refresh is manual by default; optional 60-second refresh stops when hidden and aborts obsolete requests. Backend monitoring and reconciliation remain independent.

The responsive dashboard uses category-tinted cards, compact summaries and detail dialogs. Advanced filters open in a mobile bottom sheet. Appearance contains theme, density, Cyber Grid brightness/opacity, card tint and optional glass transparency. Preferences are stored locally without credentials. Reduced motion and reduced transparency are respected. The reference videos 2241.mp4 and 2242.mp4 were unavailable and were not reviewed.

Synthetic Edge screenshots are stored outside the repository at C:\Users\heinh\Documents\Codex\work-go-phase-e\previews\f03. Desktop and mobile previews were visually reviewed, including appearance settings. Browser tests cover 360, 768, 1024, 1440 and 1920 widths, three themes, four densities, dialogs, missing/stale data, permission revocation, session expiry, and horizontal overflow. Manual screen-reader and live panel verification remain unverified.

### F03 interface refinement and shared buttons

The top bar uses a notification icon and profile menu. Appearance and dashboard filters use accessible dialogs, with a bottom sheet for filters on phones. Metric descriptions and authorized links are in detail dialogs. Metric cards use restrained category tints, configurable tint intensity and optional glass transparency. Charts span the available section width. Appearance preferences include Cyber Grid brightness and opacity.

Shared button variants are primary, secondary, outline, ghost, icon, danger and toggle. The action helper prevents concurrent submissions, supports confirmation for sensitive actions and announces results. Server-side authorization and CSRF remain mandatory. The browser check exercises button loading, duplicate prevention, confirmation cancellation, icon names and toggle state.

Edge synthetic previews include console-360.png, console-1440.png and appearance-360.png / appearance-1440.png. Screenshots reflect a test theme with Cyber Grid and glass enabled. The reference videos were unavailable.

Final verification: full Go suite passed (179.951s), go vet passed, and gofmt produced no differences. Focused dashboard tests passed (5.267s). Final Node syntax, UI checks and Edge browser checks passed. Git diff checks passed. The shared button system is applied to existing console controls; future modules must bind sensitive actions explicitly. Live integrations and full screen-reader audits remain unverified.

The final embedded-asset Go regression run passed in 150.437s. Go vet and gofmt verification also passed. Final browser and Node checks passed after the button refinements.

### F03 targeted visual polish

Filters, Refresh and Appearance now sit beside the page title, with 44px icon controls on phones. The dashboard uses softer card tints, consistent SVG icons, compact byte units and semantic capacity badges. Appearance shows slider values and a reset control. An optional HCM watermark can be selected locally in Appearance; no supplied watermark asset was available in the checkout. The image stays in browser storage.

Selected-panel CPU, RAM, storage and network cards show compact inline SVG trends from recorded samples or hourly means. Missing series are not synthesized, stale history is labelled, and each sparkline opens its historical detail dialog. Aggregate cards do not invent a cross-panel history.

Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px, including inline trends, expansion, missing history, themes, toolbar targets, watermark selection/removal and overflow. Desktop and mobile screenshots were reviewed at `f03-polish/trends-1440.png` and `f03-polish/trends-360.png` in the external preview directory. Live data and screen-reader verification remain outstanding.

### F03 dashboard composition review

The dashboard now leads with a compact KPI row, followed by responsive metric groups. Supporting readings are in expandable sections. Selected-panel trends remain inline, with optional detailed charts. The title toolbar uses lightly tinted controls. The status line identifies the selected scope and distinguishes the check time from the latest historical sample. Capacity badges use fresh capacity readings.

The four supplied HCM ribbon wallpapers are bundled as optimized JPEGs. Light mode uses Pearl and Dark mode uses Graphite, with portrait artwork on mobile and landscape artwork on desktop. Appearance can override the wallpaper locally or adjust its opacity. Brightness, tint and glass controls remain available.

The final embedded-asset Go suite passed in 148.995s. `go vet ./...`, Node syntax checks, UI structure checks and `git diff --check` passed. Browser checks also verified expanded historical charts and local watermark replacement.

Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px. New previews are in the external `f03-redesign` directory. Desktop and phone screenshots were visually reviewed. No live integration or screen-reader verification was performed. F04 awaits Owner design acceptance.

### HCM wallpaper contrast refinement

Cyber Grid remains off by default. Wallpaper opacity defaults to 12%, with a 25% maximum. Glass transparency defaults to 3% and is adjustable up to 12%. Existing preferences are retained within these limits. Card labels use stronger text contrast. Synthetic browser checks passed in both themes, including at maximum glass transparency against black and white backdrops, with a minimum 4.5:1 card text contrast. The dashboard layout is unchanged.

### F03 final Owner acceptance

The Owner accepted the dashboard layout and appearance. The full Go suite passed in 177.323s, followed by `go vet ./...` and `gofmt -l` with no differences. JavaScript syntax, UI structure and Edge browser checks passed at 360, 768, 1024, 1440 and 1920px. Light/Dark card text contrast passed 4.5:1 against black and white backdrops at maximum permitted glass transparency. Both Git diff checks passed.

All four JPEG wallpapers decoded successfully and are served by the embedded console test. Desktop images are 1672 × 941 and mobile images are 941 × 1672. Synthetic preview screenshots are stored externally in `f03-final`. Manual screen-reader review, independent security review, native Linux/container validation, race detection, power-loss durability, performance and live Telegram/3X-UI interoperability remain release gates. F04 has not started.

### F04 VPN management — design review pending

F04 adds lazy-loaded VPN workspaces for groups, panels, inbounds and clients. The accepted Overview and navigation remain unchanged. Groups use protected capacity summaries and advisory previews; panels reuse configuration, allocation, synchronization, health and emergency controls. Inbound controls affect HCM allocation, not remote inbound configuration. Client search uses a bounded, redacted catalog scoped to a panel and inbound. Credential reveal requires keys and panels permissions. Manual issuance uses the existing protected preview/confirmation flow.

The visual refinement uses compact panel cards, capacity bars, bounded historical CPU/RAM sparklines when monitoring data exists, responsive inbound tables/cards and client search with a mobile filter sheet. Client cards open details. No metrics are generated for missing history. Configured enablement and observed connectivity are separate.

Synthetic Edge previews are saved outside the repository in `f04-refined` for all four pages at 360 and 1440px. Browser checks cover 360, 768, 1024, 1440 and 1920px, light/dark card contrast, overflow, filters, dialogs and revoked navigation. Run `node console-vpn-browser-check.mjs` from `migration/go-prototype` with `CONSOLE_BROWSER` and `CONSOLE_PREVIEWS` set.

The latest compact-card review uses the external `f04-compact` previews. Group cards show country flags and an accessible overflow menu for confirmed actions. Inbound and client cards open detail drawers directly. Density preferences control spacing without scaling text, and mobile filters use a bottom sheet with 44px touch targets. Browser checks also exercise density changes, group menus and inbound detail opening.

The focused panel/client and capacity/allocation Go tests passed. The full Go suite passed in 166.999s in an authorized local environment, followed by `go vet ./...`. The first restricted Windows run failed restore tests with hard-link access denied. No restore assertions were changed. Schema remains v24. Live panel integration, independent security review, Linux durability and full manual accessibility review remain release gates. F04 awaits Owner design review and has no checkpoint yet.

### F04 compact management toolbar — shared pattern for F05–F10

The Owner's compact toolbar reference informs the F04 layout. `management-ui.js` and `management-ui.css` provide the mandatory shared management-page pattern for F05–F10. `PageToolbar` groups titles and primary actions, `ViewSwitcher` offers accessible Cards/List segments, `CompactActionBar` groups relevant status and view controls, `FilterToolbar` provides contextual search and filters, and `OverflowMenu` holds secondary actions. Use only controls relevant to the page. Keep destructive confirmations and server-side authorization in the calling workflow. Use existing page accents, themes, density preferences and mobile touch targets. Sidebar and dashboard layouts remain unchanged.

Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px, including themes, filters, dialogs, revoked navigation and overflow. Node syntax and Git diff checks passed. Desktop and mobile previews are in the external `f04-toolbar` directory under `C:\\Users\\heinh\\Documents\\Codex\\work-go-phase-e\\previews`. F04 remains pending Owner design acceptance.

### F04 narrow-screen density

At widths up to 480px, shared primary add actions use labelled 44px icon buttons beside the title and refresh control. Management cards use tighter spacing and natural height, with group capacity and connection information on the same line when space permits. Density preferences remain effective. Desktop styling is unchanged. Synthetic Edge checks passed at all five viewport widths, including themes, density, filters, dialogs and overflow. Updated previews are in the external `f04-density` directory. Owner design acceptance remains pending.

### F04 Owner design acceptance and country catalog

The Owner accepted the toolbar and card design. The country selector now searches names and ISO alpha-2 codes across 249 countries and territories. Country flags are local SVGs from [flag-icons v7.5.0](https://github.com/lipis/flag-icons/tree/7aa5b2bdddd570ece62c812c0cb588ccdc099e2e), with the MIT license in `go-prototype/console-ui/flags/LICENSE`. The embedded console serves these assets without external requests. Existing unknown codes remain visible as text and can be retained when editing.

`node console-country-check.mjs` verifies unique codes, corresponding local SVGs and absence of scripts, event handlers and external references. The synthetic Edge check verifies country search and flag loading alongside the existing F04 layout, permissions and interaction checks.

F04 local acceptance passed. The full Go suite passed in 168.803s, followed by `go vet ./...`, `gofmt` and `git diff --check`. Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px. The accepted toolbar, cards and sidebar remain in place. Independent security review, manual screen-reader review, Linux/container durability, race detection, performance and live interoperability remain release gates. F05 has not started.

### Global Compact Card Design System - Owner review

The shared `compact-card.js` and `compact-card.css` primitives define card surfaces, headers, bodies, footers, inline metadata and status badges. Existing Overview, VPN and Shop/Finance views use these primitives while retaining their established layouts and behavior. Cards use page accents, theme-aware tints and existing density preferences. Existing charts and capacity indicators remain data-driven.

Use the shared primitives and management toolbar for all remaining Phase F modules. Keep card content compact, preserve accessible controls, and reserve charts for verified data. Existing backend permissions and schema v24 remain unchanged by this design refinement.

Synthetic Edge previews are available outside the repository in `previews/f03-global-cards`, `previews/f04-global-cards`, and `previews/f05-compact`. Dashboard and VPN browser checks passed at five widths. Shop/Finance checks passed at 360, 768, 1024, 1440 and 1920px in Light and Dark modes, including detail dialogs and overflow checks. Owner visual review is pending. No F06 work or checkpoint has started.

### F05 implementation review

Shop/Finance uses lazy-loaded views and protected, bounded management projections. Payment account changes require recent verification, Origin and CSRF checks; QR images are validated and re-encoded. Top-up proofs are resolved server-side from stored file IDs. Existing financial services handle wallet adjustments, top-up decisions, issuance and renewal. Ledger totals are derived from stored ledger entries.

The full Go suite passed in 187.468s and go vet and gofmt checks passed before the final frontend-only card refinement. The focused synthetic shop contract test passed, including payment account creation, deletion, audit, CSRF and recent verification. Final Owner acceptance remains pending. Group-plan-specific redeem batch creation and richer renewal consent/offer preview contracts are not implemented; existing backend capabilities must not be presented as supporting them. Manual accessibility review, independent security review, Linux/container durability, race detection, performance and live interoperability remain release gates.

### Global compact header and toolbar refinement

The shared header uses a 50px row, an existing temporary navigation mark, a breadcrumb on desktop, and compact notification, stop-status and profile controls. Stop status remains unknown until the authorized health endpoint returns a boolean. No permanent logo has been selected.

Overview and management pages share title-toolbar primitives. Search expands on demand, primary actions retain accessible names, and the Cards/List switcher remains beside the updated timestamp. Mobile action targets remain at least 44px. Existing themes, density preferences, wallpaper, sidebar and permissions are preserved.

Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px for the dashboard, VPN and Shop/Finance views, including search, status states, navigation and overflow. Light/Dark desktop and mobile screenshots are saved outside the repository in the global-toolbar preview directory. Manual screen-reader and Owner visual review remain pending. No backend or schema change is part of this toolbar refinement.

### F05 final implementation — Owner acceptance pending

The Owner approved the global compact card and toolbar design. Shop/Finance retains the shared cards, responsive toolbar, themes, density and permission checks. The header includes a read-only Emergency Stop detail dialog and distinguishes unknown status.

Group-specific redeem batches use the existing group binding and allocation path. Creation is idempotent, creates five single-use codes and records the acting account in redeem history. Capacity is checked at redemption; creation does not reserve capacity or switch groups.

Renewal review displays the current and resulting limits, expiry and MMK charge. A short-lived session-bound signed review is revalidated against fresh remote evidence before the existing atomic financial workflow runs. Changed terms require a new preview. Add, replace and keep policies are supported. Existing unlimited values can be kept; finite plans cannot grant new unlimited service without an approved pricing policy. Per-key consent is customer-owned through the existing Telegram/mini API flow. The console shows consent history and can suspend a mandate with verification; customers retain the right to revoke it. Recurring new-key purchases remain excluded.

Synthetic F05 contract tests cover concurrent batch replay, changed requests, authentication, Origin, CSRF, recent verification, denied permissions, stale renewal reviews, duplicate approval and wallet integrity. Synthetic Edge checks cover Shop/Finance, VPN and Overview at 360, 768, 1024, 1440 and 1920px, including Light/Dark, dialog flows and overflow. Preview screenshots are stored outside the repository under the f05-final directory. Manual screen-reader review remains pending.

The planned Legal & Compliance release gate includes review of terms, privacy and data retention, payment and refund disclosures, customer consent, and applicable jurisdictional obligations. It remains a release gate for later implementation and review.

Schema remains v24. No F05 checkpoint is created until Owner acceptance. Independent security review, Linux/container durability, race detection, performance and live interoperability remain mandatory release gates. No F06 work is authorized.

Final verification: the complete Go suite passed against the final embedded assets in 184.884s. Go vet, Go formatting, JavaScript syntax, Git diff checks and the changed-file sensitive-name/credential-pattern scan passed. Synthetic Edge checks passed for Overview, VPN and Shop/Finance at all five required widths. The Shop/Finance browser harness also exercised redeem creation, renewal review and Emergency Stop details. These checks use synthetic data and do not establish live interoperability or replace independent security review.

### F05 final verification — Owner acceptance pending

The Owner approved the global CompactMetricGrid, Compact Card and Toolbar systems. Overview and Transactions use the shared metric grid. Ledger credits and debits use equal-width semantic cards. Pending and failed operations are separate, and incomplete capacity snapshots remain unavailable. Finance and Operations sit side by side when space permits.

Group-bound redeem batches use the existing allocation path, with idempotent creation and capacity checked at redemption. Renewal preview binds the displayed terms to the session and revalidates them before charging. Per-key consent details show policies, limits and triggers. Authorized staff can suspend or revoke an existing renewal authorization with recent verification, CSRF, Origin checks and an audit entry. Only the customer can provide fresh consent. No recurring new-key purchases are enabled.

Final full Go suite with newly generated synthetic Python fixtures passed in 173.258s. The focused F05 contract test passed, including key-bound revocation, CSRF rejection, duplicate rejection and audit persistence. Go vet and gofmt checks passed. JavaScript syntax checks passed. Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px for Overview, VPN and Shop/Finance, including Light/Dark, overflow, accessible names and interaction structure. The final Shop/Finance browser check was repeated after the revocation control change. The revocation API was verified by Go tests; the browser harness did not exercise that specific button. Previews are stored externally in `f05-acceptance`.

F09 visual backlog includes desktop summary-card widths, mobile metric alignment, singular/plural labels and Transaction card title hierarchy.

Legal & Compliance remains a mandatory later release gate covering terms, privacy and retention, payment and refund disclosures, consent and applicable jurisdictional obligations. Independent security review, manual screen-reader review, Linux/container durability, race detection, performance and live interoperability remain mandatory release gates. Schema remains v24. No F05 checkpoint until Owner acceptance. F06 has not started.

### F05 financial record hierarchy refinement

Orders, Renewals, Top-ups, Transactions and Wallet now lead with the stored customer display name and prominent MMK amount. Record IDs remain secondary, statuses use existing badges, and dates are displayed consistently. Missing names and amounts are labelled unavailable. Cards continue to open the existing authorized drawers. The shared cards, metric grid and toolbar remain in use.

Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px in Light/Dark, including hierarchy, contrast, drawer opening and overflow. Desktop and mobile screenshots are in the external `f05-record-hierarchy` directory. The full Go suite with synthetic fixtures passed in 169.480s, and go vet and Git diff checks passed. No backend or schema changes were made for this refinement. F05 remains pending Owner acceptance.

### F05 accepted — local checkpoint

The Owner accepted the F05 financial record hierarchy and all Global Compact UI systems. Group-bound redeem creation, signed renewal preview and per-key consent suspension/revocation are implemented and verified using synthetic fixtures. Customer consent remains customer-owned. No new unlimited pricing policy or recurring purchase functionality was introduced.

The final focused browser check also exercised confirmation, reauthentication and per-key revocation. The latest full Go suite passed in 169.480s with synthetic fixtures, followed by go vet and Git diff checks. The browser-only test was extended afterward and passed. Schema remains v24.

F05 local acceptance is complete. Legal & Compliance, independent security review, manual screen-reader review, Linux/container durability, race detection, performance and live interoperability remain release gates. F06 has not started.


### F06 - Operations and Notifications (initial v24 evidence)

Implemented compact Operations, Recovery, Audit History, Allocation History and Notifications views using the existing E+11 authorization and recovery endpoints. Operation details show recorded review/evidence history; controlled retry is offered only for an open, unstarted operation and still requires server-side checks, confirmation and recent verification. Unknown remote outcomes are never retried as new provisioning. Reconciliation compares the recorded target. Allocation reads do not mutate reservations or keys.

The shared CompactUnderlineTabs component shows all authorized sections on desktop. On mobile Operations and Recovery remain visible and secondary sections move into More, which identifies the selected section. Shared DataFreshnessIndicator combines refresh with accessible freshness information, including the last successful refresh and source observation when supplied. Overview, VPN, Shop and Operations use it. On mobile the refresh action is available in its disclosure. Status labels distinguish unknown, failed and reconciliation states.

Added a permission-protected, read-only recovery audit search with cursor pagination and redacted evidence. Operation search supports bounded server-side queries and optional customer display names. Notification links are resolved from structured records and checked against existing operations; raw message bodies, credentials and subscription links are not returned.

Limitations: notification read/unread markers are local to the current browser session and the bell counts the most recent 50 delivery records. No durable per-admin notification inbox or global audit aggregation was added to schema v24. The audit view covers recovery history; other audit records retain their existing owning workflows. Unlinked notifications remain unlinked. External Telegram delivery can be ambiguous. Manual screen-reader and live integration verification remain pending.

Verification: focused F06/recovery Go tests passed three times with synthetic fixtures. Full Go suite passed in 176.854s. Go vet, changed-file gofmt, JavaScript syntax, Git diff checks and changed-file sensitive-pattern review passed. Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px in Light/Dark for Operations, including contrast, overflow, review verification, notification read/unread, linked operations, allocation, revoked navigation and mobile More navigation. Overview, VPN and Shop browser regressions also passed. Desktop/mobile previews are stored locally in the external f06 preview directory.

This initial v24 evidence predates the approved v25 migration and final acceptance below.


### F06 complete — Owner accepted, schema v25

Owner approved additive shop schema v25 for `console_notification_reads` and `capacity_reservation_events`. The migration is transactional, fingerprint registered and forward-compatible with v24 encrypted archives. Per-admin read markers use a unique account/source/reference key. The unread count covers all authorized delivery records, independently of delivery status. Notification writes require a live session, exact Origin and CSRF.

Reservation insert and state-change triggers record lifecycle transitions in the same transaction as the reservation. Existing reservations receive no invented past events. The protected history includes group, panel, inbound and authorized operation links. Restore suppresses these triggers only inside its exclusive copy transaction and restores their verified definitions before commit, so copying does not manufacture events. A failed transaction rolls back the trigger changes as well.

The Operations UI now shows recorded top-up, reservation and notification evidence, personal read controls and the reservation history. The audit view aggregates authorized operational sources with search and source/actor filters. It selects redacted fields only. Missing historical evidence remains unavailable. Existing recovery, financial and Emergency Stop controls are unchanged.

Verification with synthetic fixtures: focused F06/recovery tests passed three times, including v24-to-v25 migration, repeated migration, read isolation with 65 notices, transactional event rollback, encrypted v24/v25 restore and audit redaction. A separate subprocess termination test passed three times, verifying rollback and migration after interruption. Full Go suite passed in 214.751s before addition of the subprocess-only test. Go vet, gofmt, JavaScript syntax and diff checks passed. Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px in Light/Dark. Previews are outside the repository in `previews/f06-v25`.

Legal & Compliance, independent security review, manual screen-reader review, Linux/container durability, race detection, performance and live interoperability remain mandatory release gates. Telegram delivery can remain ambiguous after a lost response.

Capacity verification for final acceptance: panel and inbound limits remain independently configurable through the existing Capacity & warnings / Capacity controls and protected API routes. Defaults are 85 and 8. TestCapacityManagementAPIRequiresPermissionCSRFAndAudits verifies custom panel and inbound limits, lowered limits without client deletion, permission/CSRF enforcement and audit records. TestCapacityStaleUnavailableAndLoweredLimitsFailClosed covers safety under lowered or unavailable capacity. No capacity defaults were hardcoded into the new history UI.

Owner accepted F06 and schema v25. The local checkpoint records this implementation. No F07 work, push, merge or deployment is authorized.


## F07 — System, Security and Communication (in progress)

Owner approved additive shop schema v26 for account profiles and general settings. The v25-to-v26 migration runs transactionally, checks the registered fingerprint and integrity, and is included in the version-aware restore path. Tests cover rollback on interruption, repeat migration, profile isolation, image type/size validation, owner permissions, Origin/CSRF, and encrypted v25/v26 archive staging and migration with synthetic fixtures. Existing v25 records are retained.

The console now includes owner-managed accounts and granular permissions, Telegram linking, personal profile/password, TOTP and session controls, security history, template editing with placeholder validation and preview, and a read-only support inbox. Sensitive actions use existing session verification and server-side permissions. Profile uploads accept bounded PNG/JPEG images and store a re-encoded PNG. The CompactSettingsList uses grouped rows, 17px headings, action-specific icons, responsive columns and 44px touch targets. Existing theme and density controls remain in use.

The previous 30-day display was an unconnected proposed setting, not the existing backup policy. The existing Python scheduler defines 15-minute snapshots with three slots and daily UTC snapshots with seven slots, nominally 06:30 Asia/Yangon. No scheduler, retention or delivery behavior was changed. The console now presents the existing policy read-only and reports delivery status unavailable. The v26 backup columns are unused by the scheduler and cannot be changed through the settings API.

Backup history lists recognized encrypted archives in the configured directory. Owner verification checks encryption, manifest hashes and registered schema declarations. It does not perform a live restore or establish Telegram delivery. Restore remains a privileged, offline operator workflow. The console does not send support replies or change bot credentials. An attempted live-send support endpoint was rejected by automated security review because the task permits mock integrations only. No external requests were made. Any future live messaging integration requires separate authorization and review. An attempted schema rewrite was also rejected because replacing a verified fingerprint could compromise restore compatibility. The existing v26 fingerprint was retained.

Synthetic browser checks cover 360, 768, 1024, 1440 and 1920px, Light and Dark, navigation and horizontal overflow. Desktop and mobile screenshots are in the local external f07 preview directory. Focused system tests, JavaScript syntax, gofmt, go vet and diff checks passed. Full Go verification is being recorded separately after the final changes.

F07 remains unaccepted pending owner review and completion of the outstanding communication, backup delivery/restore UI and live deployment decisions. Independent security review, manual accessibility review, Linux/container durability, race detection, performance, Legal & Compliance and live interoperability remain release gates. No checkpoint, push, deployment or F08 work is authorized.

### F07 current-source preview verification

The current Settings route renders `CompactSettingsList`: two grouped sections on desktop and one column on mobile, with action icons, chevrons and 44px rows. A fresh browser profile and no-store local responses were used. The browser check asserts the actual compact group and row elements. New screenshots are in the external `previews/f07-current-source` directory. The earlier preview may have been stale; the current source and freshly rendered UI show no layout regression. The specific preview originally viewed by the Owner was not available for comparison.

Final full Go suite passed in 174.586s (`go test -v -count=1 -timeout=15m ./...`). An earlier uninstrumented rerun timed out after 11 minutes; a subsequent full run passed. Focused system tests passed after the final verification concurrency bound. Synthetic browser checks passed at all five widths in Light/Dark. No checkpoint or deployment was created.

### F07 final verification and remaining acceptance items

The final Go implementation passed the full suite (`go test -v -count=1 -timeout=15m ./...`, 196.020s). Subsequent changes were limited to additional synthetic tests. `go test -run '^TestSystem' -count=1 -timeout=5m -v .` passed in 10.101s, including account creation/deactivation, revoked sessions, image bounds, local Owner delivery-receipt isolation, atomic/repeated migration, and encrypted v25/v26 journaled restores. `go vet ./...`, gofmt, JavaScript syntax and Git diff checks passed. The restricted Windows test environment initially denied a hard link; the same restore test passed with normal filesystem permissions.

A normal restore retains the local Owner login identity and now retains that Owner's profile as well. Other archived account profiles remain part of the restored shop data. Backup delivery displays only the linked Owner's locally recorded receipt timestamps, when available. These timestamps do not establish current Telegram delivery or scheduler health. The original Python scheduler policy remains 15-minute snapshots with three slots and daily snapshots at 06:30 Asia/Yangon with seven slots. No retention behavior changed.

Fresh synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px in Light/Dark. Current-source screenshots are in the local `previews/f07-final` directory outside the repository.

F07 still needs Owner review. The console provides a read-only support inbox and bot configuration status; bot credential changes and live support replies are not available in the console. Automated security review rejected the proposed live support-send endpoint because only mock integrations were authorized. Restore remains a privileged offline workflow with archive verification in the console; browser-triggered restore is not implemented. These are acceptance gaps if interactive support replies, bot configuration changes or browser restore are required. No live integrations were contacted.

No F07 checkpoint was created. Independent security and manual accessibility reviews, Linux/container durability, race detection, performance, Legal & Compliance and live interoperability remain release gates. No push, deployment or F08 work was performed.


### F07 — Owner-approved functional follow-up

Owner approved the visual design and authorized web support replies and offline restore guidance. The support reply form sends text only, requires support permission, Origin/CSRF and recent verification, and uses the shared durable attribution and duplicate-send workflow. Arbitrary browser uploads and Telegram file IDs are not accepted. An ambiguous send is recorded as unconfirmed and is not automatically retried. An identical unconfirmed web reply cannot be resubmitted as a new operation. A lost Telegram response can still leave delivery uncertain.

The backup screen provides offline restore guidance and continues to verify archives without replacing live databases.

Bot configuration persistence and encrypted, write-only token changes need an Owner decision on a new schema migration. No schema change beyond v26 has been made. Existing server-managed credentials remain undisclosed.

### Phase G — Disaster Recovery extension (approved roadmap)

Plan encrypted off-site cloud backups with optional S3-compatible storage. Evaluate continuous SQLite replication, coordinated database recovery and integrity verification, replication health and failure alerts, and recovery drills. Preserve the existing Telegram and local backup schedules. This is a roadmap entry only. No Phase G implementation is authorized in F07.


#### Follow-up verification

The existing Telegram support regression and new web support tests passed. The web test passed three times using a local mock, covering permission revocation, CSRF/Origin, invalid attachment input, duplicate request IDs and uncertain delivery without resend. `go vet ./...`, gofmt, JavaScript syntax and Git diff checks passed. Fresh synthetic Edge checks passed at all five widths in Light/Dark. No real Telegram requests were made.

The earlier full Go suite predates the support workflow changes. Run the full suite after the remaining bot-settings decision and implementation. The F07 checkpoint remains pending Owner acceptance.


### F07 — v27 credential settings approved

Owner approved additive shop schema v27. The migration adds `console_bot_settings` without rewriting v26 records and registers the new fingerprint for encrypted restore. The Owner-only settings endpoint requires exact Origin, CSRF and recent password/2FA verification. New credentials are checked with Telegram getMe before they are encrypted with the application Fernet key. Failed validation leaves the previous settings intact. API responses and audit records contain no token or ciphertext. The editor never prepopulates a token.

Reminder interval and low-quota threshold are validated and persisted with a revision check. Changes are staged and take effect at the next service restart. The existing environment token remains the fallback when no stored credential exists. The bot enable switch remains server-managed. No automatic restart is performed.

An offline restore restores the archived bot settings too. A pre-v27 archive has no stored bot credential and will use the server-managed fallback on restart. Operators should review the restored configuration before starting services and keep the encryption key with the recovery material. No production migration or live Telegram validation was performed.


#### v27 verification

Synthetic v26-to-v27 migration, rollback, repeat migration, encrypted v26/v27 journaled restore, credential validation and protected settings tests passed. Local mock getMe tests covered valid, invalid and incomplete responses. The full Go suite passed in 268.231s (`go test -v -count=1 -timeout=15m ./...`); go vet, gofmt, JavaScript syntax and Git diff checks passed. Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px in Light/Dark, including the blank masked token editor. No live Telegram requests or production migration occurred.

F07 is ready for Owner review. No checkpoint has been created. Independent security and accessibility review, Linux/container durability, race detection, performance, Legal & Compliance and live interoperability remain release gates.


### F07 final acceptance review

The final review confirmed authorized, attributed text replies with duplicate and uncertain-delivery protection; privileged offline restore with archive verification and explicit confirmation; unchanged 15-minute/three-slot and daily 06:30 Asia/Yangon/seven-slot backup policy; and validated, encrypted bot credentials activated on service restart. The Phase G Disaster Recovery extension is recorded as future work. Legal & Compliance remains a mandatory release gate.

The v27 synthetic migration and encrypted restore tests, full Go suite, vet, formatting, JavaScript and responsive browser checks passed as recorded above. F07 is accepted for the local checkpoint. Independent security and accessibility review, Linux/container durability, race detection, performance and live interoperability remain release gates.

### F08 â€” Customer Telegram Mini App, local implementation

F08 is ready for Owner design review. Schema remains v27. The mobile-first customer interface includes Home, Shop, My Keys, Wallet and Profile navigation, with renewal, redeem and support flows within those pages. Burmese and English, Telegram/system and manual themes are supported. Customer identity comes from verified Telegram initData. The session exchange rejects replayed assertions; mutations require the configured Origin and a session CSRF token. Sensitive responses are not cached or stored in browser storage.

Shop selection uses existing group capacity and allocation services. Checkout retains the existing wallet, idempotency and provisioning workflow, including the awaiting-admin state when applicable. Renewal previews require confirmation and reuse existing per-key consent and revocation. Keys are scoped to the authenticated Telegram ID. Payment proof and support images accept bounded PNG/JPEG input, are decoded and re-encoded, and are encrypted in existing storage. No schema migration or production integration was performed.

The Mini App is served at /mini/. Configure the existing Telegram bot credentials and the exact HTTPS MINI_APP_ORIGIN, and route /api/mini/ to the application using the updated deploy/mini-app-nginx.conf.template. The signed Telegram assertion has a limited lifetime and is single-use; reopen the Mini App from Telegram if a fresh session is needed.

Verification used synthetic databases, mock integrations and a local Edge browser. Focused Mini App tests passed in 7.291s. The full Go suite passed in 225.698s and go vet passed. JavaScript syntax, gofmt and git diff --check passed. Browser checks passed at 360, 768 and 1440px in Light/Dark, including navigation. Local desktop and mobile screenshots are saved outside the repository in previews/f08. Browser checks used a mock Telegram environment.

Owner acceptance and a local checkpoint remain pending. Independent security and manual accessibility review, Linux/container durability, race detection, performance, live Telegram/3X-UI interoperability, Legal & Compliance and Phase G disaster recovery remain release gates. No push, deployment or F09 work was performed.


### F08 — Owner-requested visual refinement

Added Classic Pearl, Midnight Aurora and default Soft Indigo presets using shared tokens across customer screens. Profile > Appearance persists the design, theme and language locally. System follows Telegram or the device preference. The Home screen now uses a compact wallet card, four quick actions, country flags when a group assignment exists, verified key status and usage, and direct key details. The Mini App title is corrected to HCM VPN Service.

The read-only key summary includes the assigned group country code. No schema change or financial behavior change was made. Focused Mini App Go tests passed in 5.858s, and go vet, gofmt, JavaScript syntax and Git diff checks passed. Synthetic Edge checks passed at 360, 768 and 1440px for all three presets and Light/Dark, including saved appearance preferences and navigation. Twelve Home screenshots are in the external local previews/f08-presets directory.

Visual acceptance remains pending. The earlier full Go suite passed before this refinement; focused tests cover the changed Go path. Live Telegram/3X-UI interoperability, independent security and accessibility review, Linux/container durability, race detection, performance, Legal & Compliance and Phase G disaster recovery remain release gates. No checkpoint, push, deployment or F09 work was performed.


### F08 — Final visual polish

Owner approved the three presets. Refined Myanmar line spacing, quick-action alignment, key-card metadata, the compact View All Keys link and bottom navigation. Soft Indigo remains the default. No schema or backend changes were made in this polish.

Synthetic Edge checks passed at 360, 768 and 1440px for all presets and Light/Dark, including appearance persistence after reload, Home, Shop, My Keys, Wallet, Profile and the Support dialog. JavaScript syntax and git diff --check passed. Updated screenshots are in the external previews/f08-polished directory. The previous focused Go and vet results remain applicable to the unchanged backend.

Final Owner review remains pending. Existing production release gates remain open. No commit, push, deployment or F09 work was performed.


### F08 — Per-key auto-renewal toggle

Customer key cards now show a compact server-backed consent switch. Enabling opens the existing plan, price, limits, trigger and consent form. Disabling revokes that key's consent immediately. The interface reloads the authenticated state after changes and displays unavailable when it cannot verify state. No purchase mandate or new key is created by the toggle.

Synthetic browser checks verified default OFF, consent, displayed price, ON after reload, revocation and OFF across the three presets and Light/Dark themes at 360, 768 and 1440px. Focused Go tests passed for consent ownership and idempotency, renewal charge deduplication, and insufficient-wallet handling without a charge or remote update. JavaScript syntax and formatting checks passed. Schema remains v27. Owner acceptance and the F08 checkpoint remain pending.


### F08 — Compact customer key cards

Home and My Keys share the compact card with country flag, verified status, order ID for purchased keys or key ID for other keys, usage percentage, expiry date, auto-renewal switch and a details row. The key list loads remote usage in a bounded background pool. Missing observations remain unknown.

Focused Mini App Go tests, vet, formatting, JavaScript syntax and Git diff checks passed. Synthetic browser checks passed at 360, 768 and 1440px across three presets and Light/Dark. Updated screenshots are in the external previews/f08-compact directory. Owner acceptance remains pending; schema stays v27. No checkpoint was created.


### F08 — Final Owner acceptance

Owner approved Design E (Wallet Integrated), Classic Pearl, Midnight Aurora and Soft Indigo, compact key cards, order metadata and the per-key Auto Renewal toggle. Soft Indigo is the default. Shop schema remains v27.

The final full Go suite passed in 401.069s and go vet passed. Focused Mini App authentication, isolation, checkout/redeem replay and upload tests passed. Focused automation tests passed for consent ownership and idempotency, revocation, renewal duplicate-charge protection and insufficient-wallet handling. Synthetic Edge checks passed at 360, 768 and 1440px with all presets and Light/Dark, including navigation, preference persistence, consent and revocation. JavaScript syntax, gofmt and Git diff checks passed.

The existing checkout can await administrator provisioning. Renewal consent does not immediately charge the wallet; renewal execution retains the existing financial and remote-evidence protections. No live Telegram or 3X-UI integration was contacted. Independent security and accessibility review, Linux/container durability, race detection, performance, live interoperability, Legal & Compliance and Phase G disaster recovery remain release gates. F09 has not started.

### F09 — Visual consistency audit, awaiting Owner review

Baseline c9e46d1cb5b85c93325aa024331bfad8ec70852d, schema v27. No application, backend or schema changes were made for this audit. The accepted CompactSettingsList, underline tabs, KPI cards, Wallet Design E, key cards and customer presets remain unchanged.

Current-source previews were generated in an external local preview directory using Edge and synthetic API responses. Admin captures cover 29 navigation routes at 360 and 1440px in Light/Dark (116 images). Customer captures cover Home, Shop, My Keys, Wallet, Profile, Support and Appearance at the same widths, in all three presets and Light/Dark (84 images). The Admin capture check found no page-level horizontal overflow or missing headings. Mobile menu Escape/focus return and System color-scheme behavior passed in the synthetic browser check.

Findings and proposed refinements for Owner review:
- Long Admin navigation names can be truncated on desktop. Review shorter visible labels with full accessible names or a wrapping treatment.
- The second server-group card can wrap its status badge on narrow screens. Review a consistent header layout that preserves readable labels.
- Health, synchronization, transfer review and feature modules currently show a reserved-workspace placeholder. Make availability explicit; avoid presenting unavailable actions as implemented.
- Admin labels are primarily English while the customer interface includes Burmese and English. Review localization coverage and Myanmar font rendering on actual target devices. Some customer labels remain English.
- Review accessible names for generic dialogs and focus restoration when content is re-rendered. Preserve existing keyboard behavior and 44px mobile targets.

Preview coverage is limited to initial route states and selected customer dialogs. Scoped client/inbound screens need a selected panel in the synthetic environment. Screenshots do not establish full screen-reader, physical-device, contrast or live integration acceptance. No full Go suite was repeated because application source was unchanged. Existing security, accessibility, Linux, live interoperability and other release gates remain open.

Next action: Owner review of the previews and proposed refinements before any major visual changes. No F10 work or checkpoint has been started.

### F09 — Compact status bar and bottom sheet

Owner approved the compact status design. Operations now displays the four authorized overview counts inline on desktop, with Cards/List beside the tabs. On mobile, Status opens a named native modal bottom sheet with all four counts. Failed and reconciliation counts have distinct visible symbols as well as color. Missing counts remain unavailable. The shared components are in console-ui/compact-status.js and compact-status.css.

Synthetic Edge checks passed at 360, 768, 1024, 1440 and 1920px in Light/Dark, including four count labels, page overflow, 44px mobile trigger, modal focus and Escape/focus restoration. Tablet navigation uses More when the sidebar leaves insufficient width. Session refresh can replace the trigger, so focus restoration also handles the replacement control. Fresh previews are in the external f09-audit directory (status-*.png and status-sheet-*.png).

Schema remains v27. No backend contracts or business logic changed. Owner visual acceptance remains pending. Independent accessibility and production release gates remain open. No checkpoint or F10 work was started.


### F09 — Shared layouts and desktop refinement, awaiting Owner review

Owner approved the shared visual boards and Compact/Comfortable/Spacious density options. The implementation preserves the sidebar, original routes and tabs, HCM branding and wallpapers. Desktop uses adaptive card grids, two-column settings when the content area is wide enough, inline status summaries, compact toolbars and side drawers. Narrow layouts retain sheets and touch targets. Density defaults to Compact and is stored in the existing browser preference mechanism; legacy choices are mapped on first use. Font size and zoom are unchanged.

Shared CompactRecord/CompactFacts, CompactTimeline, CompactSettingsList, CompactMetricGrid, toolbar and status components are used across the management screens. Customer Shop, Wallet, Profile, Appearance and Support use compact layouts, with the approved Home/Key designs retained. Desktop profile rows and preset previews adapt to wider screens. The profile icon and row sizing were corrected after visual review.

Health and synchronization show existing observations and link to existing panel management. Transfer Review uses protected preview, local review decisions and read-only reconciliation with confirmation and recent verification. No remote transfer execution is available. Feature Modules links to permission-visible screens; independent module switching has no verified UI contract and remains unavailable. Missing observations remain unavailable. No backend or schema changes were made; schema remains v27.

Verification used isolated synthetic responses in Edge. The Admin audit checked 29 routes at 360, 768, 1024, 1440 and 1920px in Light/Dark (290 checks, zero page overflow or missing headings). Screenshots cover all routes at 360/768/1440px and representative routes at 1024/1920px. Customer navigation and overflow checks passed at all five widths with all three presets and Light/Dark; fresh mobile/desktop screenshots cover seven screens. Status-sheet counts, 44px trigger, Escape/focus restoration, revoked permissions, expired session and density persistence after reload passed. Protected transfer review confirmation, reauthentication, decision and reconciliation passed against the synthetic service.

Final JavaScript syntax checks passed. Focused Go console/Mini App regression tests passed in 7.060s. Git diff --check passed with the existing Windows line-ending warning. Browser checks cover structure and interaction; independent screen-reader, physical-device and full accessibility/security review remain release gates. No live panel or Telegram service was contacted.

Local preview folders: f09-desktop, f09-desktop-representative and f09-workspace-final under the external Codex previews directory. The final transfer/features previews are in f09-workspace-final. Logs and audit JSON are retained alongside the local preview harness. Owner visual acceptance is the next action. No F09 checkpoint, push, deployment or F10 work has been performed.

### F09-A — Global Overview, awaiting Owner visual review

Overview now uses scoped All Servers, Server Group and Individual Panel selection. Compact headline cards, client/capacity breakdown, country group summaries, server health and global finance/operations summaries use the existing protected APIs. Clickable rows and values use theme surfaces and permission-visible destinations. The mobile scope control occupies its own row. Capacity breakdown distinguishes actual clients, reservations and configured/effective limits. Group health is shown only with complete fresh observations. VPN panel host readings are identified separately from unavailable HCM host metrics. No historical samples are synthesized.

Changed console-ui/dashboard.js, console-ui/dashboard.css, console-ui/overview-data.js and overview-data.test.mjs for this substep. No backend or schema changes; schema remains v27. Missing, stale or incomplete observations remain unavailable. Panel free capacity is a capacity measure, not a promise of allocation eligibility.

Verification used synthetic responses. node --test overview-data.test.mjs passed 3 tests covering scope, reservations, missing/stale evidence and zero states. JavaScript syntax checks passed. Focused Go dashboard, console foundation and capacity tests passed in 15.002s. Edge checks at 360, 768 and 1440px in Light/Dark passed scope changes, metric counts and page overflow checks. Six current-source screenshots are in the local external previews/f09-a directory. Git diff --check passed with the existing Windows line-ending warning.

Owner visual review remains pending. F09-B Spectrum charts, a checkpoint, push and deployment have not been started. Independent accessibility/security review and live integration remain release gates.

### F09-B — Spectrum monitoring, awaiting Owner visual acceptance

Implemented lightweight SVG area charts for CPU, RAM, storage and separate download/upload network series. The Overview for a single panel and the panel detail drawer share the live monitoring view. Panel list CPU/RAM previews reuse stored samples. Chart detail dialogs and range controls use actual observations. The 2m, 15m and 1h ranges use retained detailed samples; 24h uses hourly means and is labelled accordingly. A range requires at least two distinct points spanning 75% of its window with a recent endpoint. Unsupported ranges and missing metrics remain unavailable.

The shared per-panel browser subscription uses the existing protected monitoring and health-history endpoints. Live reads are bounded to one in-flight cycle per panel, every 10 seconds while visible, with history refreshed at most once per minute. It stops on disposal, hidden pages or authorization failure. Values expire at the existing 25-second source freshness boundary. The existing backend monitoring cache, encrypted credentials, HTTPS and IP restrictions remain unchanged. No new persistence or schema migration was introduced; schema stays v27. HCM host metrics have no verified existing source and are explicitly unavailable. Panel agent readings are never presented as HCM host metrics.

Changes for F09-B include console-ui/monitor-series.js, monitor-poll.js, spectrum-chart.js, panel-monitor-view.js, dashboard.js, dashboard.css, vpn.js, icons.js and monitor-series.test.mjs. Desktop clickable rows retain the approved F09-A design with a group chevron and themed hover/focus states.

Verification used synthetic fixtures only. node --test monitor-series.test.mjs overview-data.test.mjs passed 6 tests, including 25-second boundaries, missing values, timestamps, hourly means, shared polling and permission denial. JavaScript syntax and git diff --check passed, with the existing Windows line-ending warning. Edge checks passed at 360, 768 and 1440px in Light/Dark for chart rendering, separate network series, all four ranges, detail dialogs, scope cleanup, stale/missing data and overflow. Panel list and drawer checks passed at 360 and 1440px, including drawer overflow. Fresh previews and synthetic browser harness are retained in the external Codex previews/f09-b and previews/f09-refined directories.

Owner visual acceptance is pending. Live agent interoperability, independent security/accessibility review, physical-device checks and other production release gates remain outstanding. No F09-C, checkpoint, push or deployment was started.

### F09-B — Responsive Panel Management dialog

Replaced the narrow panel management drawer with a native centered modal on desktop and a full-screen, vertically scrolling dialog at mobile widths. Spectrum cards use four equal columns on desktop and two on mobile. Overview contains verified capacity and reservation counts, monitoring and allocation/health state. Configuration, Allocation and Safety tabs reuse the existing protected actions, with availability, removal and panel Emergency Stop controls in Safety. Existing confirmation, reauthentication and audit flows remain in place. The tab list supports arrow keys, Home and End; Escape closes the dialog and focus returns to the originating control, including when session revalidation rebuilds the panel list. Monitoring subscriptions stop when leaving Overview or closing the dialog.

Changed console-ui/vpn.js and console-ui/vpn.css. No backend or schema changes; schema remains v27. Missing health or fresh capacity remains explicitly unavailable. Preview data is synthetic.

Verification: node --test monitor-series.test.mjs overview-data.test.mjs passed 6 tests. JavaScript syntax and Git diff checks passed. The local Edge synthetic browser audit passed Light/Dark at 360, 768 and 1440px, checking four charts, responsive grid columns, no horizontal overflow, keyboard tab navigation, Safety actions, Escape and focus restoration. Screenshots are in the external Codex previews/f09-modal directory (modal-<width>-<theme>.png). The browser audit also rechecked Overview scope, chart ranges, missing and stale states.

Owner visual review is next. Live monitoring interoperability, independent accessibility/security review and physical-device testing remain release gates. No F09-C, checkpoint, push or deployment was started.

### F09-B — Capacity Design E, awaiting Owner review

The Panel Management Overview now shows Clients, Reserved, Available and Limit as four tinted cards on desktop and a 2×2 grid on mobile. The segmented bar and occupied percentage include reservations. Values come from the allocator's fresh capacity response; the displayed limit is the effective panel maximum, with the configured limit explained when different. Missing or stale evidence remains unavailable. Over-capacity and zero-limit cases are handled explicitly.

Changed console-ui/panel-capacity-summary.js, vpn.js, vpn.css, icons.js and panel-capacity-summary.test.mjs. No allocation, backend or schema changes; schema v27 remains unchanged. Spectrum charts and the responsive modal are preserved.

Verification: node --test panel-capacity-summary.test.mjs monitor-series.test.mjs overview-data.test.mjs passed 9 tests. JavaScript syntax and staged/unstaged git diff --check passed with the existing Windows line-ending warning. Synthetic Edge checks passed at 360, 768 and 1440px in Light/Dark, including four metric values, responsive columns, reservation percentage, keyboard navigation, focus restoration and overflow. Fresh previews are in the external Codex previews/f09-capacity-e folder. Owner visual review is next; no checkpoint, push, deployment or F09-C work was performed.

### F09-C — Individual Panel Overview, awaiting Owner acceptance

Owner accepted F09-B, the Responsive Center Modal and Capacity Design E. Panel cards and their history shortcuts now open a panel-specific route. Manage Panel opens the approved separate center modal. The Overview shows panel identity and group, reported client/inbound counts, Design E capacity, Spectrum monitoring, inbound capacity summaries, service/uptime/API/sync details and reported inbound upload/download counters. The Inbounds, Clients, Traffic and Settings tabs are visible but disabled pending F09-D. An existing authorized Inbounds view can be opened with the panel selected.

The view checks panel IDs before using observations. Capacity expires at the allocator's 15-second freshness boundary; missing and disconnected data remains unavailable. Monitoring uses the existing shared per-panel subscription, and visible-page observations refresh on a bounded 15-second schedule. Traffic totals require complete reported inbound counters. No backend, allocation or schema changes; schema remains v27.

Changed console-ui/console.js, vpn.js, vpn.css, panel-monitor-view.js, panel-overview.js, panel-overview-data.js and panel-overview.test.mjs. Synthetic Edge previews are in the external Codex previews/f09-c folder.

Verification: node --test panel-overview.test.mjs panel-capacity-summary.test.mjs monitor-series.test.mjs overview-data.test.mjs passed 13 tests. JavaScript syntax and staged/unstaged diff checks passed with the existing Windows line-ending warning. Synthetic browser checks passed at 360, 768 and 1440px in Light/Dark for navigation, charts, capacity, separate Manage Panel modal and overflow. Live panel and agent interoperability and independent accessibility/security review remain release gates.

Owner visual acceptance is next. F09-D, checkpoint, push and deployment have not been started.

### F09-D — Panel sections, awaiting Owner review

Owner accepted F09-C. Panel Overview now links to Inbounds, Clients, Traffic and Settings. Small screens show Overview, Inbounds, Clients and More, with Traffic and Settings in the accessible disclosure. Deep links retain the selected panel. Client records use the existing per-inbound catalog, with inbound selection, search, status filters, 50-row pagination and Cards/List views. Inbound and client details reuse the existing protected management dialogs. Settings opens the existing Center Modal at Configuration, Allocation or Safety.

Traffic displays verified reported inbound counters. Historical per-inbound VPN traffic is unavailable from the existing contracts; the separate Spectrum history is explicitly labeled panel host network rates, including non-VPN traffic. Missing observations are never synthesized. The client catalog requires both panels and keys permissions and rejects responses for a different panel or inbound. No backend, allocation, financial or schema changes; schema remains v27.

Changed console-ui/console.js, vpn.js, vpn.css, panel-overview.js, panel-monitor-view.js, panel-navigation.js and panel-sections.js. Synthetic Edge verification passed for all five views at 360, 768 and 1440px in Light/Dark (30 previews). Checks covered mobile More, no horizontal overflow, search, pagination, existing detail and settings dialogs, foreign inbound rejection and missing keys permission. Previews are retained in the external Codex previews/f09-d directory.

The 13 focused frontend tests passed. JavaScript syntax and staged/unstaged git diff checks passed with the existing Windows line-ending warning. Existing Go panel-client authorization, capacity management permission/CSRF/audit, and concurrent reservation recovery tests passed in 17.333s. No live integration was contacted. Independent accessibility/security review and live interoperability remain release gates.

Owner visual review is next. No F09-E, commit, push or deployment was started.

### F09-D — Owner visual review refinements

Added a shared selected-panel identity and group header on all five panel pages. Fixed mobile navigation being hidden by global sidebar navigation styles by using a local navigation region. Overview, Inbounds, Clients and More remain visible on narrow screens; More contains Traffic and Settings.

Inbound cards now show compact allocator-backed Clients, Reserved, Available and Limit values and a full-width segmented bar. Expired, incomplete or foreign capacity evidence is unavailable. Client cards show compact usage, inbound and expiry metadata, and separate subscription and connection states. Cards/List and existing protected detail actions remain available.

Traffic separates cumulative VPN inbound upload/download counters from host network rate history. The host chart has time and speed axes, blue download and magenta upload series, and pointer, touch and keyboard sample inspection. Chart updates preserve keyboard focus. The shared monitoring subscription remains bounded.

Changed console-ui/panel-selected-header.js, panel-navigation.js, panel-overview.js, panel-inbound-capacity.js, panel-sections.js, panel-monitor-view.js, spectrum-chart.js, vpn.js, vpn.css and panel-refinements.test.mjs. No backend, allocation or schema changes; schema remains v27.

Verification used synthetic fixtures. 15 focused frontend tests passed, JavaScript syntax and staged/unstaged git diff --check passed (existing Windows line-ending warning). Focused Go panel/capacity/monitor tests passed in 6.090s. Edge passed 30 views at 360, 768 and 1440px in Light/Dark, including visible mobile tabs and More links, no page overflow, search, pagination, permissions, panel isolation, management dialogs and keyboard/touch chart inspection. Screenshots are retained in C:/Users/heinh/Documents/Codex/work-go-phase-e/previews/f09-d-polish.

Owner visual review is next. Live panel/agent interoperability and independent accessibility/security review remain release gates. No F09-E, commit, push or deployment was started.

### F09-D — Final visual polish and data consistency review

All five panel tabs share the selected-panel header, group, scoped health observation and freshness, Refresh and protected Manage Panel controls. Health is shown as stale or unavailable when its verified observation expires. The existing Center Modal and its permission, confirmation and re-authentication flows remain in place.

Inbound cards and lists separate configured enablement from allocator capacity. Capacity includes reservations; the UI marks 80% or more occupied as Nearly full and uses the allocator's full state at the limit. Ineligible or disabled slots are shown as unused and not allocatable, never as free capacity. This display threshold does not change allocation rules. Client cards and lists show independent subscription and connection states, usage, remaining data, expiry and unlimited states. Nonzero usage below 0.1% is labeled <0.1%. Quota exhaustion is shown separately because the catalog's subscription status describes enablement and expiry.

Data consistency findings. Panel client totals count unique identities, while inbound totals count attachments and filtered catalog matches apply to one selected inbound. Panel online count requires unambiguous identity mapping, so inbound online counts cannot generally be summed. Allocator effective panel capacity is bounded by the configured panel limit and eligible inbound limits; per-inbound unused slots do not guarantee a new allocation. Missing or stale evidence stays unavailable.

The dedicated traffic chart retains blue download and magenta upload, adds gridlines, readable axes and sample details, and shows current/latest, sample average and peak. The 24-hour range reports hourly averages and their peak, not instantaneous peaks. Missing intervals remain gaps. VPN inbound counters remain separate from host network rates.

Changed console-ui/panel-selected-header.js, panel-overview.js, panel-overview-data.js, panel-inbound-capacity.js, panel-client-display.js, vpn.js, vpn.css, spectrum-chart.js and panel-monitor-view.js, plus panel-consistency.test.mjs. No backend or schema changes; schema v27 retained. The 8/85 defaults and configurable allocator limits are unchanged.

Verification used synthetic fixtures. Nineteen focused frontend tests passed, JavaScript syntax and staged/unstaged git diff --check passed with the existing Windows line-ending warning. Focused Go panel/capacity/monitor tests passed in 2.415s. Edge passed at 360, 768 and 1440px in Light/Dark for all five tabs, actual List views, More navigation, overflow, long names, search, pagination, protected details, Manage Panel, scope and permissions. The 52 screenshots (30 page, 12 List, 10 opened More) are in C:/Users/heinh/Documents/Codex/work-go-phase-e/previews/f09-d-final. The synthetic fixture uses 55 clients, 1 reservation and a configured 64-slot eligible inbound, plus a disabled inbound with 8 unused slots. The panel configured limit is 85 and the effective limit is 64.

Awaiting final Owner visual review. Live panel/agent interoperability and independent accessibility/security review remain release gates. No F09-E, commit, push or deployment was started.

### F09-D — Owner-directed final corrections

The desktop Clients List now uses fixed column widths, single-line headings, accessible full-name detail controls, compact status badges and usage meters. The action menu opens the existing protected detail view. Mobile defaults to Cards. Panel headers use compact back, refresh and Manage Panel controls, a verified health badge and an accessible information disclosure.

The Traffic chart continues to use the blue download and magenta upload spectra. Live current rates now come exclusively from the fresh panel monitoring response (25-second limit); sample averages and peaks come from the selected historical range. Hourly history uses hourly means and peaks of those means. A historical latest sample can differ from the live rate because the history refresh is bounded separately. Missing or stale live values remain unavailable.

Capacity audit: the allocator computes the effective panel maximum as the smaller of the configured panel limit and the sum of eligible inbound limits. The defaults remain 8 per inbound and 85 per panel. A single eligible inbound at the default cannot produce an effective limit of 64. A configured inbound override of 64 can produce 64; the prior synthetic example used that override, 55 clients and 1 reservation, leaving 8 slots. With the default 8 and 55 existing clients, occupancy is over capacity and availability is zero. Existing clients are retained. No allocator or schema changes were made.

Changed console-ui/vpn.js, vpn.css, panel-selected-header.js, panel-monitor-view.js and spectrum-chart.js, plus panel-refinements.test.mjs and panel-capacity-summary.test.mjs. Schema remains v27. Synthetic browser previews are in C:/Users/heinh/Documents/Codex/f09-d-corrections. Responsive capture checked 360, 768 and 1440px in Light/Dark with no page-level horizontal overflow; desktop List was selected explicitly. Focused frontend tests and syntax and Git diff checks passed before the additional explicit legacy-capacity test; final results follow below.

Awaiting Owner review. No F09-E, commit, push or deployment. Live panel/agent interoperability and independent accessibility/security review remain release gates.

### F09-D — Compact Spectrum clients and Traffic dashboard

Global and selected-panel Clients share compact Spectrum cards, responsive up to three columns, full-name accessible detail controls, independent subscription and connection statuses, inbound and expiry metadata, and usage meters. Normal usage is cyan/blue, at least 80% is amber, and exhausted quota is red. The protected action menu opens existing details and can copy the existing key credential only with keys and panels permission. Renewal is not offered from an unverified client-to-order association.

The client catalog adds a redacted summary of the selected inbound's complete observed client list before search and pagination. Online, offline and unknown counts are separate. Foreign or incomplete summary responses are unavailable. Counts describe inbound attachments, not unique panel identities. Existing permission checks and bounded catalog pagination remain in place.

Traffic now presents cumulative VPN inbound counters separately from host network history. The host card shows fresh live download/upload rates above the gradient chart, with historical sample averages and peaks below. The chart supports keyboard/pointer sample inspection, crosshair markers, missing-data gaps and the existing history ranges. Live data expires after 25 seconds. No new polling, schema or allocator changes were introduced; schema remains v27.

Changed console-ui/vpn.js, vpn.css, panel-client-display.js, panel-sections.js, panel-monitor-view.js, spectrum-chart.js, icons.js and console.js; panel_client_http.go and its test; and panel-spectrum.test.mjs plus focused frontend tests. The additive catalog summary does not expose credentials.

Verification: 25 focused frontend tests passed, JavaScript syntax passed, and staged/unstaged Git diff checks passed with existing Windows line-ending warnings. The focused Go TestPanelClientAuthorizationEditAndDeleteDependencies passed in 7.786s, including catalog permissions, redaction and scoped summary. Synthetic Edge previews at 360, 768 and 1440px in Light/Dark are in C:/Users/heinh/Documents/Codex/f09-d-spectrum. Exact Traffic viewport checks reported no horizontal overflow at all three widths. Screenshots use synthetic data and a lightweight preview shell.

Awaiting Owner visual approval. No commit, push, deployment or F09-E work. Live panel/agent interoperability and independent accessibility/security review remain release gates.

### F09-D — Compact Spectrum Traffic (Owner review pending)

The Traffic tab now uses a compact source/received/sent/total table and a live host-network Spectrum chart with RX/TX readings, interactive samples and compact average/peak rows. VPN inbound counters are mapped from the panel perspective (up received, down sent). The current monitoring contract supplies host rates, not cumulative host counters, so host totals remain unavailable. No rate integration or synthetic production totals are used.

Focused frontend regression: 26 passed. Console JavaScript syntax and git diff checks passed. The prior focused Go panel authorization regression passed; this polish does not change backend logic. Local synthetic browser previews were captured in Light and Dark at 360, 768 and 1440px. Document and body scroll widths matched the viewport at each width. The preview harness uses the current components with a synthetic shell and fixtures, so it does not verify live integration. Screenshots are in the local f09-d-compact-traffic preview directory. Awaiting Owner review. No F09-E, checkpoint, push or deployment.

### F09-D completion — Compact Spectrum Traffic

Owner approved the visual design. Final polish retains the layout, formats scaled traffic totals to up to two decimal places, mutes unavailable values, and puts counter definitions in a keyboard-accessible disclosure on mobile. VPN received/sent use panel inbound up/down respectively. Host RX/TX are host received/sent, include non-VPN traffic, and currently expose rates only.

Pending backend enhancement: provide verified cumulative host RX/TX counters with explicit scope and reset semantics. Until supported, host cumulative totals remain Unavailable. No counters are synthesized.

Focused frontend checks: 28 passed, including formatting, missing values, direction mapping, panel isolation and navigation visibility after permission revocation. Console JavaScript syntax and git diff checks passed. Navigation routes and sidebar rendering remain unchanged; the navigation regression verifies the complete permitted module list. No new end-to-end live navigation test was run for this polish. Schema v27 and security behavior remain unchanged. F09-D complete, pending Owner approval to proceed with F09-E.

### F09-E — Compact issuance result (Owner review pending)

The issuance result uses a compact status header and order reference, combined recipient and assignment details, four desktop / two mobile metric columns, and separate masked credential rows. Copy and QR require protected server access and are disabled when unavailable. The operation link opens the authorized operation detail. Existing wallet, allocation and idempotency safeguards remain in force; schema remains v27.

The current XUI integration does not supply a verified subscription URL, so the subscription row reports Unavailable. No URL or remote client is generated for this display.

Focused Go checks passed for manual free/wallet issuance, authoritative group plan terms and F05 workflows. Credential tests cover direct copy/QR, unavailable subscription, CSRF and audit. JavaScript syntax and Git diff checks passed. Synthetic browser previews were captured at 360, 768 and 1440px in Light/Dark; viewport scroll widths matched at all three widths. The preview shell uses synthetic API responses and does not establish live provider interoperability.

Awaiting Owner visual review. Live provider subscription support and interoperability remain unverified. Custom unlimited terms are unavailable pending backend support. No checkpoint, push or deployment.

### F09-E — Subscription support verification

Owner approved the issuance-result layout. Its layout remains frozen.

Root cause: the synthetic preview intentionally returned an unavailable subscription, and the original 3x-UI adapter only persisted the direct connection URI. It wrote and verified a client subscription ID but had no configured public subscription base or URL verification. The VPN host and management URL cannot establish the public subscription endpoint.

The adapter now accepts an explicit per-panel public HTTPS subscription base through HCM_XUI_SUBSCRIPTION_BASES, a JSON object keyed by HCM panel ID. Each value must be the exact public subscription base ending in a slash, as configured in 3x-UI or its reverse proxy. Example format only: {"7":"https://subscriptions.example.test/custom-path/"}. Do not use the example as a real endpoint. Confirm that subscription service is enabled and its public URL is correct in each panel. No production configuration was inspected or changed.

The backend checks the same client identity and inbound on the panel and verifies that the configured subscription response contains the exact issued direct URI. It uses the existing HTTPS and IP restrictions, sends no panel credentials or cookies to the subscription service, and does not follow redirects. Missing configuration, mismatched responses, unsupported formats or inaccessible endpoints remain unavailable. Legacy client IDs can be recovered from the verified panel identity. Current remote terms are checked after renewal. Reads create no client, reservation or charge.

Protected admin panel details and customer key endpoints support the verified subscription alongside the direct key. Admin copy and QR require recent verification and are audited. Schema remains v27.

Synthetic end-to-end tests cover new issuance, existing and renewed clients, missing legacy subscription IDs, mismatched subscriptions, repeated reads, unchanged ledger/reservation counts, protected copy/QR and inbound isolation. Focused Go tests, Go vet, JavaScript syntax and Git diff checks passed. Live 3x-UI configuration and customer-network reachability still require verification in the intended environment before closing F09-E. No deployment or checkpoint.

### F09-E — Live verification procedure

Owner accepted synthetic subscription integration and the visual layout. The live procedure is documented in [f09-e-live-verification.md](f09-e-live-verification.md). Live panel configuration, customer-network import and approved mutation checks remain pending. No production changes or deployment were performed. F09-E remains pending.

F09-E VPS availability check on 2026-12-18 succeeded over pinned SSH. No appropriate running test 3x-UI panel was found in the inspected services, containers or known listener ports. No production or service changes were made. Live verification remains pending.

### F09-E — Isolated live verification, 2026-12-18

Owner-approved isolated 3x-UI v3.12.0 was installed and tested. Direct and subscription imports both transferred traffic through the same synthetic client. Live testing exposed missing-client response and URI display-fragment compatibility issues. A lab-only candidate passed read-only verification; it has not been integrated into repository source. The remote renewal update was rejected, so revocation and end-to-end wallet/reservation reconciliation remain open. Public customer-network reachability remains unverified. See [live verification results](f09-e-live-verification.md). F09-E remains pending. The isolated panel is retained for Owner approval before removal.

## F09-E live remediation — 2026-12-18

Repository fixes cover authenticated absence checks, strict parsed subscription comparison and the v3.12.0 partial-update contract. Isolated paid and free issuance, same-client renewal, subscription readback, wallet settlement and protected client disable passed. See [live verification evidence](f09-e-live-verification.md) for counts, resource observations and remaining gates. Public per-panel verification and the original temporary operation's missing durable ledger remain open. Custom group plans without a source plan exposed a separate renewal insertion limitation. Schema v27 remains unchanged. No deployment, commit or push.

## F09-E final verification — 2026-12-19

Full Go suite passed with synthetic fixtures enabled. 176 top-level tests passed, none failed or skipped. Including subtests, 234 passed. Go vet passed. Corrected schema and panel-update test fixtures without changing runtime source. All 119 non-test Go source files matched the isolated live test build. Schema remains v27.

The isolated panel remains running. Production public HTTPS verification is a separate Owner-approved gate. The custom group-plan renewal limitation and original temporary operation's missing durable ledger remain documented in [the verification report](f09-e-live-verification.md). No production changes, commit, push or deployment.
## Owner design and feature freeze

The approved F01–F09 designs and agreed scope are preserved under the [design and feature freeze](design-feature-freeze.md). Review the reference before UI fixes, capture synthetic before/after previews, and obtain Owner approval for material changes.

## Admin modal refresh regression — 2026-12-19

Confirmed that returning browser focus triggered session revalidation through the full workspace render, disposing open dialogs and losing in-memory drafts. The shared focus handler now checks the session without remounting an unchanged workspace. Session expiry or changed permissions still closes protected dialogs and revalidates access. Transient session errors preserve the form. Existing page-level polling and freshness handling remain in place; credentials are not stored in browser storage.

Reviewed VPN, shop, operations and system-settings dialog and refresh paths. Synthetic browser regression passed for Add Panel, Add Group, Add Plan, Telegram settings, confirmation during temporary session failure, a single completed save during focus refresh, and revoked-session sign-out. JavaScript syntax checks passed.

Synthetic implementation screenshots: [before form](design-references/implementation/refresh-fix--before-form.png), [before after focus](design-references/implementation/refresh-fix--before-closed.png), [after focus](design-references/implementation/refresh-fix--after-preserved.png). The approved design is unchanged.