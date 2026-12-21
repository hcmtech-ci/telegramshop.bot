# Encrypted backups and recovery

## Configure backups

1. Generate a dedicated Fernet key on a trusted machine. For example, with the installed app virtual environment:

   ```sh
   .venv/bin/python -c 'from cryptography.fernet import Fernet; print(Fernet.generate_key().decode())'
   ```

2. Add the key as `BACKUP_ENCRYPTION_KEY` to the private startup environment of the Admin Web App. Store a secure offline copy of **both this recovery key and the original `FERNET_KEY` outside the VPS**. The original Fernet key decrypts panel passwords and host-monitoring tokens after recovery. Keep previous recovery keys for any backups encrypted before a rotation. Keep the bot token in your separate deployment secrets.
3. Set `BACKUP_DIR` to a private directory owned by the application account, mode `0700`. It defaults to the repository's ignored `backups/` directory. The Owner's Telegram ID comes from the active Owner web account. From that Telegram account, start a chat with the configured bot before launching the updated Admin Web App.
4. Start the updated bot and Admin Web App with the same `DB_PATH` and `ADMIN_DB_PATH`. The scheduler runs in the web process. An absent backup key or `BACKUP_SCHEDULER_ENABLED=0` leaves scheduling disabled.

## Schedule and retention

The scheduler creates a full backup per 15-minute interval and a separate full backup per UTC day, starting at midnight UTC (06:30 Yangon). After downtime it handles the current interval and day. Failed operations are retried, and the scheduler attempts to notify the Owner. Each archive contains only the manifest and standalone SQLite snapshots. Payment QR BLOBs are already inside the shop snapshot. The 3x-UI server uses its own backup system.

The local directory retains three successful interval archives and seven successful daily archives, plus the current candidate during delivery and the separate latest pre-restore archive. Telegram keeps the same three and seven backup attachments in reusable Owner-chat messages. Telegram restricts bot deletion of messages older than 48 hours, so after the corresponding slots fill the scheduler replaces the attachment in the oldest slot. Telegram may not notify on a message edit. The previous local archive is pruned only after the replacement is validated and Telegram confirms delivery. The 49 MB encrypted file cap stays below the cloud Bot API limit. Oversized backups are reported as failed and prior backups are kept. [Telegram Bot API message editing and deletion](https://core.telegram.org/bots/api#editmessagemedia)

Keep `delivery-state.sqlite3` in the private backup directory across ordinary redeployments to reuse the same Telegram message IDs. When moving the same Owner and bot to a new VPS, transfer the private backup directory separately while the old web process is stopped if you want to keep its slot history. The delivery catalog is host-local and is not inside the app-data archive.

## Restore app data

1. On a new VPS use [installer restore mode](install.md#restore-onto-a-replacement-vps) with the matching app version and original keys. For manual setup, initialize clean databases and bootstrap a local recovery Owner, configure the original `FERNET_KEY` and a valid `BACKUP_ENCRYPTION_KEY` for the pre-restore backup, and set `BACKUP_SCHEDULER_ENABLED=0` until recovery is complete. Start only the web app to stage the archive. Use a private database directory on a local filesystem with SQLite rollback journals. Keep other writers disconnected during restore.
2. Sign in as Owner and open **Restore app data**. Upload the encrypted backup and enter its recovery key. Allow a multipart request up to 50 MB at the HTTPS reverse proxy, and exclude request bodies from logs. The page verifies the key, manifest, hashes, schema, database integrity and recovery Owner compatibility. It stages only the original encrypted bytes. No live data changes at this step.
3. Stop the customer bot and Admin Web App. From the repository root, run this as the application service account with the same configuration:

   ```sh
   .venv/bin/python -m scripts.restore_backup
   ```

   Enter the archive's recovery key at the hidden prompt. The command refuses to run while either service holds the shared data lock. It revalidates the staged archive, creates and checks `pre-restore.backup.enc`, then replaces both databases' table data in one SQLite rollback-journal transaction. If the transaction fails, SQLite rolls back the changes. The pre-restore archive can also be restored through the same procedure.
4. Re-enable the backup scheduler if paused, restart both services, and sign in again with the **local recovery Owner login**. This login is preserved, other archived Admin accounts are restored, and sessions are revoked. If the local Owner username or Telegram ID matches an archived Admin, staging fails. Use a distinct recovery Owner username and Telegram ID on a clean destination, then stage the archive again.

Archive schema must match the destination. If the active installation is damaged or has a different schema, use a clean destination initialized with the matching application schema before moving restored data into production. Keep the recovery keys out of Telegram and out of uploaded file names or captions.

See the [account security guide](account-security.md#emergency-owner-recovery-over-ssh) for Owner 2FA recovery. Restore preserves the recovery Owner’s local factor and codes, revokes all sessions, and clears archived Admin recovery codes.
