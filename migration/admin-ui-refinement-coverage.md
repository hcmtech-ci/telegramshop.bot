# Admin Web UI coverage

## Shared components

| Component | Treatment |
| --- | --- |
| Sign-in | Standalone shell, floating labels, password visibility and native autocomplete |
| Text, number, URL, password, date/time, search, select and textarea | Shared captions, icons, focus, disabled and validation styling |
| Dialogs and toolbars | Shared enhancement for newly mounted controls; existing handlers and values retained |
| Checkboxes, radios, switches, tabs and segmented choices | Existing semantic colors and native interactions retained |
| Profile picture | Circular local preview, filename, removal preview and existing authorized save |
| Payment QR and watermark | Contained previews with existing format and size restrictions |
| Read-only details | Labeled tiles for shop records and client facts; existing wallet and operation summaries retained |
| Support Inbox | Compact identity and unread badge, desktop action right and mobile action below |
| Specialized controls | Native file, range, color, checkbox and radio behavior retained. Hidden fields and action buttons are excluded from floating labels. Date and time controls retain native pickers. |

## Page inventory

| Pages | Components |
| --- | --- |
| Overview | Scope, filters and dashboard dialogs |
| Server Groups, Panels, Inbounds, Clients | Management, allocation, capacity, search and protected details |
| Customers, Plans, Orders, Renewals, Free Keys & Redeem Codes | Issuance, plans, renewal, redemption and details |
| Wallet, Top-ups, Transactions, Payment Accounts | Financial details, adjustment, review and QR upload |
| Server Health, Panel Synchronization, Transfer Review | Filters, settings and evidence |
| Operations Center, Allocation History, Notifications | Search, filters, evidence and protected actions |
| Telegram Bot, Support Inbox, Message Templates | Settings, conversation reply, template editing and preview |
| Backup & Restore, Admin Accounts, Security & Audit | Protected forms, permissions and audit |
| My Profile, Feature Modules, Settings | Profile image, security and settings |

## Verification

- 29 routes, three widths and both themes: 174 synthetic responsive checks.
- 31 dialog scenarios, three widths and both themes: 186 checks.
- Visible-field audit: 87 route/width combinations in Light mode.
- Sign-in, optional authenticator, session expiry, profile draft refresh, selected image, removal preview, cancel and authorized save tested with synthetic fixtures.
- Support card placement checked at 360, 768 and 1440px in both themes.

Real password-manager autofill, physical mobile keyboards and live authentication require Owner device testing. Synthetic fixtures do not establish coverage of every permission-dependent server response. No backend or schema changes were made.
