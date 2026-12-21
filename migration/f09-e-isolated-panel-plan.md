# F09-E isolated 3x-UI installation plan

Status **Awaiting Owner approval**. No installation has been performed. F09-E remains pending live verification.

## Read-only VPS assessment

Checked through the previously pinned SSH connection on 2026-12-18.

| Resource | Observed |
| --- | --- |
| OS / architecture | Ubuntu 26.04, x86_64 |
| CPU | 1 logical CPU, load 0.13 / 0.10 / 0.09 |
| RAM | 1,849 MiB total, 1,273 MiB available |
| Swap | 2,047 MiB total, 54 MiB used |
| Storage | 20 GiB filesystem, 12 GiB available |
| Existing TCP listeners | SSH 22, loopback 30803, wildcard 8095, local DNS 53 |
| Other listeners | Local DNS, DHCP and local time service |
| Tools | ip, unshare, nsenter, OpenSSL, curl, tar, sha256sum, timeout, systemd-run available |

No Docker/Podman or existing test panel was found. Recheck resources and listeners immediately before work. Existing services and ports remain untouched.

## Proposed isolation

Use a uniquely named directory under /var/tmp for the lab, with root-only permissions. Keep the 3x-UI binary, SQLite database, logs, Xray assets, synthetic HCM database and temporary credentials within that directory. Set XUI_DB_TYPE=sqlite and explicit XUI_DB_FOLDER, XUI_LOG_FOLDER and XUI_BIN_FOLDER paths. Verify the pinned release actually honors these paths before starting it. Use a dedicated working directory and private filesystem mounts as needed to prevent writes to system paths.

Run the test panel and HCM in isolated network namespaces joined only by a private veth pair. Use namespace-local addresses, routes and hosts mapping; do not change host routing, firewall, DNS, system packages or existing units. Confirm namespace capabilities before proceeding. No default route from the lab. Restrict privileges after namespace setup, and bind the management interface only inside the lab. Access management through an authenticated SSH tunnel and a loopback-only relay. Do not expose the management port publicly.

Use unused lab ports such as 18443 for HTTPS management, 18444 for HTTPS subscriptions and 18445 for the dedicated VLESS test inbound. Verify availability inside the lab and on the host if any approved relay is needed. Create a single synthetic inbound and test client, with quota and expiry. Configure HCM panel permissions and private CIDR only for the isolated lab. Use a lab CA trusted only by the test processes and device, with matching certificate names. Never disable TLS verification.

The isolated lab verifies real 3x-UI behavior over private HTTPS. It cannot establish public internet reachability. If that gate is required, obtain separate Owner approval for a test domain, valid public certificate, narrowly scoped subscription/VPN ingress and source restrictions. Keep management private. Do not alter existing reverse proxies or firewall rules. If safe isolation or valid TLS cannot be established, stop.

## Release and installation sequence after approval

1. Recheck available memory, CPU, disk, ports and namespace support. Stop if existing service health deteriorates. Set lab resource limits, targeting at most 768 MiB combined RAM and 50% of one CPU, with bounded logs and a short test window. These are proposed limits; verify the host can enforce them.
2. Pin official MHSanaei/3x-ui release v3.12.0, linux-amd64. Download the release archive and matching SHA-256 from the official release page, verify the checksum, inspect archive paths and record the digest. Reconfirm release compatibility before execution. Do not run the global installer, updater or service installer.
3. Extract only into the lab directory. Create isolated namespaces and scoped configuration. Generate synthetic credentials in protected files without terminal output or shell history. Disable unnecessary outbound features and automatic updates. Verify all writable paths and listener bindings before opening access.
4. Start only lab processes, capture sanitized health evidence and verify the dedicated inbound. Configure HCM_XUI_SUBSCRIPTION_BASES with the lab's verified HTTPS subscription base and panel ID. Use isolated HCM schema v27 data and test credentials. Never copy production databases or secrets.
5. Follow the F09-E live verification runbook for authorized direct/subscription imports, renewal, expiry, revocation and duplicate protection. Use synthetic wallet funds. Record only redacted per-panel results and counts. Stop on uncertain outcomes and reconcile using the existing workflow.

## Cleanup

Stop only the recorded lab process IDs or uniquely named transient units. Verify ownership and paths before removing the lab namespaces, veth devices and loopback relay. Remove the exact lab directory, temporary credentials, certificates and synthetic databases after retaining sanitized evidence. Do not remove shared files, services or routes. Compare host listeners, service health, disk and memory with the baseline. If ownership or cleanup scope is uncertain, stop and report it.

## References

- Official release https://github.com/MHSanaei/3x-ui/releases/tag/v3.12.0
- Official environment settings https://docs.sanaei.dev/docs/reference/env-vars/
- Official subscription configuration https://docs.sanaei.dev/docs/config/subscription/

## Approval

Owner approval is required before installing or starting lab services. Public ingress, if needed, requires explicit approval of its scope. No production data changes, deployment, checkpoint or F09-E closure are authorized by this plan.
