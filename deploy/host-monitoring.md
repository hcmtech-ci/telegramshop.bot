# Install the host monitoring agent

Install one agent on each Linux panel VPS. The agent needs Python 3.10+ and systemd. It samples local counters every five seconds and serves only authenticated `GET /metrics`. It reads CPU and uptime from procfs, memory using `MemAvailable`, and disk usage for `/`. For traffic, set a single monitored interface to avoid double-counting across bridges. By default it sums all non-loopback interfaces. 3x-UI status comes from its systemd unit. For Xray, the agent uses a configured systemd unit or looks for the integrated Xray process. These are service/process checks. The defaults match the [upstream systemd and bundled Xray layout](https://github.com/MHSanaei/3x-ui/wiki/Installation#manual-installation).

## Create a token and prepare TLS

On a trusted administrator machine, generate a fresh token for each VPS. In a private terminal, save the token in a password manager for entry into the Admin Web App, and keep the corresponding hash for the VPS.

```sh
python3 -c 'import hashlib,secrets; token=secrets.token_urlsafe(32); print("Token:", token); print("SHA-256:", hashlib.sha256(token.encode("ascii")).hexdigest())'
```

Create the root-owned configuration directory with `sudo install -d -m 0700 /etc/telegramshop-monitor`. Copy only the 64-character hash to `/etc/telegramshop-monitor/token.sha256` on the panel VPS. Keep one hash per file. Put the TLS full certificate chain in `/etc/telegramshop-monitor/tls.crt` and its private key in `/etc/telegramshop-monitor/tls.key`. The certificate must cover the saved endpoint hostname, and its issuer must be trusted by the Admin Web App host's system trust store. For a private CA, install that CA in the Admin Web App host trust store. Keep the hash and key root-owned with mode `0600`. Systemd provides the files to its dedicated service user.

## Restrict and start the service

Create `/etc/telegramshop-monitor/agent.conf` with your actual private interface address and the private source IP of the Admin Web App server. The agent rejects other peer IPs before TLS negotiation. Use the same address family for both. Additional options are listed below with placeholders for addresses and the monitored interface.

```ini
MONITOR_BIND_IP=<panel-private-ip>
MONITOR_ADMIN_IP=<admin-web-private-source-ip>
MONITOR_PORT=9443
MONITOR_INTERFACE=<panel-network-interface>
MONITOR_PANEL_UNIT=x-ui.service
```

Omit `MONITOR_INTERFACE` to sum non-loopback interfaces. Set `MONITOR_XRAY_UNIT` to the actual systemd unit only if Xray runs as a separate service. Match the actual 3x-UI unit name in `MONITOR_PANEL_UNIT`.

Set a host firewall or security-group rule to allow TCP 9443 to the agent's private address only from the Admin Web App source IP, and deny it from every other source. Keep the port private even when using a publicly trusted TLS certificate. For example, if UFW is already used on the VPS, insert equivalent narrow rules ahead of broader allow rules:

```sh
sudo ufw insert 1 allow in from <admin-web-private-source-ip> to <panel-private-ip> port 9443 proto tcp
sudo ufw insert 2 deny in to <panel-private-ip> port 9443 proto tcp
```

From a checkout copied to the panel server, install the agent and unit after configuration is in place:

```sh
sudo install -d -m 0755 /opt/telegramshop-monitor
sudo install -m 0644 scripts/host_monitor_agent.py /opt/telegramshop-monitor/host_monitor_agent.py
sudo install -m 0644 deploy/shop-monitor.service /etc/systemd/system/shop-monitor.service
sudo systemctl daemon-reload
sudo systemctl enable --now shop-monitor.service
sudo systemctl status shop-monitor.service
```

The agent binds the configured address, accepts only the configured peer, and uses TLS with a minimum of TLS 1.2. The main app does not follow redirects and verifies the certificate and hostname. Synchronize the clocks on the VPS and Admin Web App server.

## Connect the Admin Web App

1. Run the repository database migration before starting the updated Admin Web App.
2. As Owner, open **Manage panels → Host monitoring** for that VPS. Save an HTTPS URL ending exactly in `/metrics` and the matching token. The main app encrypts the token with its existing `FERNET_KEY`. The token is never prefilled in a browser form.
3. Choose **Test saved endpoint** to fetch and validate a fresh reading from the stored URL. Open **Inbound overview** for all panels or select this panel.
4. Optionally enable Owner Telegram alerts and adjust the thresholds and cooldown. Start a chat with the configured Telegram bot from the Owner account first so Telegram permits delivery.

To rotate a token, generate a fresh token and hash, replace the VPS hash file, restart the agent, and save the new token in the Owner settings before testing. Renewed TLS credentials take effect when the agent restarts.
