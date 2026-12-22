# HCM Manager v1.0.2_hcm

Fresh installation verifies the private backend independently from HTTPS.
Issue certificates afterwards with hcm ssl and acme.sh using HTTP-01 or
Cloudflare DNS-01, or import a trusted
certificate pair. A failed certificate challenge leaves the backend and
database intact. Caddy serves certificate files on HTTPS only. Existing
Certbot certificates remain supported for renewal and recovery.

Live clean-VPS installation, public ACME issuance and renewal, and
Telegram Mini App launch remain pending.
