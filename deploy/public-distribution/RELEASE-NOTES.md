# HCM Manager v1.0.1_hcm pre-release

This signed Linux candidate is intended for clean-VPS acceptance.

- Added the signed HCM SSL management menu, DNS-01 renewal and guarded revocation.
- Serialized domain changes with certificate operations and preserved custom TLS configurations.
- Improved guided installation progress and the Admin sign-in handoff.

Use the matching amd64 or arm64 archive and the provided install.sh with an
explicit local package path. Both archives contain signed manifests and
signed application binaries. Check the production release fingerprint through
a trusted channel.

The stable updater does not select pre-releases. Use the verified offline
procedure in UPDATE.md and ROLLBACK.md for application-only updates. Fresh
installation also installs the updated management tools and SSL workflow.

Live clean Ubuntu and Debian installation and reboot, native arm64 execution,
public HTTPS and certificate lifecycle, Telegram and isolated 3x-UI workflows,
upgrade/rollback, cross-VPS restore and target resource profiling remain pending.
Use disposable environments and dedicated test credentials.
