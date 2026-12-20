# Release acceptance pause checkpoint

## Owner instruction

All further work is paused until the Owner explicitly asks to resume.
Do not commit, push or deploy. Preserve existing services, data, credentials,
the UI Design Freeze and all uncommitted changes.

## Verification completed

- Fixture-enabled Go regression passed 196 top-level tests and 60 subtests,
  with zero skips, before the final test-only race correction. Go vet passed.
- Frontend tests passed 28/28. Python synthetic tests passed 18/18 after
  updating the cryptography and image dependencies.
- The Linux isolated transient systemd rehearsal passed all ten stages,
  including signed installation, bootstrap, startup, restart, process failure
  recovery, version activation, rollback, integrity and data-preserving
  deactivation. Two version labels used the same binary. Offline unit
  enable/disable also passed. No host reboot was performed.
- Go vulnerability analysis reported zero reachable or imported-package
  vulnerabilities and 20 advisories in unused module functionality.
  Static security analysis reported 137 findings requiring documented triage.
  See [security review](../deploy/security-release-review.md).
- Repository scan covered 1,647 working files and 936 history blobs.
  Eleven pattern matches were synthetic test literals. Three ZIPs contained
  72 scanned entries without matching signatures. Image pixels and arbitrary
  encoded content remain outside automated clearance.
- Source archive preflight verified 1,645 file hashes and its archive
  checksum. Three reference ZIPs were excluded. The preflight predates the
  final test-only fix and this checkpoint and must be regenerated.

## Linux race status

The full race run reached 196 top-level tests and 60 subtests but failed
on a race in the Telegram mock test request recorder. The test was corrected
with a mutex and completion-based cancellation. Ten focused Linux race
repetitions passed before the subsequent full run began.

The final full Linux race run was deliberately stopped on Owner request.
It had passed 25 top-level tests and 3 subtests at the recorded stop,
with no test failures before interruption. Its package interruption is
expected. The run is incomplete and must not be marked passed. The local
final full Go run was also stopped. No test processes from these runs remain.
The isolated evidence remains in the private verification scratch directory
under `/var/tmp/hcm-release-check-6de297e728634fdd9b09b29821f878a7`.
The final run is in `evidence-verified`; the prior run is in
`evidence-complete`. Its failed test output may contain synthetic credentials.
Keep evidence private and use sanitized summaries only.

## Uncommitted work

The working tree contains substantial pre-existing and current uncommitted
changes. At checkpoint, Git reported 79 tracked modified files and 117
untracked entries. No commit, push or production deployment was performed. This turn
added release verification scripts and documentation, updated Python
dependencies, made missing Admin policy fail closed, initialized the required
policy for fresh installations, strengthened release file durability, and
corrected synthetic test fixtures and the Telegram test race. Existing
databases were not modified. Review the working-tree diff and untracked
inventory before staging any files.

## Resume tasks

1. Run the complete Go regression and vet on the final tree, then the full
   Linux race suite with the synthetic fixtures and the 45-minute timeout.
   Monitor memory and service health. Keep tests unprivileged and isolated.
2. Record final counts and update [release readiness](final-release-readiness.md)
   and the acceptance checklist. Regenerate the source archive and verify
   every manifest hash after documentation is final.
3. Complete the final Owner requirement audit against the roadmap, including
   outstanding FA milestones, security triage and installation documentation.
   Retain explicit deferred status for live Telegram, real payments,
   production VPN/HTTPS, fresh-VPS acceptance, real reboot and power loss.
4. Prepare separate Private and Public GitHub publication inventories.
   Private source requires Owner review of the exact manifest, history,
   images and licenses. Public material must be separately sanitized,
   excluding credentials, databases, private operational details and
   unapproved reference assets. Do not create or publish either repository
   without Owner authorization.
5. Establish Owner-controlled offline signing and independently pinned
   verification keys. Obtain separate approval for any production action.

## Evidence locations

Local private evidence is under
`C:/Users/heinh/Documents/Codex/hcm-release-verification`.
The isolated service rehearsal retained its private scratch data on the test
host. No existing services or production panels were changed. No cleanup
was performed on existing lab data.
