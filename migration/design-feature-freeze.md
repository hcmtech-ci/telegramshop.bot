# Owner-approved design and feature freeze

## Authority and scope

The Owner has approved the current Admin and customer UI/UX designs and declared UI Design Freeze. Preserve the accepted result dialogs, My Keys, Key Details and QR layouts alongside the earlier reference index. Functional bug fixes remain permitted without redesign. Owner approval of visual designs does not constitute production or live integration acceptance.

The Owner directive freezes the approved F01–F09 visual language and agreed feature scope. Preserve layouts, colors, themes, navigation, branding, and existing behavior. Approved Owner reference boards and acceptance decisions recorded in [phase-f.md](phase-f.md) are the visual source of truth. The representative synthetic screenshots in [design-references](design-references/) preserve examples of the reviewed implementations. They supplement the original Owner boards and decisions. Where a screenshot and an explicit Owner decision differ, follow the latest explicit decision and request clarification before changing the design.

This freeze does not close outstanding functional or release gates. Continue only the agreed roadmap and confirmed fixes. Material design changes or scope expansion require Owner approval first.

## Reference index

Implementation filenames use the original preview directory and filename separated by `--`. Original Owner boards are in [owner-boards](design-references/owner-boards/). Synthetic implementation screenshots are in [implementation](design-references/implementation/). The boards show alternatives in some cases. Follow the selected design in the acceptance notes. Screenshots do not establish live integration acceptance.

| Phase | Approved design and requirements | Archived examples |
| --- | --- | --- |
| F01–02 | Shared design tokens, original HCM branding, sidebar, responsive navigation, focus return and permission-aware routes | `f02--console-*`; architecture and route evidence in phase-f.md |
| F03 | Compact Overview, meaningful metric groups, HCM Aurora wallpapers, appearance and density controls | `f03-final--*` |
| F04 | Compact VPN cards and lists, country flags, shared toolbar, capacity and protected actions | `f04-toolbar--*` |
| F05 | Customer-first financial records, compact metrics and toolbars, real amounts and statuses | `f05-record-hierarchy--*` |
| F06 | Compact Operations status bar and mobile status sheet, shared underline tabs and drawers | `f06--*` |
| F07 | CompactSettingsList, responsive settings groups and protected controls | `f07-final--*` |
| F08 | Wallet Design E, compact key cards with actual order reference and Auto Renewal, Classic Pearl, Midnight Aurora and default Soft Indigo | `f08-wallet-integrated--*` |
| F09-A/B | Overview, Spectrum gradient monitoring, separate responsive Manage Panel dialog and Capacity Design E | `f09-a--*`, `f09-b--*`, `f09-modal--*`, `f09-capacity-e--*` |
| F09-C/D | Selected-panel overview and scoped tabs, compact client cards and Traffic summary, mobile More navigation | `f09-c--*`, `f09-d-final--*` |
| F09-E | Compact issuance workflow and result, separate masked credential rows and protected actions | `f09-e--result-1440-dark.png` |

## Change review

1. Before editing UI, review the relevant approved reference, its acceptance notes and the current implementation. Record the reference and confirmed issue.
2. Limit fixes to bugs, responsive or accessibility problems, and unfinished agreed features. Reuse shared components and tokens. Preserve the approved visual composition and navigation.
3. Capture before/after screenshots of affected screens with synthetic data, including relevant themes and viewport sizes. Record their locations and verification results in the phase documentation. Never capture credentials or customer data.
4. Request Owner approval before material design changes. If a reference is missing or ambiguous, record the gap and obtain the reference before making a material change.
5. Preserve database records, schema compatibility, permissions, authentication, audit history, financial and allocation safeguards. Run relevant regression checks and document unresolved limitations.
6. Continue the approved roadmap only. Preserve all existing release gates, including Legal & Compliance, security review, production interoperability and disaster recovery. No checkpoint or deployment is authorized by this document.

## Original Owner boards

- [FA-03 Free Renewal](design-references/owner-boards/fa03-free-renewal.png) — approved compact modal, segmented quota/validity controls and zero-charge review. Related implementation screenshots are `implementation/fa03--*`.
- [F08 presets](design-references/owner-boards/f08-presets.png) and [Wallet Design E](design-references/owner-boards/f08-wallet-design-e.png) — all three presets approved, Soft Indigo default, option E selected. Owner approved the corrected Home layout. Six 360px Burmese Light/Dark screenshots are archived as implementation/f08-corrected-home--*.png.
- [F09-A](design-references/owner-boards/f09-a-overview.png), [F09-B](design-references/owner-boards/f09-b-spectrum.png), [F09-C](design-references/owner-boards/f09-c-panel.png), [F09-D](design-references/owner-boards/f09-d-traffic.png), [F09-E](design-references/owner-boards/f09-e-result.png) — approved design directions. Consult phase-f.md for subsequent corrections and acceptance boundaries.

## Admin centered popup forms — Owner approved direction

The Owner approved the [Centered Popup Modal board](design-references/owner-boards/admin-centered-popup.png) for Admin Web forms. Existing side-drawer forms use a shared centered presentation with responsive fields and native dialog behavior. Existing approved Free Renewal, key workflow, detail and filter designs remain intact. [Form inventory and synthetic previews](admin-centered-forms.md) distinguish original reference material from implementation screenshots. Final visual acceptance remains with the Owner.
## Admin semantic selection colors — visual review

Owner requested global semantic selection colors across existing Admin Web controls. The shared presentation uses teal for ordinary selection and Keep, green for Add/Enable/Approve, blue for Edit/Update/Custom, amber for Replace/Reset/Pending, red for Disable/Reject/Revoke, purple for Unlimited and gray for unavailable states. Existing layouts and behavior remain unchanged. See [coverage and previews](admin-selection-coverage.md). Final visual acceptance is pending.

### Admin dialog refinement — Owner visual review pending

The [dialog refinement reference](design-references/owner-boards/admin-dialog-refinement.png) guides shared full-width URL and credential fields and persistent mobile actions. Existing fields, permissions and handlers remain unchanged. [Preview inventory and checks](admin-dialog-refinement.md) are available for final Owner review.
