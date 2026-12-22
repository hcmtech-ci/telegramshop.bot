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

## SSL certificate management / ACME recovery

For a previously initialized HCM installation using the dedicated managed Caddy service, run:

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/hcmtech-ci/telegramshop.bot/main/install.sh) --ssl
```

On a signed release that includes the SSL helper, run `hcm ssl`. Existing
installations can use the standalone `--ssl` command above. The menu supports
automatic Caddy ACME, Cloudflare DNS-01 via Certbot, manual certificate and
private key paths, forced DNS-01 renewal, status, and revocation of the
inactive HCM DNS-01 lineage. Switch to a verified replacement certificate
before revocation. Caddy renews its own certificates automatically, and HCM
installs a dedicated renewal timer for DNS-01. Manage external or manual
certificate issuance and revocation through the relevant provider.

The helper requires the original signed HCM setup archive, an unmodified
dedicated HTTPS unit, and a healthy loopback backend. If the original setup
stopped the service, check `--diagnose` and ensure there is no competing
Telegram poller before starting the existing backend. SSL recovery does not
recreate databases or start the application.

For Cloudflare DNS-01, create a restricted API token with Zone DNS Edit access only for the relevant zone(s); enter it locally at the hidden prompt, never in chat, shell arguments or source control. Provide a contact email. The helper offers to install distribution Certbot and its Cloudflare DNS plugin. It uses a dedicated root-only ACME directory and schedules renewal via hcm-ssl-renew.timer. It verifies both hostnames and the certificate/key pair before replacing HCM's Caddyfile. All three certificate modes require successful locally resolved, publicly trusted HTTPS checks for Admin /health and Mini App /mini/ before reporting success. Automatic ACME may need several minutes; on failed checks or an interrupted operation the helper attempts to restore the previous configuration and prior HTTPS service state, and reports rollback failures. Renewal timer changes occur only after HTTPS verification. Forced termination or power loss still requires diagnostics and operator review. Imported certificates require manual renewal. Switching away from DNS-01 disables the dedicated timer, but retains existing certificate files and credentials for recovery; explicitly remove old credentials with a reviewed procedure if no longer needed.

DNS-01 does not require inbound ports for certificate authorization; public Website/Mini App access still requires a working public HTTPS path. Do not publish the loopback port. After successful local SSL tests, check both URLs from a separate network. On a recovered installation, enable HCM's service units only after approval and ensure Telegram has no other active poller. DNS credentials are not printed; if certificate issuance fails after replacing a token, the helper attempts to restore the previous token. Before uninstalling HCM with DNS-01 enabled, disable hcm-ssl-renew.timer separately. Do not disable other Certbot timers or change unrelated services.

Official references: [Certbot Cloudflare plugin](https://certbot-dns-cloudflare.readthedocs.io/en/stable/), [Caddy TLS directive](https://caddyserver.com/docs/caddyfile/directives/tls).
