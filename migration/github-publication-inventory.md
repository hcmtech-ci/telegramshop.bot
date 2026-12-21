# GitHub publication inventory

## Private repository

Include the complete reviewed application source, embedded UI assets, database migrations, tests, build tools, installer source, internal documentation, and release procedures. Review the staged tree and history before publication. Exclude live configuration, keys, tokens, databases, backups, generated evidence, local environment files and caches. No signing private key belongs in either repository.

## Public distribution

Publish only the output of the offline distribution builder, separately per architecture. The allowlist contains the HCM and release-tool binaries, launcher, systemd unit, install/update/rollback scripts and their helper, installation and rollback guides, public verification key, application signature, checksum list, signed manifest and manifest signature. No application source tree, tests, databases, credentials, operational logs or internal documents are included.

The installer requires the publisher key fingerprint through an independent trusted channel. The signing key remains offline. The signed manifest binds every payload hash and the application signature binds its version and digest. Verify the manifest, checksum list and payload before executing downloaded scripts. A test signing key is suitable only for isolated verification and is not a publisher identity.

Compiled binaries contain embedded public UI assets and can be reverse engineered. Review their strings and build metadata before publication; compilation cannot guarantee source confidentiality. Build with trimpath, stripped symbols and VCS metadata disabled. The public installer does not configure networking, start services, reset credentials or replace data.

## Publication gate

Verify the exact archive contents, signatures and hashes after packaging. Independently distribute the production signing fingerprint and keep the production signing key offline. Install and verify on an authorized fresh host before publishing. Repository creation, commits, pushes, releases and production deployment require Owner authorization.

## Reproduce the public package

On the offline signing host, run `python3 scripts/build-public-distribution.py` with `--source` pointing to the reviewed repository root, `--app` and `--tool` pointing to the matching compiled Linux binaries, `--signing-key` pointing to the protected Ed25519 PEM, `--output` pointing to a new directory, and `--version` and `--arch` identifying the release. Keep the signing key outside the repository and output directory.

Archive only the generated directory contents. Use `scripts/verify-public-archive.py ARCHIVE --trusted-key-sha256 FINGERPRINT` with the independently obtained fingerprint and `scripts/audit-public-payload.py ARCHIVE` for the release review. Verification requires the development cryptography dependency. Rehearsal archives are signed with a temporary test key and are unsuitable for publication.
