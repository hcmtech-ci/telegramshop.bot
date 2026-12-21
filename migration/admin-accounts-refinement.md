# Admin Accounts compact cards

Owner references — [Mobile](design-references/owner-boards/admin-accounts-mobile.png) and [Desktop](design-references/owner-boards/admin-accounts-desktop.png).

The cards use the existing account data and action handlers. An initial is shown for each account. The signed-in account's existing profile picture is used when available. The account listing does not expose other users' pictures, so their initials remain visible. Owner accounts retain their existing action restrictions.

## Previews

[Desktop dark](design-references/implementation/admin-accounts-final/admin-accounts--1440--dark.png) · [Mobile dark](design-references/implementation/admin-accounts-final/admin-accounts--360--dark.png) · [Tablet light](design-references/implementation/admin-accounts-final/admin-accounts--768--light.png)

All six width/theme captures are in [the preview directory](design-references/implementation/admin-accounts-final/). Final [modal previews](design-references/implementation/admin-modal-final/) include Add Panel, Add Plan and Admin Permissions.

## Verification

Six Admin Accounts layouts passed at 360, 768 and 1440px in Light/Dark with four synthetic accounts, including a long username and an inactive account. All 18 Edit, Permissions and Telegram link open/cancel checks passed. No horizontal page overflow was observed. The form suite passed 31 variants across all six width/theme combinations. A separate 360 × 600 run checked that the final field can scroll clear of the action row. Owner visual approval is pending.