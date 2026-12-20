# Admin Web responsive coverage

## Changes
Shared responsive styles constrain dialogs and form controls to the viewport, allow text to wrap, and keep action rows reachable. Navigable record titles may use an ellipsis while retaining the full accessible button name and opening the original details. Editable inputs, message bodies, credentials and financial values remain untruncated. Existing theme colors and specialized controls remain in use.

## Page coverage
All 29 routes were checked for document horizontal overflow at 360, 768 and 1440px in Light and Dark using a local synthetic API fixture. Each route has six screenshots.

| Area | Routes |
| --- | --- |
| Dashboard | Overview |
| VPN | Server Groups, Panels, Inbounds, Clients |
| Shop | Customers, Plans, Orders, Renewals, Redeem Codes |
| Finance | Wallet, Top-ups, Transactions, Payment Accounts |
| Operations | Server Health, Panel Synchronization, Transfer Review, Operations, Allocation History, Notifications |
| Communication | Telegram Bot, Support Inbox, Message Templates |
| System | Backup and Restore, Admin Accounts, Security, Profile, Feature Modules, Settings |

## Interactive coverage
30 centered form scenarios at each width and theme covered transfer preview, key issuance, group add/edit, panel add/configuration/capacity/warnings/priority/allocation mode, plan add/edit/delete, payment account add/edit/delete, bot settings, profile/password, general settings, TOTP, admin create/edit/permissions/Telegram link, wallet adjustment, free renewal and top-up approval/rejection. Template edit and preview were checked separately.

15 shared overlay scenarios covered profile, action and freshness menus, configuration and operational audit, customer details, confirmation, support inbox/conversation, notification delivery, template edit/preview/verification and wallet details with long names. Checks included menu dismissal and focus restoration, preserved support and template drafts during refresh, and independent notification read state.

30 long-text cases covered Customers, Wallet, Admin Accounts, Support and Templates at all sizes and themes with synthetic English and Myanmar text. The checks confirmed no document or dialog horizontal overflow in these cases.

## Evidence
Representative Light desktop and Dark mobile screenshots are archived in design-references/implementation/admin-responsive/. Full local captures are in C:/Users/heinh/Documents/Codex/admin-responsive-previews, admin-responsive-forms, admin-responsive-overlays and admin-responsive-long-text.

The local checks use synthetic data. Permission-dependent and rare error states were not all exercised against live services. No financial, messaging or destructive action was submitted. The existing scrollable tab strips and specialized chart controls retain their intentional internal scrolling.