# Install Telegram Shop on Ubuntu or Debian

Run the wizard from a trusted checkout in a private interactive terminal on an Ubuntu or Debian VPS with systemd and Python 3.10 or newer.

## Set up DNS and ports

Choose one base domain, for example `example.com`. Publish the following public DNS records before running the wizard.

| Hostname | A record | AAAA record |
| --- | --- | --- |
| `admin.example.com` | VPS public IPv4 | VPS public IPv6, if reachable |
| `mini.example.com` | VPS public IPv4 | VPS public IPv6, if reachable |

Use direct DNS records rather than a proxy or CDN during validation. Every published address must reach this VPS. Remove stale AAAA records. Allow inbound TCP **80** and **443** through the provider firewall and the VPS firewall. Keep TCP 8080 private. Free any existing listeners on 80 and 443 for a fresh install. The installer accepts its managed Nginx listeners on a rerun.

```sh
sudo bash install.sh
```

1. Enter the base domain and confirm the two derived hostnames. Confirm TCP 80 for HTTP-01 and enter a Let’s Encrypt contact email.
2. The wizard checks local port listeners and compares public A and AAAA answers from a public resolver against the VPS addresses. It stops with the failing check if either hostname or port is unsuitable.
3. Nginx serves HTTP-01 challenge files on port 80. Certbot obtains one Let’s Encrypt certificate covering both hostnames. The installer verifies a trusted TLS connection to each hostname before reporting success. Once HTTPS is configured, Nginx redirects other HTTP requests to port 443. The Mini App hostname serves only `/mini` and its subpaths. Both apps use the existing backend on `127.0.0.1:8080`. [Certbot webroot and renewal documentation](https://eff-certbot.readthedocs.io/en/stable/using.html)
4. Choose a fresh installation or restore preparation. Enter the bot token, public bot username without `@`, Owner username, password and confirmation, and numeric Telegram ID. The wizard stores the public origin settings, installs an unprivileged virtual environment, runs migrations on blank databases, and seeds only the Owner. Plans, payment accounts, panels, and customer records start empty.

- **Fresh installation** generates two independent Fernet-format keys. Securely transfer `FERNET_KEY` and `BACKUP_ENCRYPTION_KEY` from the protected `.env` into off-VPS recovery storage. The wizard does not print their values.
- **Prepare for restore** requires both original keys and uses them as entered. This mode pauses the backup scheduler. Prepare a recovery Owner username and Telegram ID that do not conflict with an archived Admin account. The local recovery Owner login survives the restore.

Installed code and the virtual environment live under `/opt/telegramshop.bot`. Database and backup storage are separated under `/var/lib/telegramshop`. Runtime secrets go in `/opt/telegramshop.bot/.env`, owned by the app account with mode `0600`. The Owner password is hashed during installation without writing the plaintext into that file. The installer registers `telegramshop-bot.service` and `telegramshop-admin.service`. The scheduler runs inside the Admin Web App process. Neither service is started by the installer.

## Certificate renewal and reruns

The installer enables `certbot.timer`. Certbot reuses the port 80 webroot and reloads Nginx after successful renewal. Keep both public DNS records and the challenge route in place. Inspect renewal with `systemctl status certbot.timer` and `journalctl -u certbot.service`. [Certbot renewal documentation](https://eff-certbot.readthedocs.io/en/stable/using.html#renewing-certificates)

After a certificate failure, correct DNS or firewall access and rerun with the same base domain. The wizard reuses matching Nginx configuration and an existing valid certificate. It leaves other Nginx site files and certificate lineages alone. A rerun after successful installation verifies HTTPS and the renewal timer without rerunning app setup or migrations.

If installation stopped after writing the protected `.env` but before creating any database files, rerun with the same base domain and enter the Owner password again. The installer reuses the saved configuration and keys, repairs source-directory access for `shopbot`, and checks module discovery as that account before migration. If the database directory already contains files, provisioning stopped before a complete `.env` was saved, or the existing layout does not match, retain the partial installation and back up its data before repairing it.

For an existing manually managed proxy, integrate the templates and public origin settings into that deployment after taking a backup. The templates use `__DOMAIN__` and `__SHOP_DOMAIN__` for the two hosts and `__CERT_NAME__` for the certificate lineage under `/etc/letsencrypt/live/`. Preserve the request Origin header, the Admin restore upload limit, and the restriction to Mini App routes on the customer host. Keep authorization headers, cookies, and request bodies out of proxy logs. [Nginx proxy directives](https://nginx.org/en/docs/http/ngx_http_proxy_module.html)

## Start a fresh installation

The old bot instance must be stopped before polling with its token on a new VPS. Start the new bot first:

```sh
sudo systemctl enable --now telegramshop-bot.service
```

Open the bot in Telegram from the Owner's account and press **Start** once. Telegram requires this initial conversation before the bot can send the Owner private backup files or alerts. Then start the Admin Web App and open `https://admin.<base-domain>/login`.

```sh
sudo systemctl enable --now telegramshop-admin.service
```

To add a Telegram menu button or Main Mini App, register `https://mini.<base-domain>/mini` in BotFather. The installer cannot make that Telegram configuration change. The bot's **Open Shop** button already uses this URL. See the [Mini App guide](mini-app.md).

## Reset an existing Owner password

Run this command in a private terminal on an updated installation. Enter the new Owner password twice at the hidden prompts. The reset revokes existing Owner sessions. Usernames, Telegram IDs, and Admin accounts retain their existing settings.

```sh
sudo -u shopbot -- sh -c 'cd /opt/telegramshop.bot && exec .venv/bin/python -B -m app.services.admin_auth reset-owner-password'
```

## Restore onto a replacement VPS

The recovery Owner password accepts 6–128 characters. Existing Admin accounts still require at least 15 characters when their passwords are set.

1. Stop the old bot instance before using the same token on the new VPS. If moving the Telegram backup slot catalog as well, stop the old Admin Web App before transferring that catalog and its encrypted files.
2. After installing with mode 2 and configuring HTTPS, start only the Admin Web App with `sudo systemctl start telegramshop-admin.service`. Sign in with the recovery Owner credentials and stage the encrypted archive from **Restore app data**.
3. Follow the [backup and recovery guide](backups-and-restore.md). Stop the Admin Web App and make sure the customer bot is stopped. Apply the staged restore using the app account:

   ```sh
   sudo systemctl stop telegramshop-admin.service telegramshop-bot.service
   sudo -u shopbot -- sh -c 'cd /opt/telegramshop.bot && exec .venv/bin/python -B -m scripts.restore_backup'
   ```

4. After restore succeeds, change `BACKUP_SCHEDULER_ENABLED=0` to `1` in the private `.env`, preserving its ownership and mode. Enable and start both services. Sign in with the local recovery Owner credentials. The archive recovery key may differ from the key now configured for new backups if you used an earlier key before rotation.

Monitoring agents remain a separate installation on the panel VPSs. See the [host monitoring guide](host-monitoring.md) if you choose to deploy them.
