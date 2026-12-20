#!/usr/bin/env python3
"""Apply a validated Owner-staged backup while both app processes are stopped."""

from getpass import getpass
import sqlite3

from app.database.backup_runtime import (PENDING_RESTORE, BackupError, backup_directory,
                                         live_data_lock, local_lock, write_encrypted)
from app.services.backup_archive import (ARCHIVE_LIMIT, backup_cipher, create_archive, restore_data,
                                         validate_recovery, validated_snapshots)


def main():
    try:
        directory = backup_directory()
        pending = directory / PENDING_RESTORE
        if not pending.is_file():
            raise BackupError("No restore is staged in the Owner Restore page.")
        cipher = backup_cipher(getpass("Recovery key: "))
        current_cipher = backup_cipher()
        with live_data_lock(exclusive=True), local_lock(directory / ".restore-stage.sqlite3", exclusive=True):
            if pending.stat().st_size > ARCHIVE_LIMIT:
                raise BackupError("The staged archive is too large.")
            with validated_snapshots(pending.read_bytes(), cipher) as snapshots:
                owner = validate_recovery(snapshots)
                write_encrypted(directory / "pre-restore.backup.enc", create_archive(current_cipher, "pre-restore"))
                restore_data(snapshots, owner)
            try:
                pending.unlink()
            except OSError:
                print("Restore committed. The encrypted staging file could not be removed.")
                return
    except BackupError as error:
        raise SystemExit(str(error)) from None
    except (OSError, sqlite3.Error):
        raise SystemExit("Restore could not complete. SQLite rolled back any uncommitted data changes.") from None
    print("Restore committed. The local Owner login was preserved and sessions were revoked.")


if __name__ == "__main__":
    main()
