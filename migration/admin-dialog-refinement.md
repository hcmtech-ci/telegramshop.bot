# Admin dialog refinement

Owner reference — [original board](design-references/owner-boards/admin-dialog-refinement.png). Implementation previews use synthetic data.

Shared form styles keep management URLs, password/token fields and other URL inputs full-width. Mobile form actions remain visible while content scrolls. Existing Free Renewal, key workflow and Appearance use their own persistent action footers. Read-only drawers and filter sheets retain their existing layouts. No submit handlers, permissions or backend behavior changed.

## Preview inventory

| Form | Desktop dark | Mobile light |
| --- | --- | --- |
| add-group | [Desktop](design-references/implementation/admin-dialog-refinement/add-group--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/add-group--360--light.png) |
| add-panel | [Desktop](design-references/implementation/admin-dialog-refinement/add-panel--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/add-panel--360--light.png) |
| add-payment-account | [Desktop](design-references/implementation/admin-dialog-refinement/add-payment-account--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/add-payment-account--360--light.png) |
| add-plan | [Desktop](design-references/implementation/admin-dialog-refinement/add-plan--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/add-plan--360--light.png) |
| admin-permissions | [Desktop](design-references/implementation/admin-dialog-refinement/admin-permissions--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/admin-permissions--360--light.png) |
| allocation-mode | [Desktop](design-references/implementation/admin-dialog-refinement/allocation-mode--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/allocation-mode--360--light.png) |
| allocation-priority | [Desktop](design-references/implementation/admin-dialog-refinement/allocation-priority--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/allocation-priority--360--light.png) |
| approve-topup | [Desktop](design-references/implementation/admin-dialog-refinement/approve-topup--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/approve-topup--360--light.png) |
| capacity-limit | [Desktop](design-references/implementation/admin-dialog-refinement/capacity-limit--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/capacity-limit--360--light.png) |
| capacity-warning | [Desktop](design-references/implementation/admin-dialog-refinement/capacity-warning--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/capacity-warning--360--light.png) |
| change-password | [Desktop](design-references/implementation/admin-dialog-refinement/change-password--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/change-password--360--light.png) |
| client-issue-key | [Desktop](design-references/implementation/admin-dialog-refinement/client-issue-key--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/client-issue-key--360--light.png) |
| create-admin | [Desktop](design-references/implementation/admin-dialog-refinement/create-admin--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/create-admin--360--light.png) |
| customer-wallet-adjustment | [Desktop](design-references/implementation/admin-dialog-refinement/customer-wallet-adjustment--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/customer-wallet-adjustment--360--light.png) |
| delete-payment-account | [Desktop](design-references/implementation/admin-dialog-refinement/delete-payment-account--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/delete-payment-account--360--light.png) |
| delete-plan | [Desktop](design-references/implementation/admin-dialog-refinement/delete-plan--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/delete-plan--360--light.png) |
| edit-admin | [Desktop](design-references/implementation/admin-dialog-refinement/edit-admin--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/edit-admin--360--light.png) |
| edit-group | [Desktop](design-references/implementation/admin-dialog-refinement/edit-group--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/edit-group--360--light.png) |
| edit-panel | [Desktop](design-references/implementation/admin-dialog-refinement/edit-panel--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/edit-panel--360--light.png) |
| edit-payment-account | [Desktop](design-references/implementation/admin-dialog-refinement/edit-payment-account--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/edit-payment-account--360--light.png) |
| edit-plan | [Desktop](design-references/implementation/admin-dialog-refinement/edit-plan--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/edit-plan--360--light.png) |
| edit-profile | [Desktop](design-references/implementation/admin-dialog-refinement/edit-profile--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/edit-profile--360--light.png) |
| edit-template | [Desktop](design-references/implementation/admin-dialog-refinement/edit-template--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/edit-template--360--light.png) |
| enable-totp | [Desktop](design-references/implementation/admin-dialog-refinement/enable-totp--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/enable-totp--360--light.png) |
| free-renewal | [Desktop](design-references/implementation/admin-dialog-refinement/free-renewal--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/free-renewal--360--light.png) |
| general-settings | [Desktop](design-references/implementation/admin-dialog-refinement/general-settings--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/general-settings--360--light.png) |
| reject-topup | [Desktop](design-references/implementation/admin-dialog-refinement/reject-topup--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/reject-topup--360--light.png) |
| telegram-link | [Desktop](design-references/implementation/admin-dialog-refinement/telegram-link--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/telegram-link--360--light.png) |
| telegram-settings | [Desktop](design-references/implementation/admin-dialog-refinement/telegram-settings--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/telegram-settings--360--light.png) |
| transfer-preview | [Desktop](design-references/implementation/admin-dialog-refinement/transfer-preview--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/transfer-preview--360--light.png) |
| wallet-adjustment | [Desktop](design-references/implementation/admin-dialog-refinement/wallet-adjustment--1440--dark.png) | [Mobile](design-references/implementation/admin-dialog-refinement/wallet-adjustment--360--light.png) |

All forms also have 360, 768 and 1440px Light/Dark captures in the same directory.

## Verification

31 form variants passed at three widths and two themes (186 captures). The short-screen run passed at 360 × 600 in both themes, including visible submit actions before and after scrolling. Open forms survived focus refresh in the browser checks. No financial mutations or production requests were made. Final visual acceptance remains pending.
