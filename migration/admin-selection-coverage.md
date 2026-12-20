# Admin selection colors — coverage

Status — implemented locally, awaiting Owner visual review.

## Color mapping

| Color | Selection meaning |
| --- | --- |
| Teal | Ordinary selection, Selected, Keep |
| Green | Add, Enable, Approve and active status |
| Blue | Edit, Update, Custom |
| Amber | Replace, Reset, Pending |
| Red | Disable, Reject, Revoke |
| Purple | Unlimited |
| Gray | Inactive, Unavailable, Offline, Unknown |

The shared presentation layer applies semantic tones to native selects and options, radio and checkbox labels, pressed buttons, tabs, switches and selectable cards. Ordinary choices use teal. Native disabled controls remain muted. Browser/OS native option menus and checkbox rendering can vary. Selection remains identifiable through native checked states, pressed states, borders and tab underlines.

## Page coverage

The following routes were loaded in both themes at 360, 768 and 1440px. The route sweep checks document overflow and presence of the shared styling. Individual dialogs and every combination of every control were not exhaustively exercised.

| Area | Routes | Coverage |
| --- | --- | --- |
| Dashboard | Overview | Scope and filter controls; appearance dialog |
| VPN | Server Groups, Panels, Inbounds, Clients | Shared filters, view switchers, panel forms and selectable cards |
| Shop | Customers, Plans, Orders, Renewals, Free Keys & Redeem Codes | Record tabs and filters, plan and group selectors, renewal segments and unlimited controls |
| Finance | Wallet, Top-ups, Transactions, Payment Accounts | Shared filters, forms and status choices |
| Operations | Server Health, Panel Synchronization, Transfer Review, Operations Center, Allocation History, Notifications | Shared underline tabs, filters and Cards/List switcher |
| Communication | Telegram Bot, Support Inbox, Message Templates | Existing form controls and settings rows |
| System | Backup & Restore, Admin Accounts, Security & Audit, My Profile, Feature Modules, Settings | Settings selectors, permissions checkboxes, security and system forms |
| Global | Header Appearance | Theme, density, checkboxes and range controls; compact mobile fields |

## Verification

- 174 route/theme/width layout checks passed using local synthetic responses.
- 42 focused screen/theme/width captures passed, covering Free Renewal, Add Plan, Add Panel, Admin Permissions, Operations, General Settings and Appearance.
- Checked semantic Add/Replace and Unlimited selection, dialog content fit, and refresh preservation.
- The existing refresh browser regression passed for retained form inputs, a single save and revoked sessions.
- The shared layer changes presentation only. Native values, permissions, submit handlers and backend contracts are unchanged.

## Previews

[Implementation screenshots](design-references/implementation/admin-selection-colors/) contain the six viewport/theme combinations for each focused screen. The [Owner reference board](design-references/owner-boards/admin-selection-colors.png) is original guidance. The screenshots use synthetic data.
