# HCM v1.0.0_hcm deployment preparation

No production signing, publication or installation is performed by these instructions. Obtain Owner approval for each target host. Keep the original databases and encryption keys.

## Linux update worker

The optional worker is intended for the dedicated systemd HCM Go service only. It never restarts 3x-UI or Xray. The service account can write only the request queue; the root-owned worker independently verifies signed manifests, artifact hashes and the existing application signature. It refuses schema changes and downgrades except the recorded previous version. Schema-changing upgrades require the offline procedure in public-distribution/ROLLBACK.md.

Configure a public repository using `HCM_PUBLIC_RELEASE_REPO=OWNER/REPO`, an independently pinned PEM key path `HCM_RELEASE_PUBLIC_KEY`, and its SHA-256 `HCM_RELEASE_KEY_SHA256`. Obtain the fingerprint independently. Never trust a key downloaded with a release. Stable releases must publish the architecture-specific assets produced by scripts/prepare-update-assets.py. The release tag must match the signed manifest and embedded binary version.

An operator must install the reviewed update-worker.py at /usr/local/libexec/hcm-update-worker.py, owned by root and not writable by the application. Install hcm-update.service and hcm-update.path under /etc/systemd/system. Create /var/lib/hcm-update-queue owned by hcm-go with mode 0700, /var/lib/hcm-update-status owned by root with mode 0755, and /var/lib/hcm-update-backups owned by root with mode 0700. Initialize status.json as root with `{"state":"idle"}` and mode 0644. In the protected service.env set `HCM_UPDATE_QUEUE_DIR=/var/lib/hcm-update-queue` and `HCM_UPDATE_STATUS_FILE=/var/lib/hcm-update-status/status.json`. Ensure the HCM service sandbox permits writing the queue using a dedicated ReadWritePaths drop-in. The worker also needs the existing BACKUP_ENCRYPTION_KEY and canonical DB_PATH in service.env. Configure HCM_UPDATE_HEALTH_URL only for the dedicated loopback HCM health endpoint if it differs from http://127.0.0.1:8095/health.

After reviewing permissions and taking a backup, run `systemctl daemon-reload` and `systemctl enable --now hcm-update.path` on the approved host. These are explicit operator actions. Check the worker journal and status file without exposing environment values. Update and rollback require Owner reauthentication. Interrupted or failed recovery requires operator review; do not restore a single database. Disable the path unit to prevent new requests. Existing encrypted backups and releases remain intact.

Automatic checking is enabled by default while an Owner workspace is open. Installation is manual. Beta and scheduled installation are currently unavailable pending separate worker support and acceptance testing. Owner notification controls currently apply to the in-app indicator only.

## Containers

From migration/go-prototype, copy .env.hcm.example to .env.hcm and protect it. Supply generated keys and the exact HTTPS origin through the local secret-management process. Configure HTTPS at a trusted reverse proxy. Build with `docker compose -f compose.hcm.yaml build`. Initialize a fresh named volume using `docker compose -f compose.hcm.yaml run --rm --no-deps hcm init-databases --data-dir /data/database --owner OWNER --telegram-id VERIFIED_ID` and enter the password at the protected prompt. Then use `docker compose -f compose.hcm.yaml up -d` and `docker compose -f compose.hcm.yaml ps`. This procedure needs a Docker/Compose host and is not a substitute for the native Linux update worker.

Before container updates, stop writers, make and verify an encrypted coordinated backup and retain the previous image digest. Pin the replacement image by verified digest, recreate only the HCM service, and check health. Roll back to the previous digest only when the database schema is compatible. Never use `down -v` for an update. The named volume retains data across container replacement. Build arguments allow independently pinned base image digests.

## Platform and publication boundaries

Linux systemd is the primary native installation path. Windows service mode is available in the Windows build; use a protected ProgramData/HCMManager/service.env and an administrator-installed service named HCMManager running `hcm.exe windows-service`. Native Windows service execution requires separate acceptance. Containers require Docker and Compose. No platform is claimed supported until its native acceptance has passed.

Private source includes application, tests, migrations, internal evidence and development tooling. Public releases contain only reviewed installers, binaries, signatures, public verification material, checksums and public documentation. Do not include service.env, database files, backups, credentials, private signing keys or internal evidence. Keep signing keys offline under Owner control. Never publish rehearsal signatures.
