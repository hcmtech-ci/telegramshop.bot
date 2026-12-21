# Update, rollback and uninstall

Make and verify a coordinated encrypted backup of both databases and configuration. Record the active version and schema. Stop the service and confirm it is stopped. Verify the new package using the independently trusted signing fingerprint as described in INSTALL.md.

Run `sh update.sh --trusted-key-sha256 FINGERPRINT --backup-verified` as root. This stages and activates the new application only. It leaves the tool, unit, configuration and data unchanged. Restart the service and verify health and migration results.

For a schema-compatible rollback, stop the service, then run `sh rollback.sh --trusted-key-sha256 FINGERPRINT --backup-verified --version PREVIOUS_VERSION` from a verified package. Restart and verify health. If the schema changed, keep the service stopped and follow the coordinated offline restore procedure for both databases and configuration. Never start an incompatible binary or restore a single database.

## Coordinated offline restore

Keep the original application encryption key and backup recovery key in an offline secret store. The application key is needed to decrypt stored panel credentials. Keep a protected copy of the matching configuration and the intended encrypted archive. Confirm the target version supports the archive schema.

Stop all HCM writers and verify they are stopped. Preserve the current database pair, configuration and existing recovery evidence. In a private root terminal, use the installed compatible application binary with the following arguments. Replace the uppercase paths with absolute paths. The pre-restore archive path must be new and in a protected directory.

```sh
set +x
BACKUP_ENCRYPTION_KEY=$(systemd-ask-password 'Backup recovery key')
export BACKUP_ENCRYPTION_KEY
/opt/hcm-go/releases/VERSION/hcm restore-start DATA_DIRECTORY ARCHIVE PRE_RESTORE_ARCHIVE
unset BACKUP_ENCRYPTION_KEY
```

Read the warning and confirm only after checking the archive and financial impact. Restoring can discard transactions newer than the backup. The command requires a local terminal and creates a pre-restore archive. If interrupted, keep the service stopped and preserve the journal and both archives. Use the same binary, key and paths with `restore-status` to inspect state. Use `restore-recover` only after reviewing that state and its confirmation. Never remove restore markers manually.

Verify database ownership, integrity, active version and configuration before starting the service. Confirm authenticated health and reconcile financial and remote provisioning evidence before resuming workers. Keep backups and keys protected.

For uninstall, stop and disable the approved hcm-go unit and run `hcm-release deactivate --root /opt/hcm-go`. This retains releases, configuration and data. Removing files, accounts or data requires separate authorization.

