# Admin Web isolated staging deployment

## Status

The approved UI build is running on the isolated `hcm-fa05-staging.service`. Owner manual testing and Design Freeze approval remain pending. No production deployment, Git commit, push or FA-05 verification was performed.

## Verification

- The isolated source directory matched all 525 local Go, module and UI file hashes before building.
- Linux build used Go 1.26.8 with network dependency downloads disabled and single-worker compilation.
- Running binary SHA-256: `41d647af6a9f92441ed55bc02beec866b1109f754a152562deeebe3b5e2c8821`.
- Service active and private health endpoint passed.
- Telegram polling flag remains `GO_ENABLE_TELEGRAM_BOT=0`.
- Both SQLite integrity checks passed. Shop database user version remains 29.
- The private HTTPS route returned HTTP 200 with certificate verification against the existing origin CA. Eleven representative UI assets matched the source over HTTPS, including sign-in, shared styling and security dialogs.
- Local SSH tunnel testing encountered a connection reset. The HTTPS check above was performed on the VPS through its private listener. Owner browser access remains to be checked.

## Rollback

Private backup directory `/var/tmp/hcm-f09e-isolated/fa05-ui-backup-20261219T153500Z` contains the previous running binary, SQLite online backups, staging configuration, service definition, hosts and CA bundle. Database backup copies passed integrity checks. The previous binary SHA-256 is `11ecd769b0adfdd283bc9f1445388f414058e1558b0dd5607387400c1d529c14`.

For binary rollback, an authorized operator can install `shop-go.previous` from that directory as `/var/tmp/hcm-f09e-isolated/fa05-staging/shop-go` using an atomic rename and restart only `hcm-fa05-staging.service`. Keep current databases and configuration in place. Restore a database only after separate reconciliation and approval because staging activity may have occurred since the backup.

## Owner access

Admin access remains restricted to the existing SSH tunnel. On the authorized desktop, forward local loopback port 443 to the VPS private listener on 18443 using the existing SSH key and pinned host identity. Open `https://test.hcmteam.com/console/` in the previously configured staging Firefox profile, with the hostname mapped to loopback and the existing origin CA trusted in that profile. Keep the tunnel open while testing. Do not bypass certificate warnings.

Use the browser responsive viewport controls for mobile-sized testing. A physical mobile device requires an authorized private tunnel, hostname resolution to that tunnel and the same trusted CA configuration. The public Admin route remains restricted.
