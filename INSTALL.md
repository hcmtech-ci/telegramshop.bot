# HCM Manager â€” Linux installation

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

For managed HTTPS, use `sudo hcm ssl` after the loopback backend is healthy.
Keep public access and Telegram polling pending until both HTTPS routes pass.
For external HTTPS, follow the proxy operator’s certificate procedure.


## Legacy Python installer

Only for the separate Python baseline, use [deploy/install.md](deploy/install.md) and install-python.sh. Do not run it alongside HCM Go using the same bot token.

## SSL certificate management and recovery

v1.0.2_hcm installs and enables the Go backend on 127.0.0.1:8099 first.
It leaves the dedicated HTTPS unit stopped and Telegram polling disabled.
The progress bar verifies backend installation only.

For managed HTTPS, install trusted Caddy, socat and the official acme.sh client.
HCM accepts a root-owned executable at /usr/local/bin/acme.sh or
/root/.acme.sh/acme.sh. Follow the upstream acme.sh installation guidance.
HCM never downloads or executes a live installer script as root. Check that
both DNS names point at this VPS. Check A and AAAA from an independent
network. Remove or fix any stale AAAA record through the DNS operator.
For HTTP-01, check provider and host firewall rules, NAT and proxy
forwarding to TCP 80. Leave that port free for the temporary standalone
challenge and renewals. Cloudflare DNS-01 uses a token scoped to the
relevant zones and does not require inbound TCP 80. Either choice requires
a working TCP 443 path for Admin and Mini App traffic.
The dedicated proxy serves explicit certificate paths on 443 only.
Do not expose port 8099 or stop an unrelated service to free a port.

Run `sudo hcm ssl`, then choose acme.sh issuance with HTTP-01 or Cloudflare DNS-01, or import a
trusted certificate covering both names. Verify both public URLs before
enabling Telegram polling. If the challenge fails, inspect the restricted
log at /etc/hcm-go/ssl/acme-sh/acme.log and correct DNS or port reachability.
Retry `sudo hcm ssl`. Do not rerun the fresh installer. For an external
proxy, configure certificates and renewal at the proxy.

### Recover an interrupted v1.0.1_hcm fresh install

Keep /etc/hcm-go and /var/lib/hcm-go. Run the published installer's
`--diagnose` to identify the failed phase. Inspect
`sudo journalctl -u hcm-https.service -b --no-pager` locally. Do not share
tokens or private keys. Check only the configured Telegram polling flag,
keep polling disabled, and confirm no other writer uses the same database.
If the backend unit and initialized database pair are present, recover the
private backend without starting the old HTTPS unit:

~~~sh
sudo systemctl enable --now hcm-go.service hcm-update.path
curl --noproxy '*' --fail http://127.0.0.1:8099/health
~~~

Then verify the v1.0.2_hcm archive using its wrapper with `--verify-only`.
From the verified extraction directory run
`sudo python3 -I /absolute/verified/directory/hcm-ssl.py`.
This invokes the updated certificate helper against the existing dedicated
HTTPS unit and leaves the installed application and database in place.

[acme.sh upstream instructions](https://github.com/acmesh-official/acme.sh)
