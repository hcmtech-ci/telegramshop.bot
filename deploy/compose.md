# Run Telegram Shop with Docker Compose

Use Docker Engine with Compose v2 on Linux, or Docker Desktop on Windows or macOS. On Windows, select **Linux containers**. Use current Docker packages and Compose **2.30 or later** for literal environment-file values. Run the commands from the repository root. The Ubuntu/Debian [installer](install.md) remains available. [Docker Compose installation](https://docs.docker.com/compose/install/)

## First startup

1. Copy `.env.compose.example` to `.env.compose` and `.env.compose-owner.example` to `.env.compose-owner`. In PowerShell use `Copy-Item`. On Linux or macOS use `cp` and restrict both files with `chmod 600 .env.compose .env.compose-owner`. On Windows keep them in a private directory protected by your account's NTFS permissions. Keep the literal `NAME=value` format without surrounding quotes.
2. Set the Telegram bot token, Owner username, positive numeric Owner Telegram ID, and HTTPS Admin origin. For a new shop, generate **two independent Fernet keys** by running the following command twice. Save them off-host as well as in `.env.compose`. For an existing shop, use the original keys.

   ```sh
   docker compose build init
   docker compose run --rm --no-deps --entrypoint python init -c "from cryptography.fernet import Fernet; print(Fernet.generate_key().decode())"
   ```

3. Set the initial Owner password in `.env.compose-owner` to 6–128 characters. That file is only read by the initialization service. To enable the Mini App, set a different HTTPS origin and the public bot username without `@`. Use origins without paths or trailing slashes. Set `BACKUP_SCHEDULER_ENABLED=0` during a move or while you are preparing a restore.
4. Validate the Compose configuration without printing the resolved secrets, then start it.

   ```sh
   docker compose config --quiet
   docker compose up -d
   docker compose ps -a
   docker compose logs --tail=50 init admin bot
   ```

The two initialization containers should exit successfully. They prepare private data directories, run additive SQLite migrations while the runtime services are stopped, and bootstrap the Owner only if no Owner exists. The Admin container should become healthy. Confirm the bot responds to `/start` from the Owner's Telegram account. Keep only one bot process polling the token. Once Owner creation succeeds, delete the private `.env.compose-owner` file and remove the stopped bootstrap container with `docker compose rm -f init` to remove the password from its container metadata.

If startup fails, check the initialization logs. To retry setup or update the image, stop both runtime services first so the initializer can obtain its exclusive database lock.

```sh
docker compose stop bot admin
docker compose build init
docker compose up -d
```

For an ordinary restart of existing containers use `docker compose restart admin bot`. Databases, scheduler state, and encrypted backup files live in the `shop-data` named volume. Keep the same Compose project name to reuse it. `docker compose down` preserves it. Avoid `down --volumes` or volume-pruning commands on data you need.

## Public HTTPS

The Admin container publishes HTTP only on host loopback `127.0.0.1:8080`. Run a TLS reverse proxy on the same host or Docker Desktop machine. Point the Admin and Mini App DNS records to that host and allow inbound TCP 80 and 443. Keep 8080 private. Use the exact public HTTPS origins entered in `.env.compose`.

This host-side Caddy configuration is an example. Replace the two names with your own. Omit the Mini App block if you leave the Mini App disabled. Caddy handles certificate issuance and HTTPS redirects for public DNS names when the server is reachable. [Caddy automatic HTTPS](https://caddyserver.com/docs/automatic-https)

```caddyfile
admin.example.com {
    reverse_proxy 127.0.0.1:8080
}

mini.example.com {
    @mini path /mini /mini/*
    handle @mini {
        reverse_proxy 127.0.0.1:8080
    }
    handle {
        respond 404
    }
}
```

Preserve the browser's `Origin` header and public request host. The app validates the exact Origin for writes and uses HTTPS forwarding information for the Mini App. If using Nginx on the host, adapt the existing [Admin](admin-nginx.conf.template) and [Mini App](mini-app-nginx.conf.template) templates with your hostnames and certificates. Keep the Admin restore upload allowance at 50 MB and authorization headers, cookies, and request bodies out of proxy logs. Sign in at `https://admin.example.com/login`. The customer's Mini App URL is `https://mini.example.com/mini`. Configure that URL manually in BotFather if enabling a Telegram menu button or Main Mini App.

## Move an existing installation

For a native install or another Docker host, use a new destination volume. Keep an off-host encrypted backup and the original `FERNET_KEY` and `BACKUP_ENCRYPTION_KEY`. Use the same Telegram bot token for a straight move. Stop the old bot and Admin service before copying data so there are no active SQLite writers or competing backup schedulers.

To retain the existing Owner and scheduler state, make a **cold copy** of the complete database and backup directories. Native paths are normally `/var/lib/telegramshop/database` and `/var/lib/telegramshop/backups`. Include SQLite sidecars if present, along with `delivery-state.sqlite3` and the encrypted backup files. Preserve the directory structure, transfer privately, and unpack into a private staging folder outside the checkout. Never copy live SQLite files or put the data into the image or Git. Carry over any non-default public configuration separately.

With the destination runtime services still stopped, build the image and create the private destination directories.

```sh
docker compose build init
docker compose run --rm --no-deps volume-init
docker compose run -d --no-deps --name telegramshop-import volume-init sleep infinity
```

From the Compose checkout, replace the source paths below with the actual private staging paths. Confirm this is a new, empty destination volume before copying.

```sh
docker cp /path/to/staging/database/. telegramshop-import:/var/lib/telegramshop/database/
docker cp /path/to/staging/backups/. telegramshop-import:/var/lib/telegramshop/backups/
docker exec telegramshop-import chown -hR 10001:10001 /var/lib/telegramshop/database /var/lib/telegramshop/backups
docker exec telegramshop-import find /var/lib/telegramshop/database /var/lib/telegramshop/backups -type d -exec chmod 0700 {} +
docker exec telegramshop-import find /var/lib/telegramshop/database /var/lib/telegramshop/backups -type f -exec chmod 0600 {} +
docker rm -f telegramshop-import
```

Keep the old installation stopped and intact until you verify the imported Owner can sign in and the bot and Mini App work on the destination. Then enable the backup scheduler in the destination configuration if desired. If instead you only have an encrypted app backup, use the documented [backup and restore workflow](backups-and-restore.md). For the offline restore command on Compose, stop both runtime services and run `docker compose run --rm --no-deps admin python -m scripts.restore_backup` using the aligned schema and recovery keys.
