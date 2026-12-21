# Updates

Obtain the trusted public-key fingerprint independently. Verify the signed manifest and checksum list before executing package scripts. Make and verify a coordinated encrypted backup of both databases and the matching configuration.

On Linux, follow ROLLBACK.md for the offline update procedure. The optional dedicated HCM update worker requires separately configured root-owned units, a pinned public key and an approved GitHub repository. It refuses schema changes and requires Owner authorization. See HCM-ENHANCEMENTS.md for configuration.

Keep the previous release and backup. Check service health after activation. If the worker was interrupted, stop new update requests and review its protected status and journal before recovery. Never restore a single database.

Windows updates require an operator-controlled maintenance window. Follow WINDOWS-INSTALL.md in the Windows package.

## Interrupted Linux worker recovery

The worker writes a root-owned recovery journal before stopping the service.
After an interruption the dedicated path unit invokes recovery. The worker
checks the recorded schema and previous binary, reactivates the previous
release and checks its health. It does not resubmit the interrupted request.
The previous rollback target is retained.

If recovery cannot verify the schema or service health, the worker records
recovery_required and preserves recovery-required.json in the protected status
directory. New updates are blocked. Stop the update path unit, preserve the
journal, both releases and all backups, and inspect the service journal as root.
Use the coordinated offline recovery procedure in ROLLBACK.md. Do not remove
markers or retry until an authorized operator has reconciled the state.
