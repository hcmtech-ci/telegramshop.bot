# HCM Manager — Linux installation

On a fresh dedicated Ubuntu/Debian VPS, prepare your DNS hostnames, SSH access and TCP 80/443 as described in the [full installation guide](https://github.com/hcmtech-ci/hcm-manager/blob/main/INSTALL.md). Do not expose internal port 8099. Use the private SSH terminal.

## One-command install

Run:

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/hcmtech-ci/telegramshop.bot/main/install.sh)
```

The bootstrap downloads the existing signed release from hcmtech-ci/hcm-manager, verifies the pinned public key, signature and file hashes, then starts the wizard. It does not build latest main automatically. Only run a mutable-branch bootstrap if you trust its publisher. Do not bypass verification.

## Existing installation / missing hcm command

Do not uninstall, reinstall, or remove databases. First run:

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/hcmtech-ci/telegramshop.bot/main/install.sh) --diagnose
```

If HCM-managed files were removed, use:

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/hcmtech-ci/telegramshop.bot/main/install.sh) --repair
hash -r
hcm status
```

Repair verifies the retained signed installer, active version and binary before restoring only missing managed files. It rejects modified files or unsafe paths. It does not delete data, overwrite configuration, alter the firewall, or start services. If the archive is missing or differs, preserve data and use the matching signed recovery media.

After repair, confirm there is no other poller for the same Telegram bot. If ready, enable and start HCM:

```bash
sudo systemctl enable --now hcm-go.service hcm-update.path
```

For HCM-managed Caddy only, confirm 80/443 are free and the Caddy configuration is valid before enabling the dedicated service; do not stop an unrelated web server.

```bash
sudo caddy validate --config /etc/hcm-go/Caddyfile --adapter caddyfile
sudo systemctl enable --now hcm-https.service
```

Run --diagnose again. Verify Admin /console/ and Mini App /mini/ from a separate network and send /start to the bot. Local success cannot prove public HTTPS or Telegram delivery.

## Legacy Python installer

Only for the separate Python baseline, use [deploy/install.md](deploy/install.md) and install-python.sh. Do not run it alongside HCM Go using the same bot token.
