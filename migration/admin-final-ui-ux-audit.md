# Admin Web final UI/UX acceptance audit

Status — Browser checks passed against synthetic local fixtures. Owner acceptance remains pending. No deployment or production testing was performed.

## Method and scope

Headless Edge was driven through the actual Admin Web assets using keyboard events, clicks, viewport emulation and a local synthetic API. Widths were 360, 390, 768, 1024, 1440 and 1920px in Light and Dark. No real credentials or customer records were used. The page audit checks document width and open dialog bounds, exercises up to two safe entry controls per page, edits a draft where available, triggers refresh and dismisses dialogs. Dedicated scripts cover additional workflows.

## Page inventory

Each page below passed the page layout and rendered accessible-name checks in all 12 viewport/theme combinations. These checks cover the fixture state and visible controls.

| Area | Pages | Additional coverage |
| --- | --- | --- |
| Overview | Overview | Login, profile menu and navigation |
| VPN | Server Groups, Panels, Inbounds, Clients | Panel/group forms, allocation and capacity dialogs, client issuance, action menus |
| Shop | Customers, Plans, Orders, Renewals, Free Keys & Redeem Codes | Plan forms, renewal review, customer details, transfer preview |
| Finance | Wallet, Top-ups, Transactions, Payment Accounts | Wallet details and adjustments, top-up approval/rejection, payment account forms |
| Operations | Server Health, Sync, Transfers, Operations Center, Allocation, Notifications | Operation evidence, notification details and mark-read, confirmation dialogs |
| Communication | Telegram, Support Inbox, Message Templates | Telegram settings, conversation draft and review, template edit/preview/confirmation |
| Administration | Backup, Admin Accounts, Security, Profile, Features, Settings | Account and permission forms, profile image preview, security verification, appearance and configuration audit |

## Component coverage

| Component | Checks | Result |
| --- | --- | --- |
| Standalone sign-in and workspace | Invalid/valid authenticator fixture, optional 2FA, logout, simulated expired session, protected workspace visibility | Pass |
| Navigation | Sidebar, mobile menu, profile menu keyboard dismissal and focus return | Pass |
| Cards, tables, lists, filters | Page width and visible control names, long English/Myanmar fixture text, representative menus | Pass |
| Forms | 31 centered form scenarios, six widths and both themes, bounds and draft/refresh checks | Pass |
| Detail and confirmation dialogs | Wallet, customer, transaction, operation evidence, notification, configuration audit, template, support and confirmation views | Pass |
| Images | Synthetic selected profile and watermark images, preview, removal draft and refresh | Pass |
| Appearance | Grouped settings, sliders and selected watermark preview | Pass |
| Input and action styling | Selection tones, seven action colors, fixture text contrast, password visibility and validation | Pass |
| Accessibility | Rendered control names, keyboard Escape/focus restoration, modal bounds | Pass |
| Refresh and submission | Form identity and draft retained on refresh, save completes once, revoked session returns to sign-in | Pass |
| Permission visibility | Restricted admin fixture cannot navigate to Admin Accounts | Pass |
| Loading/error | Simulated unavailable workspace and existing error presentation | Pass |

## Evidence

- Page audit: 412 checks, zero failures, 348 page/viewport/theme combinations. Accessible-name scan found zero unnamed controls in rendered page fixtures.
- Form audit: 372 form/viewport/theme cases.
- Overlay checks: 15 views across 12 combinations. Two initial test runs encountered a fixture timing race; both passed after waiting for the rendered control.
- Long-text checks: 30 cases at 360, 768 and 1440px in both themes.
- Selection checks: 174 page combinations and 7 screens at three widths and both themes.
- Sign-in/profile/security/image checks: 12 viewport/theme combinations.
- Evidence and screenshots are in [the local audit folder](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit). Page results are in the audit-results JSON files. Additional logs record the form, overlay, refresh and supplemental checks.

### Final previews

- [Desktop sign-in](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit/login-after/login--1440--dark.png) · [Mobile sign-in](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit/login-after/login--360--dark.png)
- [Desktop Support Inbox](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit/support--1440--dark.png) · [Mobile Support Inbox](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit/support--360--dark.png)
- [Desktop light overview](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit/overview--1440--light.png) · [Mobile light overview](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit/overview--360--light.png)
- [Security verification](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit/security-verification--360--dark.png) · [Profile image preview](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit/edit-profile-selected--1440--light.png)

## Corrections and limitations

The sign-in screenshots revealed an oversized server icon covering the HCM artwork on desktop and a hard-edged wallpaper thumbnail on mobile. The shared sign-in styles now place the small brand icon beside the title on desktop and blend the mobile wallpaper into the background. Focused browser checks passed at all six widths in both themes after the correction.

Before and after evidence is available in [the audit folder](C:/Users/heinh/Documents/Codex/hcm-final-acceptance-audit). Compare `login-brand-before--1440--light.png` with `login-after/login--1440--light.png`, and `login-brand-before--360--dark.png` with `login-after/login--360--dark.png`.

The overlay test was corrected to wait for the freshness control before clicking. That timing issue was in the test harness.

The audit does not exhaust every field value, permission combination, browser engine or assistive technology. Native mobile keyboards, real password managers/autofill, screen readers and actual server-side enforcement require separate verification. Browser interaction checks use synthetic API responses and do not establish real backend behavior.

## Live staging verification still required

- Real Owner/Admin authentication, 2FA/recovery codes, rate limits, session expiry and authorization.
- Actual password manager autofill and mobile keyboard behavior on physical devices.
- Server-side image validation and persistence, permissions and audit events.
- Wallet settlement, idempotency, allocation, renewal, revocation and reconciliation against isolated services.
- Telegram delivery, Mini App authentication and customer isolation with approved staging credentials.
- Backup/restore and operational health using approved isolated resources.

No staging changes, deployment, commit, push or FA-05 continuation were performed. Final acceptance awaits Owner review.
