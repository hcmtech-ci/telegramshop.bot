# Install Telegram Shop on a VPS

Use a private interactive terminal on an Ubuntu or Debian VPS with systemd and Python 3.10 or newer. The installer supports a trusted checkout or a commit-pinned GitHub download.

## Before you start

For a base domain such as `example.com`, publish these public DNS records:

| Hostname | A record | AAAA record |
| --- | --- | --- |
| `admin.example.com` | VPS public IPv4 | VPS public IPv6, if reachable |
| `mini.example.com` | VPS public IPv4 | VPS public IPv6, if reachable |

Use direct DNS records with proxying disabled. Every published address must reach this VPS. Remove stale AAAA records and wait for DNS changes to propagate. Allow inbound TCP **80** and **443** at both the provider firewall and the VPS firewall. If UFW is already active, the VPS rules can be added with `sudo ufw allow 80/tcp` and `sudo ufw allow 443/tcp`. Keep the internal application port private. Free ports 80 and 443 on fresh installations. The wizard accepts the Nginx listeners it already manages.

Have a Let’s Encrypt contact email, the bot token and public username, and the Owner username and numeric Telegram ID ready. The recovery Owner password accepts 6–128 characters.

## Start the installer

**From a checkout**, run this from the project root:

```bash
sudo bash install-python.sh
```

**From an empty directory**, replace `PASTE_THE_REVIEWED_COMMIT_SHA` with the full 40-character SHA of a published commit that contains the streamed installer. Run this in Bash:

```bash
revision=PASTE_THE_REVIEWED_COMMIT_SHA
installer_url="https://raw.githubusercontent.com/hcmtech-ci/telegramshop.bot/$revision/install-python.sh"
TELEGRAMSHOP_INSTALL_REVISION="$revision" bash <(
  curl -fsSL "$installer_url" ||
    printf '\n%s\n' 'printf "Could not download install-python.sh. Check GitHub access and the commit SHA.\n" >&2; exit 1'
)
```

Use the same SHA in both places. The process-substitution path carries only the script bytes, so the installer needs the SHA supplied separately. Run the outer Bash command as your usual user. The launcher uses sudo through the terminal, downloads the full archive for that SHA into a private temporary directory, and opens the same wizard as a checkout. It cleans up that directory when setup exits. The command needs Bash and curl, plus sudo if you are outside a root shell. Source download or extraction errors report a root-only log under `/var/log/telegramshop-source.*.log`.

## Fresh installation

1. Choose **1 · Fresh Install**. Enter the base domain, contact email, bot settings, and Owner credentials. The wizard hides the token and password. It retries an invalid field twice and restarts the wizard on the third invalid entry. Ctrl+C or end of input exits.
2. Confirm the summary showing the installation mode, both hostnames, and the required ports. Package installation and system changes begin after confirmation. The wizard installs missing system packages and Python dependencies, sets up the service account and two systemd units, migrates blank databases, and seeds the Owner. Plans, payment accounts, panels, and customer records start empty.
3. Stop any old bot instance using the same token before answering **yes** to start services. If you choose to start them later, run:

   ```sh
   sudo systemctl enable --now telegramshop-admin.service telegramshop-bot.service
   sudo systemctl status telegramshop-admin.service telegramshop-bot.service
   ```

4. Open the Admin login at `https://admin.<base-domain>/login`. Press **Start** in the Telegram bot from the Owner account once so Telegram can deliver private backups and alerts. The bot’s **Open Shop** button uses `https://mini.<base-domain>/mini`. To add a menu button or Main Mini App, register that URL manually in BotFather. See the [Mini App guide](mini-app.md).
5. Use a secure transfer or password vault to save the `FERNET_KEY` and `BACKUP_ENCRYPTION_KEY` values from `/opt/telegramshop.bot/.env` off the VPS. Keep them available for recovery. Avoid pasting them into chats, tickets, or shell commands.

Code and the virtual environment live under `/opt/telegramshop.bot`. Databases and encrypted backups live under `/var/lib/telegramshop/database` and `/var/lib/telegramshop/backups`. Runtime secrets are in the app account’s mode-0600 `.env`. The Owner password is passed to setup through stdin and stored as a hash in the Admin database.

## HTTPS and renewal

Nginx serves the HTTP-01 challenge on TCP 80 and redirects other requests to TCP 443 once HTTPS is configured. Certbot obtains one Let’s Encrypt certificate covering both names. Both hosts proxy to the app on `127.0.0.1`. The Mini App host serves `/mini` and its subpaths only.

The internal app uses TCP **8080** by default. If that port is occupied during fresh installation or restore preparation, the wizard suggests a free port. Press Enter to accept it or enter another unused TCP port from 1024 to 65535. Leave the existing listener running. The selected port appears in the setup summary and is saved as `ADMIN_WEB_PORT` in the protected `.env`. Apply the same port to every upstream if adapting the Nginx templates for a manual deployment.

The wizard verifies trusted TLS for both hostnames. When the Admin Web App runs, the wizard checks that its systemd process owns the configured loopback listener and that both the Admin login and Mini App return HTTP 200 over their public HTTPS URLs from the VPS. If the VPS cannot reach its own public IP, check the URLs from another network to distinguish that routing limitation from a broken deployment. If you leave the app stopped, the wizard reports the routes as unavailable and prints the start commands. A 502 usually means Nginx cannot reach the app. Check `sudo systemctl status telegramshop-admin.service`.

Bot startup is checked separately by verifying that its systemd process stays active. Press **Start** in Telegram to verify the bot replies. Certbot’s timer renews the certificate using the same webroot and reloads Nginx after renewal.

```sh
sudo systemctl status certbot.timer
sudo journalctl -u certbot.service
```

Keep public DNS and TCP 80/443 in place for renewal. For manual proxy deployments, use the [Admin Nginx template](admin-nginx.conf.template), [Mini App Nginx template](mini-app-nginx.conf.template), and [ACME template](acme-nginx.conf.template). Preserve the Origin header, Admin restore upload limit, and customer route restriction. Keep authorization headers, cookies, and request bodies out of proxy logs.

## Resume setup or verify an existing installation

```sh
sudo bash install-python.sh
```

From an empty directory, rerun the same commit-pinned command above. Choose **3 · Resume Setup** when offered. A recognized partial install reuses the domain, bot settings, keys, and saved contact email. Enter the Owner password again if database setup did not complete. A recognized completed install goes straight to confirmation and verifies HTTPS and service status without replacing the code or databases. Use the separate deployment procedure for code updates.

Resume and reruns reuse the saved internal port. Older installations without `ADMIN_WEB_PORT` use 8080. If a different service has taken the saved port while Telegram Shop is stopped, identify it with `sudo ss -ltnp 'sport = :8080'` (substitute the saved port). Resolve the conflict with that service’s operator before retrying. Coordinate any deliberate Telegram Shop port change across the app configuration and both Nginx upstreams.

If a stage fails, the wizard prints the stage, its root-only log path under `/var/log/telegramshop-install.*.log`, and a retry instruction. Read the exact reported log with `sudo less /var/log/telegramshop-install.<suffix>.log`. If Certbot reports a timeout or authorization error, verify both DNS names from outside the VPS, disable DNS proxying, remove unreachable AAAA records, and check TCP 80 ingress in both firewalls. Open TCP 443 for HTTPS. After correcting the problem, run the same installer command. Matching Nginx configuration and valid certificates are reused.

If there is an unexpected existing path, a changed proxy or service configuration, or databases without a recognized setup checkpoint, stop. Preserve the protected `.env`, both database files and any SQLite sidecars, the backup directory, and installation markers. For a cold snapshot, stop the corresponding app services before copying the database directory as a whole. Inspect the log and use the [backup and recovery guide](backups-and-restore.md). For a failed blank installation whose state cannot be established, prepare a clean VPS while retaining the partial installation for diagnosis. Avoid deleting databases or creating completion markers by hand.

## Prepare a replacement VPS for backup restore

```sh
sudo bash install-python.sh
```

From an empty directory, use the commit-pinned command above.

1. Choose **2 · Prepare for Backup Restore** and enter the original `FERNET_KEY` and `BACKUP_ENCRYPTION_KEY` from secure storage. Use a recovery Owner username and Telegram ID that do not conflict with an archived Admin account. Stop the old bot before using the token on the replacement VPS.
2. The wizard starts only the Admin Web App for recovery. The bot stays stopped and backup scheduling remains disabled. Sign in at `https://admin.<base-domain>/login` with the recovery Owner and stage the archive in **Restore app data**.
3. Follow the [backup and recovery guide](backups-and-restore.md) and apply the staged restore with both services stopped:

   ```sh
   sudo systemctl stop telegramshop-admin.service telegramshop-bot.service
   sudo -u shopbot -- sh -c 'cd /opt/telegramshop.bot && exec .venv/bin/python -B -m scripts.restore_backup'
   ```

4. After restore succeeds, privately set `BACKUP_SCHEDULER_ENABLED=1` in `/opt/telegramshop.bot/.env`, preserving ownership and mode 0600. Enable and start both services:

   ```sh
   sudo systemctl enable --now telegramshop-admin.service telegramshop-bot.service
   ```

Use the local recovery Owner credentials after restore. The archive key can differ from the configured backup key if an older archive predates key rotation. Monitoring agents remain a separate [panel VPS installation](host-monitoring.md).

For 2FA enrollment, trusted proxy settings, and emergency Owner recovery, see [Account security](account-security.md).

## Reset an existing Owner password

Run the reset in a private terminal. It asks for the new password twice and revokes existing Owner sessions.

```sh
sudo -u shopbot -- sh -c 'cd /opt/telegramshop.bot && exec .venv/bin/python -B -m app.services.admin_auth reset-owner-password'
```
