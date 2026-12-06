#!/usr/bin/env bash
# Install from a trusted checkout on a clean Ubuntu or Debian system.
set +x
set +a
set -Eeuo pipefail
umask 027

readonly app_dir=/opt/telegramshop.bot
readonly state_dir=/var/lib/telegramshop
readonly service_user=shopbot
readonly bot_unit=telegramshop-bot.service
readonly web_unit=telegramshop-admin.service
readonly unit_dir=/etc/systemd/system
readonly http_site=/etc/nginx/conf.d/telegramshop-http.conf
readonly https_site=/etc/nginx/conf.d/telegramshop-https.conf
readonly acme_dir=/var/www/telegramshop-acme
readonly complete_marker=$app_dir/.https-install-complete

fail() {
    printf '%s\n' "$1" >&2
    exit 1
}

present() {
    [[ -e $1 || -L $1 ]]
}

ask() {
    printf '%s' "$1" >&3
    IFS= read -r "$2" <&3 || cancel 0
}

ask_hidden() {
    printf '%s' "$1" >&3
    IFS= read -r -s "$2" <&3 || cancel 0
    printf '\n' >&3
}

cancel() {
    printf '\nInstallation cancelled.\n' >&3
    exit "$1"
}

invalid_attempt() {
    local remaining=$1
    printf '%s\n' "$2" >&3
    if (( remaining == 0 )); then
        printf 'Three invalid attempts. Restarting setup at Base domain.\n' >&3
        return 1
    fi
    printf 'Attempts remaining: %s\n' "$remaining" >&3
}

ask_validated() {
    local reader=$1 prompt=$2 field=$3 validator=$4 error=$5 remaining
    shift 5
    for remaining in 2 1 0; do
        "$reader" "$prompt" "$field"
        if "$validator" "${!field}" "$@"; then return 0; fi
        invalid_attempt "$remaining" "$error" || return 1
    done
}

matches() { [[ $1 =~ $2 ]]; }

valid_domain() {
    local dns_label='[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?'
    (( ${#1} <= 247 )) && [[ ${1,,} =~ ^($dns_label\.)+$dns_label$ && ${1##*.} =~ [A-Za-z] ]]
}

valid_http_port() { [[ ${1:-80} == 80 ]]; }

valid_owner_id() {
    local LC_ALL=C
    [[ $1 =~ ^[1-9][0-9]{0,18}$ ]] &&
        { (( ${#1} < 19 )) || [[ $1 < 9223372036854775807 || $1 == 9223372036854775807 ]]; }
}

ask_owner_password() {
    local LC_ALL=C.UTF-8 confirmation remaining error
    for remaining in 2 1 0; do
        ask_hidden 'Owner password (15–128 characters): ' owner_password
        ask_hidden 'Confirm Owner password: ' confirmation
        if ! (( ${#owner_password} >= 15 && ${#owner_password} <= 128 )) ||
            ! printf '%s' "$owner_password" | iconv -f UTF-8 -t UTF-8 >/dev/null 2>&1; then
            error='Enter a valid UTF-8 password of 15–128 characters.'
        elif [[ $owner_password != "$confirmation" ]]; then
            error='The passwords do not match.'
        else
            return 0
        fi
        invalid_attempt "$remaining" "$error" || return 1
    done
}

collect_inputs() {
    ask_validated ask 'Base domain (for example, example.com): ' base_domain valid_domain \
        'Enter a DNS base domain without a scheme, path, wildcard, IP address, or port.' || return 1
    base_domain=${base_domain,,}
    admin_domain=admin.$base_domain
    mini_domain=mini.$base_domain
    printf 'Admin Web App: https://%s\nTelegram Mini App: https://%s/mini\n' "$admin_domain" "$mini_domain" >&3
    ask_validated ask 'Use these hostnames? [y/N]: ' confirm_hosts matches \
        'Enter y or yes to confirm these hostnames.' '^[Yy]([Ee][Ss])?$' || return 1
    ask_validated ask 'HTTP-01 validation and redirects require TCP port 80. Enter 80 or press Enter to confirm [80]: ' \
        http_port valid_http_port 'Let’s Encrypt HTTP-01 requires public TCP port 80.' || return 1
    ask_validated ask 'Let’s Encrypt contact email: ' contact_email matches \
        'Enter a valid contact email for Let’s Encrypt.' '^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$' || return 1
    if present "$complete_marker"; then return 0; fi
    if present "$app_dir/.env"; then
        printf 'Found a saved installer configuration. Enter the Owner password to resume setup.\n' >&3
        ask_owner_password
        return
    fi

    printf '1) Fresh installation\n2) Prepare a new VPS for backup restore\n' >&3
    ask_validated ask 'Installation mode [1/2]: ' mode matches 'Choose installation mode 1 or 2.' '^[12]$' || return 1
    if [[ $mode == 1 ]]; then scheduler_enabled=1; else scheduler_enabled=0; fi
    ask_validated ask_hidden 'Telegram bot token: ' bot_token matches \
        'Invalid Telegram bot token format.' '^[0-9]+:[A-Za-z0-9_-]{20,100}$' || return 1
    ask_validated ask 'Telegram bot public username (without @): ' bot_username matches \
        'Enter a valid Telegram bot username without @.' '^[A-Za-z0-9_]{5,32}$' || return 1
    ask_validated ask 'Owner username: ' owner_username matches \
        'The username must use 3–64 letters, digits, dots, underscores or hyphens.' '^[A-Za-z0-9_.-]{3,64}$' || return 1
    ask_owner_password || return 1
    ask_validated ask 'Owner Telegram numeric ID: ' owner_id valid_owner_id \
        'Enter a positive numeric Telegram ID up to 9223372036854775807.' || return 1
    if [[ $mode == 2 ]]; then
        ask_validated ask_hidden 'Original FERNET_KEY: ' fernet_key matches \
            'Enter the original Fernet-format FERNET_KEY.' '^[A-Za-z0-9_-]{43}=$' || return 1
        ask_validated ask_hidden 'Original BACKUP_ENCRYPTION_KEY: ' backup_key matches \
            'Enter the original Fernet-format BACKUP_ENCRYPTION_KEY.' '^[A-Za-z0-9_-]{43}=$' || return 1
    fi
}

prompt_setup() {
    # Retry only collection. Preflight and HTTPS run once after every input is valid.
    while :; do
        unset base_domain admin_domain mini_domain confirm_hosts http_port contact_email mode scheduler_enabled
        unset bot_token bot_username owner_username owner_password owner_id fernet_key backup_key
        collect_inputs && return 0
    done
}

as_service() {
    (
        cd -- "$app_dir"
        runuser -u "$service_user" -- env -i PATH=/usr/bin:/bin HOME=/nonexistent "$@" 3>&- 9>&-
    )
}

require_empty_database_directory() {
    local path
    [[ -d $state_dir/database && ! -L $state_dir/database ]] ||
        fail 'The database directory is missing or unexpected. Back up existing data before proceeding.'
    for path in "$state_dir/database/"* "$state_dir/database/".*; do
        [[ $path == */. || $path == */.. ]] && continue
        if present "$path"; then
            fail 'Unexpected database directory contents. Stop and back them up before proceeding.'
        fi
    done
}

validate_resume() {
    local path
    for path in "$app_dir" "$state_dir" "$app_dir/app" "$app_dir/scripts" "$app_dir/.venv"; do
        [[ -d $path && ! -L $path && $(stat -c %u -- "$path") == 0 ]] ||
            fail "Unexpected installation directory at $path. Back up existing data before proceeding."
    done
    [[ -f $app_dir/.env && ! -L $app_dir/.env && $(stat -c %a -- "$app_dir/.env") == 600 ]] ||
        fail 'The saved .env must be a regular file with mode 0600.'
    case "$(stat -c %u -- "$app_dir/.env")" in
        0|"$(id -u "$service_user")") ;;
        *) fail 'The saved .env has an unexpected owner.' ;;
    esac
    require_empty_database_directory
    mode=$(/usr/bin/python3 -I - "$app_dir/.env" "$admin_domain" "$mini_domain" "$state_dir" <<'PY'
from pathlib import Path
import re
import sys

env_file, admin, mini, state = sys.argv[1:]
expected = {
    "ADMIN_WEB_ORIGIN": f"https://{admin}",
    "MINI_APP_ORIGIN": f"https://{mini}",
    "DB_PATH": f"{state}/database/shop.sqlite3",
    "ADMIN_DB_PATH": f"{state}/database/admin.sqlite3",
    "BACKUP_DIR": f"{state}/backups",
}
patterns = {
    "BOT_TOKEN": r"[0-9]+:[A-Za-z0-9_-]{20,100}",
    "FERNET_KEY": r"[A-Za-z0-9_-]{43}=",
    "BACKUP_ENCRYPTION_KEY": r"[A-Za-z0-9_-]{43}=",
    "BACKUP_SCHEDULER_ENABLED": r"[01]",
    "OWNER_USERNAME": r"[A-Za-z0-9_.-]{3,64}",
    "OWNER_TELEGRAM_ID": r"[1-9][0-9]{0,18}",
    "MINI_APP_BOT_USERNAME": r"[A-Za-z0-9_]{5,32}",
}
try:
    data = {}
    for line in Path(env_file).read_text(encoding="utf-8").splitlines():
        key, sep, value = line.partition("=")
        if not sep or key in data:
            raise ValueError
        data[key] = value
    if (data.keys() != expected.keys() | patterns.keys()
            or any(data[key] != value for key, value in expected.items())
            or any(not re.fullmatch(pattern, data[key]) for key, pattern in patterns.items())
            or int(data["OWNER_TELEGRAM_ID"]) > 9223372036854775807):
        raise ValueError
    print("1" if data["BACKUP_SCHEDULER_ENABLED"] == "1" else "2")
except (OSError, ValueError):
    sys.exit(1)
PY
    ) || fail 'The saved .env does not match this installer or the selected domain. It was left untouched.'
}

prepare_source_directories() {
    find "$app_dir/app" "$app_dir/scripts" -type d -exec chown root:"$service_user" -- {} + \
        -exec chmod 0750 -- {} +
}

check_python_modules() {
    as_service "$app_dir/.venv/bin/python" -B -c '
from importlib.util import find_spec
from pathlib import Path
import os

for name in ("scripts.migrate_database", "app.legacy_bot", "app.services.admin_auth"):
    expected = Path.cwd().joinpath(*name.split(".")).with_suffix(".py")
    try:
        spec = find_spec(name)
    except ImportError:
        spec = None
    if spec is None or spec.origin != str(expected) or not os.access(expected, os.R_OK):
        raise SystemExit(f"The service account cannot locate or read {name}.")
' || fail 'Python module discovery failed before database migration.'
}

managed_config() {
    [[ -f $1 && ! -L $1 ]] && cmp -s -- "$1" <(printf '%s\n' "$2")
}

check_config_path() {
    if present "$1" && ! managed_config "$1" "$2"; then
        fail "Existing or modified Nginx configuration at $1. It was left untouched."
    fi
}

write_config() {
    if ! present "$1"; then
        (umask 022; set -o noclobber; printf '%s\n' "$2" > "$1")
    fi
}

check_listeners() {
    local listeners line
    local nginx_socket='users:\(\("nginx",pid=[0-9]+,fd=[0-9]+\)(,\("nginx",pid=[0-9]+,fd=[0-9]+\))*\)$'
    listeners=$(ss -H -ltnp '( sport = :80 or sport = :443 )') ||
        fail 'Could not inspect TCP listeners for ports 80 and 443.'
    [[ -z $listeners ]] && return 0
    if managed_config "$http_site" "$http_config" && systemctl is-active --quiet nginx; then
        while IFS= read -r line; do
            [[ $line =~ $nginx_socket ]] ||
                fail "TCP 80 or 443 has a listener outside the managed Nginx service: $line"
        done <<< "$listeners"
    else
        printf '%s\n' "$listeners" >&2
        fail 'TCP 80 or 443 is already in use. Free the ports before installing, or use the manual deployment guide.'
    fi
}

validate_nginx() {
    local dump
    dump=$(nginx -T 2>&1) || return 1
    [[ $dump == *"# configuration file $http_site:"* ]] || return 1
    [[ $dump != *"conflicting server name \"$admin_domain\""* &&
       $dump != *"conflicting server name \"$mini_domain\""* ]] || return 1
    if present "$https_site"; then
        [[ $dump == *"# configuration file $https_site:"* ]] || return 1
    fi
}

configure_https() {
    local new_http=0 new_https=0 probe host proof attempt path verified
    local lineage=/etc/letsencrypt/live/$cert_name
    local renewal=/etc/letsencrypt/renewal/$cert_name.conf
    if present "$lineage" || present "$renewal" || present "/etc/letsencrypt/archive/$cert_name"; then
        managed_config "$http_site" "$http_config" ||
            fail "A certificate lineage named $cert_name already exists without this installer's HTTP configuration."
        [[ -r $lineage/fullchain.pem && -r $lineage/privkey.pem && -f $renewal ]] ||
            fail "The existing certificate lineage $cert_name is incomplete. Repair it with Certbot before retrying."
        for host in "$admin_domain" "$mini_domain"; do
            openssl x509 -in "$lineage/fullchain.pem" -noout -checkend 0 -checkhost "$host" >/dev/null ||
                fail "The existing certificate is expired or does not cover $host. Repair the lineage with Certbot before retrying."
        done
    fi

    if present "$acme_dir"; then
        for path in "$acme_dir" "$acme_dir/.well-known" "$acme_dir/.well-known/acme-challenge"; do
            if present "$path"; then
                [[ -d $path && ! -L $path && $(stat -c '%u:%a' -- "$path") == 0:755 ]] ||
                    fail "Unexpected ACME webroot permissions or path at $path. It was left untouched."
            fi
        done
    fi
    DEBIAN_FRONTEND=noninteractive apt-get install -y nginx certbot
    install -d -m 0755 -- "$acme_dir" "$acme_dir/.well-known" "$acme_dir/.well-known/acme-challenge"
    present "$http_site" || new_http=1
    write_config "$http_site" "$http_config"
    if ! validate_nginx; then
        if (( new_http )); then rm -- "$http_site"; fi
        fail 'Nginx rejected the HTTP configuration or an existing site already owns one of these hostnames. Inspect nginx -t.'
    fi
    systemctl enable --now nginx
    systemctl reload nginx

    probe=$(mktemp "$acme_dir/.well-known/acme-challenge/installer-XXXXXXXX")
    printf 'telegramshop-acme\n' > "$probe"
    chmod 0644 -- "$probe"
    for host in "$admin_domain" "$mini_domain"; do
        for attempt in 1 2 3; do
            if proof=$(curl -fs --noproxy '*' --max-time 5 --resolve "$host:80:127.0.0.1" "http://$host/.well-known/acme-challenge/${probe##*/}") &&
                [[ $proof == telegramshop-acme ]]; then break; fi
            sleep 1
        done
        if [[ $proof != telegramshop-acme ]]; then
            rm -- "$probe"
            fail "Nginx did not serve the HTTP-01 challenge for $host on TCP 80."
        fi
    done
    rm -- "$probe"

    if ! present "$lineage"; then
        local certbot_args=(certonly --non-interactive --agree-tos --email "$contact_email"
            --server https://acme-v02.api.letsencrypt.org/directory
            --webroot --webroot-path "$acme_dir" --preferred-challenges http
            --cert-name "$cert_name" -d "$admin_domain" -d "$mini_domain"
            --keep-until-expiring --deploy-hook '/usr/bin/systemctl reload nginx')
        certbot "${certbot_args[@]}" ||
            fail 'Let’s Encrypt certificate issuance failed. Check public DNS, TCP 80 ingress, and the Certbot output. HTTPS is not ready.'
    fi
    [[ -r $lineage/fullchain.pem && -r $lineage/privkey.pem && -f $renewal ]] ||
        fail 'Certbot did not provide a complete certificate. HTTPS is not ready.'
    present "$https_site" || new_https=1
    write_config "$https_site" "$https_config"
    if ! validate_nginx || ! systemctl reload nginx; then
        if (( new_https )); then rm -- "$https_site"; fi
        systemctl reload nginx || true
        fail 'Nginx could not activate the HTTPS configuration. The certificate was retained.'
    fi
    for host in "$admin_domain" "$mini_domain"; do
        # A fresh application may still be stopped. Verify the TLS chain and hostname, not the upstream status.
        verified=0
        for attempt in 1 2 3; do
            if curl -sS --noproxy '*' --max-time 5 --resolve "$host:443:127.0.0.1" -o /dev/null "https://$host/"; then
                verified=1
                break
            fi
            sleep 1
        done
        if (( ! verified )); then
            if (( new_https )); then
                rm -- "$https_site"
                systemctl reload nginx || true
            fi
            fail "Could not verify a trusted HTTPS connection for $host. HTTPS is not ready."
        fi
    done
    systemctl enable --now certbot.timer
}

[[ $# -eq 0 ]] || fail 'Use sudo bash install.sh from a trusted checkout. Credentials are read interactively.'
[[ $EUID -eq 0 ]] || fail 'Run this installer with sudo.'
[[ -r /etc/os-release && -d /run/systemd/system ]] || fail 'Ubuntu or Debian with systemd is required.'
# The OS owns this local file.
source /etc/os-release
case "${ID:-}" in
    ubuntu|debian) ;;
    *) fail 'This installer supports Ubuntu and Debian.' ;;
esac

source_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
for source_path in app scripts deploy; do
    [[ -d $source_dir/$source_path && ! -L $source_dir/$source_path ]] || fail 'The checkout is incomplete.'
done
required_files=(run.py bot.py requirements.txt app/legacy_bot.py app/admin_web.py
    scripts/migrate_database.py scripts/restore_backup.py
    deploy/telegramshop-bot.service deploy/telegramshop-admin.service deploy/admin-nginx.conf.template
    deploy/mini-app-nginx.conf.template deploy/acme-nginx.conf.template deploy/check-install-dns.py
    app/mini_app/index.html app/mini_app/shop.css app/mini_app/shop.js)
for source_path in "${required_files[@]}"; do
    [[ -f $source_dir/$source_path && ! -L $source_dir/$source_path ]] || fail 'The checkout is incomplete.'
done

exec 3<>/dev/tty || fail 'A private interactive terminal is required.'
exec 9>>/run/telegramshop-install.lock
flock -n 9 || fail 'Another Telegram shop installation is running.'

trap 'cancel 130' INT
prompt_setup

cert_digest=$(printf '%s' "$base_domain" | sha256sum)
cert_name=telegramshop-${cert_digest%% *}
http_config=$(sed -e "s/__ADMIN_DOMAIN__/$admin_domain/g" -e "s/__MINI_DOMAIN__/$mini_domain/g" "$source_dir/deploy/acme-nginx.conf.template")
https_config=$(
    sed -e "s/__DOMAIN__/$admin_domain/g" -e "s/__CERT_NAME__/$cert_name/g" "$source_dir/deploy/admin-nginx.conf.template"
    sed -e "s/__SHOP_DOMAIN__/$mini_domain/g" -e "s/__CERT_NAME__/$cert_name/g" "$source_dir/deploy/mini-app-nginx.conf.template"
)
check_config_path "$http_site" "$http_config"
check_config_path "$https_site" "$https_config"

if present "$complete_marker"; then
    [[ -f $complete_marker && ! -L $complete_marker ]] && cmp -s -- "$complete_marker" <(printf '%s\n' "$base_domain") ||
        fail 'The installed app was prepared for a different base domain. Existing data and configuration were left untouched.'
    [[ -f $app_dir/.env && ! -L $app_dir/.env && -f $unit_dir/$bot_unit && -f $unit_dir/$web_unit ]] ||
        fail 'The existing installation is incomplete. Back up its data before repairing it.'
    rerun=1
else
    rerun=0
fi

resume=0
if (( ! rerun )) && present "$app_dir/.env"; then
    resume=1
fi

if (( ! rerun && ! resume )); then
    for path in "$app_dir" "$state_dir" "$source_dir/.env"; do
        if present "$path"; then
            fail "Existing installation path or configuration detected at $path. Back up any existing databases before proceeding. See deploy/install.md and deploy/backups-and-restore.md."
        fi
    done
    if present "$source_dir/database"; then
        [[ -d $source_dir/database && ! -L $source_dir/database ]] || fail 'Unexpected database path in the checkout. Verify and back up existing data before proceeding.'
        existing_database=$(find "$source_dir/database" -mindepth 1 \
            \( -name '*.sqlite*' -o -name '*.db*' \) -print -quit)
        [[ -z $existing_database ]] || fail 'An existing database was detected in the checkout. Back it up and use a clean checkout and destination.'
    fi
    if getent passwd "$service_user" >/dev/null || getent group "$service_user" >/dev/null; then
        fail "The $service_user account or group already exists. Back up any associated databases and see deploy/install.md for recovery guidance."
    fi
fi
if (( ! rerun )); then
    for unit in "$bot_unit" "$web_unit" shopbot.service; do
        if present "$unit_dir/$unit" || present "$unit_dir/$unit.d" || systemctl cat "$unit" >/dev/null 2>&1 ||
            systemctl is-active --quiet "$unit"; then
            fail "Existing service or service configuration detected for $unit. Back up its data before upgrading."
        fi
    done
fi
if (( resume )); then
    getent passwd "$service_user" >/dev/null && getent group "$service_user" >/dev/null ||
        fail "The saved installation is missing the $service_user account or group."
    validate_resume
fi

trap 'status=$?; printf "Installation stopped (status %s). No recovery files were removed. Review the installation guide before retrying.\n" "$status" >&2' ERR
apt-get update
DEBIAN_FRONTEND=noninteractive apt-get install -y ca-certificates curl dnsutils iproute2 openssl python3 python3-venv
check_listeners
/usr/bin/python3 -I "$source_dir/deploy/check-install-dns.py" "$admin_domain" "$mini_domain" ||
    fail 'DNS checks did not pass. Correct the reported records and run the installer again.'
configure_https
if (( rerun )); then
    printf 'HTTPS verified for %s and %s. The renewal timer is enabled. Existing application data was retained.\n' "$admin_domain" "$mini_domain" >&3
    printf 'Telegram Mini App URL: https://%s/mini\n' "$mini_domain" >&3
    exit 0
fi

/usr/bin/python3 -I -c 'import sys; sys.exit(sys.version_info < (3, 10))' || fail 'Python 3.10 or newer is required.'

if (( ! resume )); then
    if [[ $mode == 1 ]]; then
        generate_key() {
            /usr/bin/python3 -I -c 'import base64, secrets; print(base64.urlsafe_b64encode(secrets.token_bytes(32)).decode("ascii"))'
        }
        fernet_key=$(generate_key)
        backup_key=$(generate_key)
    fi

    useradd --system --user-group --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin "$service_user"
    mkdir -m 0750 -- "$app_dir" "$state_dir"
    chown root:"$service_user" "$app_dir" "$state_dir"
    install -d -m 0700 -o "$service_user" -g "$service_user" "$state_dir/database" "$state_dir/backups"
    (
        cd -- "$source_dir"
        find app -type f -name '*.py' -exec bash -c '
            destination=$1
            group=$2
            shift 2
            for path do
                install -D -m 0640 -o root -g "$group" -- "$path" "$destination/$path" || exit
            done
        ' bash "$app_dir" "$service_user" {} +
        for path in run.py bot.py requirements.txt scripts/migrate_database.py scripts/restore_backup.py \
                    app/mini_app/index.html app/mini_app/shop.css app/mini_app/shop.js; do
            install -D -m 0640 -o root -g "$service_user" -- "$path" "$app_dir/$path"
        done
    )

    # Package installation runs as the unprivileged account before any app secrets are written.
    install -d -m 0750 -o "$service_user" -g "$service_user" "$app_dir/.venv"
    as_service /usr/bin/python3 -m venv "$app_dir/.venv"
    as_service "$app_dir/.venv/bin/python" -I -m pip --isolated --require-virtualenv --disable-pip-version-check \
        install --no-cache-dir -r "$app_dir/requirements.txt"
    chown -hR root:"$service_user" "$app_dir/.venv"
    chmod -R go-w -- "$app_dir/.venv"

    (
        umask 077
        set -o noclobber
        {
            printf 'BOT_TOKEN=%s\nFERNET_KEY=%s\n' "$bot_token" "$fernet_key"
            printf 'BACKUP_ENCRYPTION_KEY=%s\nBACKUP_SCHEDULER_ENABLED=%s\n' "$backup_key" "$scheduler_enabled"
            printf 'OWNER_USERNAME=%s\nOWNER_TELEGRAM_ID=%s\nADMIN_WEB_ORIGIN=https://%s\n' \
                "$owner_username" "$owner_id" "$admin_domain"
            printf 'MINI_APP_ORIGIN=https://%s\nMINI_APP_BOT_USERNAME=%s\n' "$mini_domain" "$bot_username"
            printf 'DB_PATH=%s/database/shop.sqlite3\nADMIN_DB_PATH=%s/database/admin.sqlite3\nBACKUP_DIR=%s/backups\n' \
                "$state_dir" "$state_dir" "$state_dir"
        } > "$app_dir/.env"
    )
fi
chown "$service_user":"$service_user" "$app_dir/.env"
unset bot_token

(
    cd -- "$app_dir"
    require_empty_database_directory
    prepare_source_directories
    check_python_modules
    as_service "$app_dir/.venv/bin/python" -B -m scripts.migrate_database
    # The plaintext Owner password goes only through stdin and is never stored in .env.
    printf '%s' "$owner_password" | as_service "$app_dir/.venv/bin/python" -B -c '
import os
import sys

from app.database.backup_runtime import live_data_lock
from app.services.admin_auth import initialize

os.environ["OWNER_PASSWORD"] = sys.stdin.buffer.read().decode("utf-8")
try:
    with live_data_lock():
        initialize()
finally:
    os.environ.pop("OWNER_PASSWORD", None)
'
)
unset owner_password

for unit in "$bot_unit" "$web_unit"; do
    (
        set -o noclobber
        cat -- "$source_dir/deploy/$unit" > "$unit_dir/$unit"
    )
    chmod 0644 -- "$unit_dir/$unit"
done
systemctl daemon-reload
(set -o noclobber; printf '%s\n' "$base_domain" > "$complete_marker")

printf '\nHTTPS verified for https://%s and https://%s/mini.\n' "$admin_domain" "$mini_domain" >&3
printf 'Start the application services as described in deploy/install.md. Register https://%s/mini in BotFather if using its menu or Main Mini App.\n' "$mini_domain" >&3
if [[ $mode == 1 ]]; then
    printf 'Securely copy FERNET_KEY and BACKUP_ENCRYPTION_KEY from %s/.env into off-VPS recovery storage.\n' "$app_dir" >&3
else
    printf 'Start only the Admin Web App for recovery. Keep the bot and backup scheduler stopped until restore is complete.\n' >&3
fi
unset fernet_key backup_key
