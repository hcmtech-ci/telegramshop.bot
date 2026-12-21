# Admin Web icon and layout coverage

## Navigation

The same SVG family is used for desktop and mobile. Each feature has its own path, independent of the existing page accent and selection state. Icon strokes use the existing palette mixed with the theme foreground for contrast.

| Page | Icon identifier | Palette family |
| --- | --- | --- |
| Overview | overview | blue |
| Server Groups | groups | violet |
| Panels | panels | cyan |
| Inbounds | inbounds | teal |
| Clients | clients | green |
| Customers | customers | indigo |
| Plans | plans | amber |
| Orders | orders | amber |
| Renewals | renewals | violet |
| Free Keys & Redeem Codes | redeem | amber |
| Wallet | wallet | amber |
| Top-ups | topups | amber |
| Transactions | transactions | indigo |
| Payment Accounts | accounts | amber |
| Server Health | monitoring | cyan |
| Panel Synchronization | sync | teal |
| Transfer Review | transfers | indigo |
| Operations Center | operations | slate |
| Allocation History | allocation | teal |
| Notifications | notifications | slate |
| Telegram Bot | telegram | pink |
| Support Inbox | support | pink |
| Message Templates | templates | pink |
| Backup & Restore | backup | slate |
| Admin Accounts | admins | indigo |
| Security & Audit | security | red |
| My Profile | profile | green |
| Feature Modules | features | violet |
| Settings | settings | slate |

## Shared surfaces

| Surface | Coverage |
| --- | --- |
| Sidebar groups | VPN, Shop, Finance, Operations, Communication and System each have a group mark. |
| Header and profile | Navigation, branding, notifications, profile, security, appearance and sign-out. |
| Actions | Shared buttons add icons for recognized actions, including edit, save, copy, QR, refresh, filters, permissions, support and reset. Explicit component icons take precedence. |
| Forms | Existing floating-label field icons and sign-in icons retain their specialized control behavior. |
| Settings and dialogs | Shared settings rows, action menus, image pickers and existing dialog actions use the same SVG family. |
| Charts and capacity | Existing directional and metric colors remain authoritative. |
| Support Inbox | One compact full-width desktop row; mobile places the action below identity and unread status. |
| Appearance | Four grouped sections, live slider values, local image preview and a visible footer. |

## Exceptions

Native browser controls, operating-system file pickers, chart data series, status badges, chevrons and unrecognized or specialized actions retain their existing presentation. Text and accessible names remain available. Financial, security and status colors retain their existing meaning.

## Verification

The synthetic browser check covers 360, 768 and 1440px in Light and Dark, navigation path uniqueness, Support Inbox alignment, Appearance grouping, selected-image preview, slider output and footer visibility. Screenshots are in the local review preview folder supplied with the report. Existing permissions, persistence and backend behavior are unchanged.

