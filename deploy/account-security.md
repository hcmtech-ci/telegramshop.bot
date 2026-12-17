# Account security

The Admin Web App starts with 2FA off for existing and new accounts. Password-only login continues to work until the account enables 2FA or the Owner requires it for Admins. Keep password hashes and recovery keys out of source control.

## Upgrade an existing installation

Back up the application data using the existing encrypted backup procedure. When installing the approved code, update the virtual environment with the release requirements, then run the existing database migration before restarting the bot and web services. For an installer-managed checkout on a VPS, run the migration using the application account:

```sh
sudo -u shopbot -- sh -c 'cd /opt/telegramshop.bot && exec .venv/bin/python -B -m scripts.migrate_database'
```

Docker Compose runs the same migration through its initializer. Follow the [Compose guide](compose.md). The migration is repeatable and adds Admin security tables without changing existing password hashes or shop balances. It leaves the 2FA policy disabled. The only added package is `qrcode`. Pillow, SQLite and the existing Fernet implementation remain in use.

## Enable 2FA

1. Sign in to the Admin Web App. Open **Account Security** (လုံခြုံရေး).
2. Enter the current password to start enrollment. Scan the QR code in Google Authenticator, Aegis or another standard TOTP app, or copy the manual key. Enrollment expires after ten minutes.
3. Enter a fresh six-digit code to verify enrollment. Save the eight recovery codes displayed once. Keep the codes somewhere separate from the authenticator device.
4. The next login requires the password and a fresh authenticator code or one unused recovery code. Wait for the next code if the current one was accepted already.
5. To regenerate recovery codes or disable your own 2FA, enter the current password and a valid second factor on **Account Security**. Regeneration invalidates previous recovery codes. The Owner can require 2FA for Admins. An Admin under that policy cannot disable it.

When the policy is enabled, existing Admin sessions are revoked. An unenrolled Admin can sign in with their password to enroll, but cannot use Admin operations in the web app, bot, or Mini App until enrollment succeeds. The Owner can reset an Admin's factor from that Admin's account page. Use the **Sessions** page to revoke a single session or every other session.

A verified 2FA sign-in or reauthentication provides five minutes of recent verification for protected actions. Reauthentication rotates the session without extending its lifetime. Password-only accounts have no second-factor requirement for sensitive actions unless covered by the Owner policy. The password is always required to start enrollment. To edit panel credentials as an account with 2FA, use the Admin Web App. The Telegram bot does not accept panel credentials for those accounts.

Unlinking an Admin's Telegram ID revokes bot permissions and Telegram Admin benefits immediately. The Admin's web login remains active. Deactivating the account revokes both. Admin permission changes, password resets, and factor resets revoke affected sessions. Existing linked Admins start with their previous operational permissions, while Owner-only pages and system operations keep their server-side restrictions.

## Reverse proxy and rate limits

The application reads the direct connection address by default and ignores forwarded client IP headers. Behind an installer-managed Nginx reverse proxy, the direct peer is loopback. To count each external client separately, set `ADMIN_TRUSTED_PROXY_IPS=127.0.0.1` in the protected app `.env` after verifying that Nginx is the trusted peer, overwrites `X-Forwarded-For` with the client's address, and the app listener is accessible only to trusted local processes. For Docker or another topology, use the exact trusted proxy peer address and keep the backend port restricted. Leave the setting unset if the proxy chain or peer cannot be trusted. The app ignores forwarded chains and duplicate headers.

Authentication verification is limited per account and direct or trusted-proxy IP. Counters expire after a short window. A burst of failed login or factor verification generates a rate-limited security alert when the Admin Web App has a working Telegram bot connection. The Owner's account security page displays recent event types without passwords, factors, recovery codes or session tokens.

## Emergency Owner recovery over SSH

Use an authorized SSH account with operating-system access to run commands as `shopbot`. In a private interactive terminal run:

```sh
sudo -u shopbot -- sh -c 'cd /opt/telegramshop.bot && exec .venv/bin/python -B -m app.services.admin_auth recover-owner-2fa'
```

Type `RESET OWNER 2FA` when prompted. This resets only the Owner's authenticator and recovery codes, revokes the Owner's sessions and records an audit event. Sign in using the existing Owner password, then enroll a new authenticator if desired. Use the separate `reset-owner-password` command if the password is lost. No remote login endpoint bypasses an enabled factor.

The existing offline restore procedure retains the recovery Owner's local password and factor. It revokes sessions, expires pending enrollments, and discards archived Admin recovery codes to avoid making consumed codes usable again. Restored Admins still use their authenticators with the original `FERNET_KEY`. They should regenerate recovery codes after recovery. If an Admin lost their authenticator, the Owner can audit and reset that Admin's factor.

## Local regression tests

Run `python -m unittest discover -s tests -p test_security.py -v` after installing the project dependencies. The suite uses temporary databases and does not contact Telegram, a 3x-UI panel, or production. During authorized staging, repeat Owner and Admin enrollment with real authenticator apps, verify the reverse proxy and rate limiter from two client networks, and test SSH recovery and an encrypted restore on a disposable system.
