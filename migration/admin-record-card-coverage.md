# Admin Web record card coverage

## Design and scope

Shared record tiles, heading icons and action grids use existing data and handlers. The latest Owner reference guides the responsive action layout. Cards use two columns on narrow screens and adapt to available card width on larger screens. Existing Lists, confirmation, authorization and refresh behavior remain in place. Known dependent groups omit Delete. Redeem Delete remains conditional on the existing safety flag. Server checks remain authoritative for every destructive action. No schema or backend changes are included in this refinement.

## Route inventory

| Page | Card treatment |
|---|---|
| Overview | Existing metric and chart components retained |
| Server Groups | Group icon, count/priority tiles, capacity, existing guarded actions |
| Panels | Panel icon, group/status tiles, existing capacity and monitoring; manage/test/details |
| Inbounds | Inbound icon, protocol/port/online tiles and existing capacity |
| Clients | Client icon, inbound/expiry tiles, usage and authorized access actions |
| Customers | Shared record tiles and details; existing management remains in details |
| Plans | Quota, validity, devices and group tiles, price and authorized actions |
| Orders | Shared identity, amount, record metadata and details |
| Renewals | Shared identity, amount, metadata and details |
| Free Keys & Redeem Codes | Code/status, four tiles, usage bar and authorized action grid |
| Wallet | Balance, customer ID and guarded adjustment |
| Top-ups | Amount, status, metadata and details |
| Transactions | Signed amount, metadata and details; ledger remains read-only |
| Payment Accounts | Account tiles and existing management actions |
| Server Health | Shared record cards; existing health evidence retained |
| Panel Synchronization | Shared record cards and existing configuration/history |
| Transfer Review | Shared record cards and existing review controls |
| Operations Center | Operation tiles, status and details; specialized evidence dialogs retained |
| Allocation History | Shared record presentation; read-only evidence retained |
| Notifications | Operation cards and existing read-state workflow |
| Telegram Bot | Existing settings forms retained |
| Support Inbox | Existing compact identity/unread layout and conversation action retained |
| Message Templates | Existing editor and preview workflow retained |
| Backup & Restore | Existing protected backup controls retained |
| Admin Accounts | Existing avatar/status layout with responsive action grid |
| Security & Audit | Existing security controls and read-only audit tables retained |
| My Profile | Existing profile form retained |
| Feature Modules | Shared navigation records; destination permissions retained |
| Settings | Existing settings groups and controls retained |

## Verification

Synthetic browser checks cover six widths (360, 390, 768, 1024, 1440 and 1920px) in Light and Dark. Shop card checks cover nine routes, including action-grid bounds. Focused Redeem checks exercise Copy, Details and Edit in Cards/List. VPN checks exercise guarded client access changes and panel action grids. Global interaction checks cover all 29 routes. Specialized components remain specialized where a tile or action grid would obscure charts, forms, navigation or audit tables.

The final global run passed 412 checks with zero failures and zero synthetic writes. Focused card, Redeem and VPN browser checks passed. JavaScript syntax and the changed-file whitespace check passed.

Screenshots are stored in [the local preview folder](C:/Users/heinh/Documents/Codex/hcm-record-cards). Examples include [Redeem mobile](C:/Users/heinh/Documents/Codex/hcm-record-cards/record-redeem-360-dark.png), [Plans desktop](C:/Users/heinh/Documents/Codex/hcm-record-cards/record-plans-1440-dark.png), and [Wallet light](C:/Users/heinh/Documents/Codex/hcm-record-cards/record-wallet-1440-light.png). Synthetic fixtures do not establish live staging behavior.

Additional previews include [Panel mobile](C:/Users/heinh/Documents/Codex/hcm-record-cards/record-panels-360-dark.png), [Panel tablet](C:/Users/heinh/Documents/Codex/hcm-record-cards/record-panels-768-light.png), and [Client desktop](C:/Users/heinh/Documents/Codex/hcm-record-cards/record-clients-1440-dark.png).
