# Admin Web overlay refinement

## Design source
Owner reference board: design-references/owner-boards/admin-overlays.png.
Implementation screenshots: design-references/implementation/admin-overlays/.
Screenshots use synthetic data and show the current implementation.

## Coverage inventory

| Surface | Shared treatment | Locations |
| --- | --- | --- |
| Profile and sign-out | Anchored menu, icons, keyboard dismissal | Header profile |
| Action and overflow menus | Anchored, viewport constrained, scrollable | Management records, VPN and shop actions |
| Navigation More | Anchored menu | Compact underline tabs, panel tabs |
| Informational popovers | Anchored, viewport constrained | Freshness, panel header, traffic information |
| Read-only detail dialogs | Centered responsive dialog with scrollable content | VPN groups, panels, inbounds, clients, shop records, customer and settings details |
| Configuration and audit history | Semantic table, stacked labeled rows on narrow screens | Settings configuration audit, Operations audit history |
| Operations detail | Status heading, labeled facts, evidence rows, action footer | Checkout, manual issuance, free key, renewal, top-up, capacity, notification delivery |
| Confirmations | Compact centered confirmation | Shared confirmation component |
| Editable forms | Existing centered form layout retained | Shared Admin forms, security and review forms |
| Filters and specialized dialogs | Existing dedicated interaction retained | Filter sheets, status sheet, panel management, credential QR, issuance and renewal |
| Notifications | Existing notification navigation; personal read state labeled separately | Header bell and Notifications |

All Admin workspaces were included in the existing route smoke sweep: Overview, Server Groups, Panels, Inbounds, Clients, Customers, Plans, Orders, Renewals, Redeem Codes, Wallet, Top-ups, Transactions, Payment Accounts, Server Health, Panel Synchronization, Transfer Review, Operations, Allocation History, Notifications, Telegram Bot, Support, Message Templates, Backup and Restore, Admin Accounts, Security, Profile, Feature Modules and Settings.

## Operations detail checks
Operation state is labeled in the heading. Recorded evidence has its own labeled status, timestamp and source. Notification category, creation time and personal read state remain separate. Mark read/unread uses the existing read endpoint and does not alter the displayed operation or evidence state. Existing review, reconciliation, related-operation and retry actions retain their permission and confirmation checks.

## Verification
Chrome browser checks passed for profile menu, freshness popover, action menu, configuration audit, customer details, confirmation, operational audit notification delivery, support inbox and support conversation at 360, 768 and 1440 pixels in Light and Dark (60 previews). Checks cover page overflow and overlay bounds, Escape and focus restoration for the profile menu, and independent notification read state. Existing selection route smoke and seven interactive selection scenarios also passed at the same sizes and themes.

These are synthetic browser checks. Individual protected mutation workflows were not exercised against live services. No backend, schema or production changes were made for this refinement.

## Support and mobile detail refinement
Support cards show the customer identity and unread status. The centered conversation dialog retains message direction, delivery, type, timestamp, actor, role and attachments. Its action footer stays visible while content scrolls. Reply review retains the existing confirmation and verification flow. Browser checks confirmed an unsent draft survives a Mark read refresh and that reply review opens.

Operation detail summaries use three columns on mobile where available, with separate operation and evidence status, labeled notification category and personal read state. Footer actions remain visible. The shared detail treatment applies to all operation kinds. The browser fixture exercised Notification Delivery specifically; other protected operation actions were not executed against live services.
## Message templates
All templates returned by the existing template endpoint use the centered editor, preview and verification presentation. The editor retains the required variable list, current draft and revision. Preview uses the existing server renderer. Save retains reauthentication and the existing update endpoint.

Browser checks covered three synthetic variants, including Burmese and a long message, at 360, 768 and 1440 pixels in Light and Dark. Preview and verification opened successfully, and the draft survived a background refresh. Screenshots are in design-references/implementation/admin-overlays/ with the template- prefix. No live message was saved or delivered during verification.
## Wallet details
Wallet details use bordered Customer ID and Name tiles, a full-width balance tile, and a persistent action footer. Long names wrap in a full-width tile. The existing adjustment permission and workflow are retained.

Browser checks passed with ordinary and long synthetic names at 360, 768 and 1440 pixels in Light and Dark. The adjustment dialog opened without submitting a financial change. Screenshots use the wallet-details and wallet-long-name prefixes.