# Release acceptance and private repository preparation

Use a disposable Linux environment for the complete service lifecycle and
reboot gate. Keep production databases, credentials, panels and bots outside
the test environment. The isolated test must use synthetic data.

## Automated verification

Install the Python dependencies in a disposable virtual environment. From
`migration/go-prototype`, generate new synthetic fixtures in a new temporary
directory with `phaseb_fixture.py` and `fixture.py`. Set
`SHOP_PHASE_B_DIR` and `SHOP_FIXTURE_DIR` to the resulting directories.
Set `RELEASE_EVIDENCE_DIR` to a new, private path and run
`bash release-linux-race.sh` as an unprivileged user. The script runs the
complete race suite with a 45-minute package timeout and Go vet. Race
instrumentation uses substantially more memory and time than normal tests.
Keep evidence private and monitor available host memory.

## Service rehearsal

The [lifecycle script](../migration/go-prototype/release-linux-lifecycle.py)
requires root, systemd, Python 3.11+, a `nobody` user and `nogroup` group.
Run only on an authorized isolated Linux host. Prepare a new root-owned,
non-group-writable directory named `/var/tmp/hcm-service-check-UNIQUE`.
Place the verified `hcm`, `hcm-release` and the reviewed
`deploy/hcm-go.service` template there. Run the script with that directory
as its argument. It creates synthetic signing keys and databases, uses a
unique resource-limited transient unit, tests health, restart, failure
recovery, version activation, rollback, integrity and deactivation, and
stops its own unit. It retains its private test files for inspection.
The two version labels use the same binary for the activation exercise.

The script validates a rendered unit and runs a transient service. It does
not install a persistent unit or reboot the host. On a disposable VM, also
install the reviewed persistent unit using the [installation guide](go-release.md),
enable it, reboot the VM, and verify health and the active version. Test
uninstall on that VM after retaining the coordinated backup. Never reboot a
shared or production host for this test.

## Source publication preparation

From the repository root, run
`node scripts/prepare-release.mjs ABSOLUTE_NEW_DIRECTORY_OUTSIDE_REPO`.
The command creates a source archive, SHA-256 and a file-by-file manifest
without modifying Git. Review the manifest and exclusions before publication.
It includes working-tree changes, so it is not a Git commit or a signed release.
Reference ZIPs and runtime data are excluded. Review images visually and
check third-party notices. The [credential scanner](../migration/go-prototype/release-security-check.mjs)
reports paths and signature types only. The ZIP audit is
`python scripts/audit-release-archives.py`. Investigate any findings privately.

Private GitHub publication, real credentials, production deployment and
production acceptance remain subject to explicit Owner authorization.
