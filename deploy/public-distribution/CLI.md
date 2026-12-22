# HCM Manager command line

On native Linux, run hcm for the interactive menu or hcm help for commands.
The menu and status request sudo to read the protected polling configuration.
Protected operations request sudo when needed. Owner API operations require
an authenticated Owner password and optional authenticator/recovery code.
Secrets are entered privately and are never passed as command arguments.

~~~sh
hcm start
hcm stop
hcm restart
hcm status
hcm logs
hcm check-update
hcm update
hcm rollback
hcm admin
hcm telegram
hcm domain
hcm backup
hcm restore
hcm info
hcm emergency-stop
hcm repair
hcm uninstall
hcm version
hcm help
~~~

The Go service hosts Telegram polling in-process. Status reports whether
polling is configured and whether the service is running; it cannot establish
Telegram delivery. Update availability is last verified by check-update and
expires after 15 minutes. Logs show timestamped event categories without
raw messages. For deeper diagnostics use a protected administrator session
and review logs privately.

Update and rollback request the existing signed worker through the Owner API.
They require a running service, verified release metadata and a supported
rollback target. Check status before retrying an uncertain request. Schema
changes require an offline coordinated upgrade. Admin changes the current
Owner password and revokes sessions. Telegram settings use the existing
validated, encrypted settings API; restarting applies the polling change.
Emergency Stop pauses configured protected operations. Release the stop in
the authorized Web console. It does not terminate existing VPN tunnels.

Domain changes are supported for the dedicated managed Caddy installation.
External proxy installations require an operator-managed proxy and protected
origin configuration. Domain changes retain a protected copy of the old
configuration and attempt rollback if TLS validation fails. Backups stop
only HCM briefly and encrypt both databases and configuration. Restore
requires explicit confirmation and leaves HCM stopped on failure. Follow
ROLLBACK.md for interrupted restores. Repair restores only missing signed
managed files and refuses changed files. Uninstall removes verified service
integration after confirmation and retains data, configuration, backups,
releases and the signed installer.

## Windows

Use an elevated terminal for service operations. Open a new terminal after
installation so the HCM bin directory is on PATH. Supported commands are
hcm version, status, start, stop, restart, logs, info, uninstall and help.
Other actions use the authorized Web console or WINDOWS-INSTALL.md offline
procedures. The native Windows update worker is unavailable. Native service
execution requires acceptance on a Windows host.

## Docker Compose

From the reviewed Compose project directory, use the supplied hcm-docker.sh
with HCM_COMPOSE_FILE set to the approved Compose file if needed. Docker
access grants host-level privileges.

~~~sh
HCM_COMPOSE_FILE=migration/go-prototype/compose.hcm.yaml sh hcm-docker.sh status
HCM_COMPOSE_FILE=migration/go-prototype/compose.hcm.yaml sh hcm-docker.sh start
HCM_COMPOSE_FILE=migration/go-prototype/compose.hcm.yaml sh hcm-docker.sh stop
HCM_COMPOSE_FILE=migration/go-prototype/compose.hcm.yaml sh hcm-docker.sh restart
HCM_COMPOSE_FILE=migration/go-prototype/compose.hcm.yaml sh hcm-docker.sh version
~~~

The wrapper requires a trusted Compose project and its environment file.
It does not remove volumes. Use the authorized Web console for protected
application actions. Container updates and rollback require a verified pinned
image digest, coordinated backups and an operator-controlled maintenance
window. See the deployment guide. No native update worker runs in containers.

## SSL certificates

Use `sudo hcm ssl` after the backend is running. Select acme.sh issuance
for both configured hostnames. Choose standalone HTTP-01 or scoped Cloudflare
DNS-01, or import a trusted pair.
The proxy activates only after the chain, key and both HTTPS routes verify.
Scheduled renewal uses the same acme.sh certificate and validates it before
activation. Existing Certbot DNS-01 lineages remain usable for renewal and
recovery. Managed HTTPS failures preserve the backend and database.
