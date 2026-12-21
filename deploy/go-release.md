# HCM Go release and installation runbook

This is an operator-reviewed procedure. No service is installed or started by
the release tool. The Python installer remains separate. Use a disposable Linux
host for acceptance before requesting production cutover approval.

## Build and verify

From `migration/go-prototype`, use the Go version declared in go.mod.
Run `go test -count=1 ./...`, `go vet ./...`, and the frontend tests
(`node --test *.test.mjs`, with shell expansion). Build the application and
release tool for the target architecture with `CGO_ENABLED=0` and
`go build -trimpath -ldflags=-buildid= -o hcm-linux-amd64 .` and
`go build -trimpath -ldflags=-buildid= -o hcm-release ./cmd/hcm-release`.
Set GOOS and GOARCH explicitly for cross builds. Embed assets are included in
the application binary. Record SHA-256 hashes and verify them over a separate
trusted channel before installing. A checksum alone does not authenticate a publisher.

## Isolated installation

1. Confirm the host, architecture, free space, port availability and intended
   data directory. Never point the Go process at a running Python database.
2. Create a dedicated system user `hcm-go` with no login shell. Create
   `/var/lib/hcm-go` owned by that user with mode 0700 and
   `/etc/hcm-go` owned by root with mode 0700. Keep the release root
   `/opt/hcm-go` root-owned and unwritable by the service.
3. Install the reviewed release tool at `/usr/local/bin/hcm-release` and the
   launcher at `/usr/local/libexec/hcm-go-launch` with mode 0755. Verify
   their hashes against the approved build first. Install the service unit
   from `deploy/hcm-go.service` only on the approved host.
4. Stage the verified application with
   `hcm-release install --root /opt/hcm-go --version VERSION --artifact FILE --sha256 HASH --public-key TRUSTED_PUBLIC_KEY --signature SIGNATURE`.
   Activate with `hcm-release activate --root /opt/hcm-go --version VERSION`.
   `hcm-release status --root /opt/hcm-go` validates the active checksum.
   Installation requires an Ed25519 signature over the version and artifact
   digest. Pin the public key through a separately trusted channel. The
   verification key must not come solely from the artifact download.
   On an offline signing host, use `hcm-release keygen --private-key PRIVATE --public-key PUBLIC`
   once and `hcm-release sign --version VERSION --artifact FILE --private-key PRIVATE --signature SIGNATURE`
   for each release. Keep the private key offline and access restricted.
   Existing key and signature files are never overwritten. Verify with
   `hcm-release verify --version VERSION --artifact FILE --public-key PUBLIC --signature SIGNATURE`.
5. For a clean installation, create a new directory using the bootstrap
   command below. It refuses existing directories. Enter the same Owner
   password twice through the secure prompt, with at least 15 characters.

   ```sh
   { systemd-ask-password 'Owner password'; systemd-ask-password 'Confirm Owner password'; } |
     runuser -u hcm-go -- /opt/hcm-go/releases/VERSION/hcm init-databases \
       --data-dir /var/lib/hcm-go/data --owner OWNER_USERNAME --telegram-id VERIFIED_NUMERIC_ID
   ```

   The schema-only bootstrap verifies registered fingerprints and creates
   one Owner. The schema requires a verified Owner Telegram ID.
   New installations require Admin authenticator enrollment. The Owner can
   review the administrator policy in Security settings. Existing installations
   with a missing policy also require enrollment until the Owner explicitly
   sets a policy through the protected settings flow.
   A failed bootstrap leaves its new directory for inspection. For an
   existing installation use the coordinated migration/restore procedure
   instead. Keep a verified encrypted backup before startup.
   Create `/etc/hcm-go/service.env` securely with mode 0600. Configure
   `GO_ADMIN_BIND` to an unused loopback address, `ADMIN_WEB_ORIGIN` to the
   exact HTTPS origin, `ADMIN_DB_PATH` and `DB_PATH` to the canonical files
   in the same data directory, and `FERNET_KEY` through the secret manager.
   Finance and Telegram are disabled by default. Enable finance explicitly
   only for an isolated migrated database. Keep Telegram disabled until a
   dedicated bot, verified single consumer and HTTPS ingress are approved.
   Configure trusted proxies and per-panel subscription bases only from
   verified values. Never copy secrets into the repository or command history.
6. Validate the unit with `systemd-analyze verify`, reload systemd and start
   only the approved isolated unit. Check loopback `/health`, service logs,
   schema integrity and authenticated workflows. Configure HTTPS ingress
   separately. Do not expose the loopback listener or panel management.

## Update and rollback

Stop the isolated service and verify a coordinated encrypted backup of both
databases and configuration before updating. Record the active version and
schema version. Install the new version under a new identifier, activate it,
then start the service and verify health and migration results. Keep the prior
binary and backup. To roll back a compatible binary, stop the service, activate
the recorded prior version and restart. If the database schema changed, use
the documented offline coordinated restore procedure after approval. Never
start an older binary against an incompatible schema or restore one database
alone. Keep the service stopped when evidence is uncertain.

## Uninstall

Stop and disable the approved isolated unit. Run
`hcm-release deactivate --root /opt/hcm-go` to remove the active pointer.
This retains releases, configuration and databases. Archive evidence and
backups securely. Remove the unit and launcher only after confirming ownership
and approval. Deleting data, keys, releases, users or firewall rules requires
separate explicit authorization. Deactivation alone does not stop a running
service.

## Release gates

The release tool checks local file integrity and refuses unmanaged roots,
overwrites and invalid versions. It supports detached signing and verification
with an operator-provided key. Publisher identity depends on independent key
pinning. The tool does not manage secrets, perform migrations or provide automatic rollback.
Serialize operator actions and restrict write access to root. Run clean
install, update, rollback, restore and uninstall on disposable Linux before
release. Live Telegram, public panel HTTPS, existing-session revocation,
independent security/accessibility review, resource limits, durability and
Legal & Compliance remain separate acceptance gates.
