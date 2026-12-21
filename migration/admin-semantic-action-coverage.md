# Global semantic action colors

## Palette

| Tone | Actions | Presentation |
| --- | --- | --- |
| Teal | Save, Done, Confirm, Apply, Sign in, Verify | Solid primary; tinted secondary |
| Green | Add, Create, Enable, Approve, Credit | Solid primary; tinted secondary |
| Blue | Edit, Preview, View, Details | Outlined or tinted secondary |
| Amber | Reset, Replace, Retry, Warning | Outlined or tinted secondary |
| Red | Delete, Reject, Disable, Revoke, Debit | Destructive red with text and icon |
| Purple | Unlimited, Custom, Special | Outlined or tinted selection |
| Gray | Cancel, Close, Back, Inactive | Neutral secondary and disabled controls |

## Coverage

| Area | Shared presentation |
| --- | --- |
| Authentication | Standalone sign-in and sensitive-action verification |
| Navigation | Existing feature-specific icons and page accents retained; profile menu actions receive semantic colors |
| Buttons | Primary, secondary, icon-only, action menus, toolbar and card actions |
| Forms | Dropdowns, radio buttons, checkboxes, switches and segmented choices |
| Dialogs | Form actions, confirmation actions, verification and settings footers |
| Records | Table and card actions; neutral status labels use semantic status colors |
| Finance | Signed amounts and existing financial/status colors remain authoritative |
| Security | Password masking, recovery codes, original request handlers and permission checks remain unchanged |

Verification dialogs in Operations, Shop, VPN and System share the presentation. Password fields remain full width, with browser autofill and an accessible visibility control.

## Page inventory

Overview, Server Groups, Panels, Inbounds, Clients, Customers, Plans, Orders, Renewals, Free Keys & Redeem Codes, Wallet, Top-ups, Transactions, Payment Accounts, Server Health, Panel Synchronization, Transfer Review, Operations Center, Allocation History, Notifications, Telegram Bot, Support Inbox, Message Templates, Backup & Restore, Admin Accounts, Security & Audit, My Profile, Feature Modules and Settings.

## Exceptions

Navigation retains its approved page colors and distinct icons. Chart series, financial values, specialized status badges, native operating-system controls and unrecognized actions retain their existing styling. Disabled controls are muted. Labels and accessible names remain visible or available to assistive technology.

## Verification

Synthetic browser checks passed 174 page/viewport/theme combinations across 29 pages at 360, 768 and 1440px in Light and Dark. Focused checks passed all six viewport/theme combinations, including semantic button text contrast of at least 4.5:1, verification failure and retry, password visibility, profile draft preservation and responsive dialog bounds.

The shared verification presentation is used by Operations, Shop, VPN and System. Browser interaction tests exercise the System path. Other permission-dependent workflows retain their existing handlers and require authorized live data for complete operational testing.

Updated screenshots are in the local hcm-semantic-action-previews folder. The semantic-actions screenshots use an explicitly labeled synthetic button fixture. Security-verification screenshots use a synthetic profile workflow.

No backend, schema, permission or financial logic changes.

