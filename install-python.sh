#!/usr/bin/env bash
# Install from a trusted checkout or a commit-pinned GitHub stream.
set +x
set +a
set -Eeuo pipefail
umask 027

valid_revision() {
    [[ $1 =~ ^[0-9a-f]{40}$ ]]
}

stream_retry() {
    printf 'Retry: TELEGRAMSHOP_INSTALL_REVISION=%s bash <(curl -fsSL https://raw.githubusercontent.com/hcmtech-ci/telegramshop.bot/%s/install-python.sh)\n' "$1" "$1"
}

bootstrap_stream() (
    local revision=$1 work='' log phase
    umask 077
    if [[ $EUID != 0 ]] || ! valid_revision "$revision"; then
        printf 'Source setup requires root and a full Git commit SHA.\n' >&2
        return 1
    fi
    log=$(mktemp /var/log/telegramshop-source.XXXXXXXX.log) || {
        printf 'Could not create a private source setup log in /var/log.\n' >&2
        return 1
    }
    trap 'if [[ -n $work ]]; then rm -rf -- "$work"; fi' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    for phase in 'Creating source directory' 'Downloading pinned source' 'Extracting pinned source'; do
        printf '%s\n' "$phase"
        case "$phase" in
            'Creating source directory')
                if work=$(mktemp -d /tmp/telegramshop-source.XXXXXXXX 2>>"$log") &&
                    mkdir -- "$work/checkout" >>"$log" 2>&1; then continue; fi
                ;;
            'Downloading pinned source')
                if curl -fSL --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 180 \
                    --retry 2 --output "$work/project.tar.gz" \
                    "https://codeload.github.com/hcmtech-ci/telegramshop.bot/tar.gz/$revision" >>"$log" 2>&1; then continue; fi
                ;;
            'Extracting pinned source')
                if tar -xzf "$work/project.tar.gz" --no-same-owner --no-same-permissions \
                    --strip-components=1 -C "$work/checkout" >>"$log" 2>&1 &&
                    [[ -f $work/checkout/install-python.sh && ! -L $work/checkout/install-python.sh ]]; then continue; fi
                ;;
        esac
        printf 'Failed stage: %s\nLog: %s\nCheck disk space, GitHub access, and the commit SHA.\n' "$phase" "$log" >&2
        stream_retry "$revision" >&2
        return 1
    done
    printf 'Source log: %s\n' "$log"
    TELEGRAMSHOP_INSTALL_REVISION=$revision bash "$work/checkout/install-python.sh"
)

stream_entry() {
    local revision=${TELEGRAMSHOP_INSTALL_REVISION:-}
    if ! valid_revision "$revision"; then
        printf 'Streamed setup needs TELEGRAMSHOP_INSTALL_REVISION set to the full commit SHA used in the raw URL. See deploy/install.md.\n' >&2
        return 1
    fi
    if ! { exec 3<>/dev/tty; } 2>/dev/null; then
        printf 'A private interactive terminal is required.\n' >&2
        return 1
    fi
    if (( EUID == 0 )); then
        bootstrap_stream "$revision" <&3
    else
        command -v sudo >/dev/null || { printf 'Run from a root shell or install sudo first.\n' >&2; return 1; }
        # Pass code and the pin as arguments. sudo never needs the caller's pipe.
        sudo -- bash -c "$(declare -f valid_revision stream_retry bootstrap_stream)"$'\n''bootstrap_stream "$1"' \
            telegramshop-source "$revision" <&3
    fi
}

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
readonly database_marker=$app_dir/.database-install-complete
readonly contact_file=$app_dir/.install-contact
stage=''
next_step=''
log_path=''

begin_stage() {
    stage=$1
    next_step=$2
    printf '%s\n' "$stage" >&3
}

fail() {
    printf '%s\n' "$1" >&2
    if [[ -n $stage ]]; then
        printf '\nFailed stage: %s\n%s\nLog: %s\n%s\n' "$stage" "$1" "$log_path" "$next_step" >&3
        if valid_revision "${TELEGRAMSHOP_INSTALL_REVISION:-}"; then
            stream_retry "$TELEGRAMSHOP_INSTALL_REVISION" >&3
        else
            printf 'Retry: sudo bash install-python.sh\n' >&3
        fi
    fi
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
        printf 'Three invalid attempts. Restarting the setup wizard.\n' >&3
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

valid_owner_id() {
    local LC_ALL=C
    [[ $1 =~ ^[1-9][0-9]{0,18}$ ]] &&
        { (( ${#1} < 19 )) || [[ $1 < 9223372036854775807 || $1 == 9223372036854775807 ]]; }
}

ask_owner_password() {
    local LC_ALL=C.UTF-8 confirmation remaining error
    for remaining in 2 1 0; do
        ask_hidden 'Owner password (6–128 characters): ' owner_password
        ask_hidden 'Confirm Owner password: ' confirmation
        if ! (( ${#owner_password} >= 6 && ${#owner_password} <= 128 )) ||
            ! printf '%s' "$owner_password" | iconv -f UTF-8 -t UTF-8 >/dev/null 2>&1; then
            error='Enter a valid UTF-8 password of 6–128 characters.'
        elif [[ $owner_password != "$confirmation" ]]; then
            error='The passwords do not match.'
        else
            return 0
        fi
        invalid_attempt "$remaining" "$error" || return 1
    done
}

yes_no() { matches "$1" '^[Yy]([Ee][Ss])?$|^[Nn]([Oo])?$|^$'; }
is_yes() { matches "$1" '^[Yy]([Ee][Ss])?$'; }

valid_backend_port() {
    [[ $1 =~ ^[1-9][0-9]{3,4}$ ]] && (( $1 >= 1024 && $1 <= 65535 ))
}

load_backend_listeners() {
    local tables=(/proc/net/tcp)
    [[ ! -e /proc/net/tcp6 ]] || tables+=(/proc/net/tcp6)
    # Include wildcard listeners and both address families before packages are installed.
    backend_listeners=$(awk 'FNR > 1 && $4 == "0A" {sub(/^.*:/, "", $2); print toupper($2)}' "${tables[@]}") ||
        fail 'Could not inspect local TCP listeners.'
}

backend_port_available() {
    local hex
    printf -v hex '%04X' "$1"
    [[ $'\n'$backend_listeners$'\n' != *$'\n'"$hex"$'\n'* ]]
}

validate_backend_choice() {
    local candidate=${1:-$2}
    valid_backend_port "$candidate" || return 1
    load_backend_listeners
    backend_port_available "$candidate"
}

choose_backend_port() {
    backend_port=8080
    load_backend_listeners
    backend_port_available "$backend_port" && return 0

    local suggested choice
    for (( suggested=8081; suggested<=65535; suggested++ )); do
        backend_port_available "$suggested" && break
    done
    (( suggested <= 65535 )) || fail 'No available loopback port was found above TCP 8080.'
    printf 'TCP 8080 is already in use. Choose an internal port for Telegram Shop.\n' >&3
    ask_validated ask "Internal loopback port [$suggested]: " choice validate_backend_choice \
        'Enter an unused TCP port from 1024 to 65535.' "$suggested" || return 1
    backend_port=${choice:-$suggested}
}

collect_inputs() {
    case "$installation" in
        fresh)
            printf '\n1) Fresh Install\n2) Prepare for Backup Restore\n' >&3
            ask_validated ask 'Mode [1/2]: ' mode matches 'Choose 1 or 2.' '^[12]$' || return 1
            ;;
        partial)
            printf '\n3) Resume Setup (saved installation found)\n' >&3
            ask_validated ask 'Mode [3]: ' choice matches 'Choose 3 to reuse the saved setup.' '^3$' || return 1
            ;;
    esac

    printf '\nDomain and HTTPS\n' >&3
    if [[ $installation == fresh ]]; then
        ask_validated ask 'Base domain (example.com): ' base_domain valid_domain \
            'Enter a DNS domain without a scheme, path, IP address, or port.' || return 1
        base_domain=${base_domain,,}
        choose_backend_port || return 1
    fi
    admin_domain=admin.$base_domain
    mini_domain=mini.$base_domain
    local digest
    digest=$(printf '%s' "$base_domain" | sha256sum) || fail 'Could not derive the certificate name.'
    cert_name=telegramshop-${digest%% *}
    if [[ -z $contact_email && ! -r /etc/letsencrypt/live/$cert_name/fullchain.pem ]]; then
        ask_validated ask 'Let’s Encrypt contact email: ' contact_email matches \
            'Enter a valid contact email.' "$email_pattern" || return 1
    fi

    if [[ $installation == fresh ]]; then
        printf '\nTelegram bot\n' >&3
        ask_validated ask_hidden 'Bot token: ' bot_token matches \
            'Invalid Telegram bot token format.' '^[0-9]+:[A-Za-z0-9_-]{20,100}$' || return 1
        ask_validated ask 'Bot username (without @): ' bot_username matches \
            'Enter a valid Telegram bot username without @.' '^[A-Za-z0-9_]{5,32}$' || return 1
        printf '\nOwner account\n' >&3
        ask_validated ask 'Owner username: ' owner_username matches \
            'Use 3–64 letters, digits, dots, underscores or hyphens.' '^[A-Za-z0-9_.-]{3,64}$' || return 1
        ask_validated ask 'Owner numeric Telegram ID: ' owner_id valid_owner_id \
            'Enter a positive numeric Telegram ID.' || return 1
        if [[ $mode == 2 ]]; then
            printf '\nRecovery keys\n' >&3
            ask_validated ask_hidden 'Original FERNET_KEY: ' fernet_key matches \
                'Enter the original Fernet-format FERNET_KEY.' '^[A-Za-z0-9_-]{43}=$' || return 1
            ask_validated ask_hidden 'Original BACKUP_ENCRYPTION_KEY: ' backup_key matches \
                'Enter the original Fernet-format BACKUP_ENCRYPTION_KEY.' '^[A-Za-z0-9_-]{43}=$' || return 1
        fi
    fi
    if [[ $installation != complete && $database_ready == 0 ]]; then
        [[ $installation == fresh ]] || printf '\nOwner account (saved username and ID)\n' >&3
        ask_owner_password || return 1
    fi

    local label='Fresh Install'
    [[ $mode == 1 ]] || label='Prepare for Backup Restore'
    case "$installation" in
        partial) label="Resume Setup / $label" ;;
        complete) label="Verify existing installation / $label" ;;
    esac
    printf '\n%s\n  Admin: https://%s/login\n  Mini:  https://%s/mini\n  TCP 80: ACME and redirects · TCP 443: HTTPS\n  Internal app: 127.0.0.1:%s\n' \
        "$label" "$admin_domain" "$mini_domain" "$backend_port" >&3
    ask_validated ask 'Confirm and continue? [y/N]: ' confirm yes_no 'Enter y or n.' || return 1
    is_yes "$confirm" || cancel 0
}

prompt_setup() {
    while :; do
        unset admin_domain mini_domain bot_token bot_username owner_username owner_password owner_id fernet_key backup_key
        base_domain=$saved_domain
        contact_email=$saved_contact
        mode=$saved_mode
        backend_port=$saved_backend_port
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

read_saved_installation() {
    local path config
    for path in "$app_dir" "$state_dir"; do
        [[ -d $path && ! -L $path && $(stat -c %u -- "$path") == 0 ]] ||
            fail "Unexpected installation directory at $path. Back up the installation and see deploy/install.md."
    done
    [[ -d $state_dir/database && ! -L $state_dir/database &&
       -d $state_dir/backups && ! -L $state_dir/backups ]] ||
        fail 'Unexpected data directories. Back up the installation and see deploy/install.md.'
    [[ -f $app_dir/.env && ! -L $app_dir/.env && $(stat -c %a -- "$app_dir/.env") == 600 ]] ||
        fail 'The saved .env must be a regular file with mode 0600.'
    case "$(stat -c %u -- "$app_dir/.env")" in
        0|"$(id -u "$service_user")") ;;
        *) fail 'The saved .env has an unexpected owner.' ;;
    esac
    config=$(/usr/bin/python3 -I - "$app_dir/.env" "$state_dir" <<'PY'
from pathlib import Path
import ipaddress
import re
import sys

env_file, state = sys.argv[1:]
expected = {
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
    base = data.get("ADMIN_WEB_ORIGIN", "").removeprefix("https://admin.")
    trusted = data.pop("ADMIN_TRUSTED_PROXY_IPS", "")
    if trusted:
        for address in trusted.split(","):
            ipaddress.ip_address(address.strip())
    port = data.pop("ADMIN_WEB_PORT", "8080")
    if not re.fullmatch(r"[1-9][0-9]{3,4}", port) or not 1024 <= int(port) <= 65535:
        raise ValueError
    if (data.keys() != expected.keys() | patterns.keys() | {"ADMIN_WEB_ORIGIN", "MINI_APP_ORIGIN"}
            or data["ADMIN_WEB_ORIGIN"] != f"https://admin.{base}"
            or data["MINI_APP_ORIGIN"] != f"https://mini.{base}"
            or any(data[key] != value for key, value in expected.items())
            or any(not re.fullmatch(pattern, data[key]) for key, pattern in patterns.items())
            or int(data["OWNER_TELEGRAM_ID"]) > 9223372036854775807):
        raise ValueError
    if not re.fullmatch(r"[a-z0-9.-]+", base):
        raise ValueError
    print(base, "1" if data["BACKUP_SCHEDULER_ENABLED"] == "1" else "2", port)
except (OSError, ValueError):
    sys.exit(1)
PY
    ) || fail 'This installer cannot recognize the saved .env. Back it up and see deploy/install.md.'
    read -r saved_domain saved_mode saved_backend_port <<< "$config"
    valid_domain "$saved_domain" || fail 'The saved base domain is invalid.'
    if present "$contact_file"; then
        [[ -f $contact_file && ! -L $contact_file && $(stat -c '%u:%a' "$contact_file") == 0:600 ]] &&
            IFS= read -r saved_contact < "$contact_file" &&
            matches "$saved_contact" "$email_pattern" || fail 'The saved contact file is invalid. See deploy/install.md.'
    fi
}

matches_marker() {
    [[ -f $1 && ! -L $1 && $(stat -c %u -- "$1") == 0 ]] &&
        cmp -s -- "$1" <(printf '%s\n' "$saved_domain")
}

detect_installation() {
    installation=fresh
    saved_domain='' saved_contact='' saved_mode='' saved_backend_port=8080 database_ready=0
    if present "$app_dir/.env"; then
        getent passwd "$service_user" >/dev/null && getent group "$service_user" >/dev/null ||
            fail "The saved installation is missing the $service_user account or group. Back up its data before repair."
        read_saved_installation
        if present "$complete_marker"; then
            matches_marker "$complete_marker" ||
                fail 'The completion marker does not match the saved configuration. Back up the installation before repair.'
            installation=complete
        else
            installation=partial
            if present "$database_marker"; then
                matches_marker "$database_marker" ||
                    fail 'The database setup marker is unexpected. Back up the installation before repair.'
                for path in shop.sqlite3 admin.sqlite3; do
                    [[ -s $state_dir/database/$path && ! -L $state_dir/database/$path ]] ||
                        fail 'A database from the completed setup is missing. Back up the installation before repair.'
                done
                database_ready=1
            else
                require_empty_database_directory
            fi
        fi
    else
        for path in "$app_dir" "$state_dir" "$source_dir/.env"; do
            if present "$path"; then
                fail "Unexpected path at $path without a saved installer configuration. Back up existing data and see deploy/install.md."
            fi
        done
        if present "$source_dir/database"; then
            [[ -d $source_dir/database && ! -L $source_dir/database ]] || fail 'Unexpected database path in the checkout.'
            local existing_database
            existing_database=$(find "$source_dir/database" -mindepth 1 \
                \( -name '*.sqlite*' -o -name '*.db*' \) -print -quit)
            [[ -z $existing_database ]] || fail 'Existing database in the checkout. Back it up and use a clean checkout.'
        fi
        if getent passwd "$service_user" >/dev/null || getent group "$service_user" >/dev/null; then
            fail "The $service_user account or group already exists without a saved configuration. See deploy/install.md."
        fi
    fi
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

for name in ("scripts.migrate_database", "app.legacy_bot", "app.admin_web", "app.services.admin_auth"):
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
    nginx -t || return 1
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
            fail 'Certificate issuance failed. Set both DNS names to DNS-only, remove unreachable AAAA records, allow inbound TCP 80 (and TCP 443 for HTTPS) in both firewalls, then retry. See the Certbot error in the log.'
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
    systemctl is-enabled --quiet certbot.timer && systemctl is-active --quiet certbot.timer ||
        fail 'The Certbot renewal timer is not enabled and active.'
}

install_main() {
[[ $# -eq 0 ]] || fail 'Use sudo bash install-python.sh from a trusted checkout. Credentials are read interactively.'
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

readonly email_pattern='^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$'
trap 'cancel 130' INT
# Reserve a private log for preflight failures as well as installation failures.
log_path=$(mktemp /var/log/telegramshop-install.XXXXXXXX.log) ||
    fail 'Could not create a private installer log in /var/log.'
exec >>"$log_path" 2>&1
trap 'status=$?; fail "Stage command failed (exit $status)."' ERR
stage='Checking saved installation'
next_step='Review the saved paths and permissions. Preserve existing data before making repairs.'
detect_installation
stage=''
prompt_setup


http_config=$(sed -e "s/__ADMIN_DOMAIN__/$admin_domain/g" -e "s/__MINI_DOMAIN__/$mini_domain/g" "$source_dir/deploy/acme-nginx.conf.template")
render_https_config() {
    local template=$1 domain_placeholder=$2 host=$3
    sed -e "s/$domain_placeholder/$host/g" -e "s/__CERT_NAME__/$cert_name/g" \
        -e "s|http://127.0.0.1:8080;|http://127.0.0.1:$backend_port;|g" "$template"
}

https_config=$(
    render_https_config "$source_dir/deploy/admin-nginx.conf.template" __DOMAIN__ "$admin_domain"
    render_https_config "$source_dir/deploy/mini-app-nginx.conf.template" __SHOP_DOMAIN__ "$mini_domain"
)

check_units() {
    local unit fragment dropins
    systemctl show -p Version --value >/dev/null
    for unit in "$bot_unit" "$web_unit" shopbot.service; do
        fragment=$(systemctl show -p FragmentPath --value "$unit" 2>/dev/null) || fragment=''
        dropins=$(systemctl show -p DropInPaths --value "$unit" 2>/dev/null) || dropins=''
        if present "$unit_dir/$unit" || [[ -n $fragment ]] ||
            present "$unit_dir/$unit.d" || [[ -n $dropins ]] || systemctl is-active --quiet "$unit"; then
            [[ $installation != fresh && $unit != shopbot.service &&
               -f $unit_dir/$unit && ! -L $unit_dir/$unit &&
               ( $fragment == "$unit_dir/$unit" || -z $fragment ) && -z $dropins &&
               ! -e $unit_dir/$unit.d && ! -L $unit_dir/$unit.d ]] &&
                cmp -s -- "$unit_dir/$unit" "$source_dir/deploy/$unit" ||
                fail "Unexpected systemd configuration for $unit. Back up the installation and review the unit."
        elif [[ $installation == complete && $unit != shopbot.service ]]; then
            fail "The completed installation is missing $unit. Back it up before repairing the unit."
        fi
        if [[ $installation != complete ]] && { systemctl is-active --quiet "$unit" || systemctl is-enabled --quiet "$unit"; }; then
            fail "$unit is active or enabled during initial setup. Check its configuration before retrying."
        fi
    done
    if [[ $mode == 2 ]] && { systemctl is-active --quiet "$bot_unit" || systemctl is-enabled --quiet "$bot_unit"; }; then
        fail "Restore mode requires the bot to be stopped and disabled. Run: sudo systemctl disable --now $bot_unit"
    fi
}

package_installed() {
    [[ $(dpkg-query -W -f='${Status}' "$1" 2>/dev/null) == 'install ok installed' ]]
}

install_packages() {
    local package missing=()
    for package in "$@"; do
        if ! package_installed "$package"; then
            missing+=("$package")
        fi
    done
    if (( ${#missing[@]} )); then
        if [[ ${package_lists_ready:-0} == 0 ]]; then
            apt-get -o APT::Update::Error-Mode=any update
            package_lists_ready=1
        fi
        DEBIAN_FRONTEND=noninteractive apt-get install -y "${missing[@]}"
    fi
}

generate_key() {
    /usr/bin/python3 -I -c 'import base64, secrets; print(base64.urlsafe_b64encode(secrets.token_bytes(32)).decode("ascii"))'
}

save_configuration() {
    if [[ $mode == 1 ]]; then
        fernet_key=$(generate_key)
        backup_key=$(generate_key)
    fi
    local scheduler_enabled=0
    [[ $mode != 1 ]] || scheduler_enabled=1

    useradd --system --user-group --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin "$service_user"
    mkdir -m 0750 -- "$app_dir" "$state_dir"
    chown root:"$service_user" "$app_dir" "$state_dir"
    install -d -m 0700 -o "$service_user" -g "$service_user" "$state_dir/database" "$state_dir/backups"
    (
        umask 077
        set -o noclobber
        printf '%s\n' "$contact_email" > "$contact_file"
        {
            printf 'BOT_TOKEN=%s\nFERNET_KEY=%s\n' "$bot_token" "$fernet_key"
            printf 'BACKUP_ENCRYPTION_KEY=%s\nBACKUP_SCHEDULER_ENABLED=%s\n' "$backup_key" "$scheduler_enabled"
            printf 'OWNER_USERNAME=%s\nOWNER_TELEGRAM_ID=%s\nADMIN_WEB_ORIGIN=https://%s\n' \
                "$owner_username" "$owner_id" "$admin_domain"
            printf 'MINI_APP_ORIGIN=https://%s\nMINI_APP_BOT_USERNAME=%s\n' "$mini_domain" "$bot_username"
            printf 'ADMIN_WEB_PORT=%s\n' "$backend_port"
            printf 'DB_PATH=%s/database/shop.sqlite3\nADMIN_DB_PATH=%s/database/admin.sqlite3\nBACKUP_DIR=%s/backups\n' \
                "$state_dir" "$state_dir" "$state_dir"
        } > "$app_dir/.env"
    )
    unset bot_token fernet_key backup_key
}

install_application() {
    local path tree unexpected uid gid
    uid=$(id -u "$service_user")
    gid=$(id -g "$service_user")
    for tree in app scripts; do
        if present "$app_dir/$tree"; then
            [[ -d $app_dir/$tree && ! -L $app_dir/$tree ]] ||
                fail "Unexpected source directory at $app_dir/$tree."
            unexpected=$(find "$app_dir/$tree" ! -uid 0 -o -type l)
            [[ -z $unexpected ]] || fail "Unexpected owner or symlink in $app_dir/$tree."
        fi
    done
    (
        cd -- "$source_dir"
        find app -type f -name '*.py' -exec bash -c '
            set -e
            destination=$1
            group=$2
            shift 2
            for path do
                install -D -m 0640 -o root -g "$group" -- "$path" "$destination/$path"
            done
        ' bash "$app_dir" "$service_user" {} +
        for path in run.py bot.py requirements.txt scripts/migrate_database.py scripts/restore_backup.py \
                    app/mini_app/index.html app/mini_app/shop.css app/mini_app/shop.js; do
            [[ ! -L $app_dir/$path ]] || fail "Unexpected symlink at $app_dir/$path."
            install -D -m 0640 -o root -g "$service_user" -- "$path" "$app_dir/$path"
        done
    )
    prepare_source_directories

    local venv=$app_dir/.venv
    if present "$venv"; then
        [[ -d $venv && ! -L $venv ]] || fail 'Unexpected virtual environment path.'
        case "$(stat -c '%u:%g' -- "$venv")" in
            "0:$gid" | "$uid:$gid") ;;
            *) fail 'Unexpected virtual environment owner. Preserve the existing files and inspect the directory.' ;;
        esac
    fi
    if [[ ! -x $venv/bin/python || $(stat -c %u -- "$venv") != 0 ]] ||
        ! as_service "$venv/bin/python" -I -m pip --disable-pip-version-check check >/dev/null 2>&1 ||
        ! cmp -s -- "$app_dir/requirements.txt" "$app_dir/.installed-requirements"; then
        # Only the installer-owned environment is made writable for the unprivileged pip step.
        install -d -m 0750 -o "$service_user" -g "$service_user" "$venv"
        chown -hR "$service_user:$service_user" "$venv"
        as_service /usr/bin/python3 -m venv "$venv"
        as_service "$venv/bin/python" -I -m pip --isolated --require-virtualenv --disable-pip-version-check \
            install --no-cache-dir -r "$app_dir/requirements.txt"
        as_service "$venv/bin/python" -I -m pip --disable-pip-version-check check
        chown -hR root:"$service_user" "$venv"
        chmod -R go-w -- "$venv"
        install -m 0640 -- "$app_dir/requirements.txt" "$app_dir/.installed-requirements"
    fi
    [[ $(stat -c %u -- "$venv") == 0 ]] || fail 'The virtual environment was not secured after dependency installation.'
    check_python_modules
}

initialize_databases() {
    require_empty_database_directory
    chown "$service_user":"$service_user" "$app_dir/.env"
    # Keep output from configuration-loading application commands out of the installer log.
    as_service "$app_dir/.venv/bin/python" -B -m scripts.migrate_database >/dev/null 2>&1 ||
        fail 'Database initialization failed. Check free space, available memory and database directory permissions before recovery.'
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
' >/dev/null 2>&1 || fail 'Owner initialization failed. Check available memory and preserve both database files for recovery.'
    unset owner_password
    (set -o noclobber; printf '%s\n' "$base_domain" > "$database_marker")
}

http_ok() {
    local status
    status=$(curl -sS --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' "$1") || return 1
    if [[ $status != 200 ]]; then
        printf '%s returned HTTP %s\n' "$1" "$status" >&2
        return 1
    fi
}

app_listening() {
    local pid sockets
    pid=$(systemctl show -p MainPID --value "$web_unit") || return 1
    [[ $pid =~ ^[1-9][0-9]*$ ]] || return 1
    sockets=$(ss -H -ltnp "( sport = :$backend_port )") || return 1
    awk -v address="127.0.0.1:$backend_port" -v owner="pid=$pid," '
        $4 == address && index($0, owner) { loopback = 1 }
        $4 != address && index($0, owner) { exposed = 1 }
        END { exit !(loopback && !exposed) }' <<<"$sockets"
}

check_app_https() {
    local attempt
    for attempt in {1..5}; do
        if app_listening && http_ok "http://127.0.0.1:$backend_port/login" &&
            http_ok "https://$admin_domain/login" && http_ok "https://$mini_domain/mini"; then
            return 0
        fi
        sleep 1
    done
    return 1
}

check_bot_startup() {
    local before after
    systemctl is-active --quiet "$bot_unit" || return 1
    before=$(systemctl show -p MainPID --value "$bot_unit") || return 1
    [[ $before =~ ^[1-9][0-9]*$ ]] || return 1
    sleep 6
    after=$(systemctl show -p MainPID --value "$bot_unit") || return 1
    [[ $after == "$before" ]] && systemctl is-active --quiet "$bot_unit"
}

report_unit() {
    local status
    status=$(systemctl is-active "$1") || true
    printf '  %s — %s\n' "$1" "${status:-unknown}" >&3
}

begin_stage 'Checking installation' 'Review the conflicting path or service before retrying. Keep existing data and configuration.'
check_units
check_config_path "$http_site" "$http_config"
check_config_path "$https_site" "$https_config"

begin_stage 'Checking required system packages' 'Check the apt error in the log, fix package access or interrupted dpkg, then retry.'
install_packages ca-certificates curl dnsutils iproute2 openssl python3 python3-venv
/usr/bin/python3 -I -c 'import sys; sys.exit(sys.version_info < (3, 10))' ||
    fail 'Python 3.10 or newer is required. Use a supported Ubuntu or Debian release.'

begin_stage 'Checking DNS and ports' 'Fix the reported DNS records or port conflict before retrying.'
check_listeners
if [[ $installation != complete ]] || ! systemctl is-active --quiet "$web_unit"; then
    load_backend_listeners
    if ! backend_port_available "$backend_port"; then
        fail "Internal TCP port $backend_port is now in use. For fresh setup rerun to choose another port. For a saved installation see deploy/install.md."
    fi
fi
if ! dns_result=$(/usr/bin/python3 -I "$source_dir/deploy/check-install-dns.py" "$admin_domain" "$mini_domain" 2>&1); then
    fail "$dns_result"
fi
printf '%s\n' "$dns_result"

if [[ $installation == fresh ]]; then
    begin_stage 'Saving installation settings' 'If no valid .env was saved, preserve any partial data and follow the recovery steps in deploy/install.md.'
    save_configuration
fi

begin_stage 'Configuring Nginx, HTTPS, and renewal' 'Review the Nginx or Certbot error in the log. Check DNS-only records and inbound TCP 80/443 at the provider and VPS firewalls.'
if ! package_installed nginx && ! present "$http_site"; then
    # Nginx may start during package installation. Make a later retry recognize its listener.
    if ! present "${http_site%/*}"; then
        install -d -m 0755 -- "${http_site%/*}"
    fi
    write_config "$http_site" "$http_config"
fi
install_packages nginx certbot
configure_https

if [[ $installation != complete ]]; then
    if (( ! database_ready )); then
        begin_stage 'Installing app files and Python dependencies' 'Fix the Python or permissions error in the log, then select Resume Setup.'
        install_application

        begin_stage 'Setting up databases and the Owner account' 'If database files already exist without a completion marker, back them up and follow deploy/install.md before retrying.'
        initialize_databases
    fi
    begin_stage 'Configuring systemd services' 'Review the systemd error and select Resume Setup. Keep your databases and keys.'
    for unit in "$bot_unit" "$web_unit"; do
        if ! present "$unit_dir/$unit"; then
            (umask 022; set -o noclobber; cat -- "$source_dir/deploy/$unit" > "$unit_dir/$unit")
        fi
        chmod 0644 -- "$unit_dir/$unit"
    done
    systemctl daemon-reload
    (set -o noclobber; printf '%s\n' "$base_domain" > "$complete_marker")
fi

started_services=0
if [[ $mode == 1 ]]; then
    if ! systemctl is-active --quiet "$bot_unit" || ! systemctl is-active --quiet "$web_unit"; then
        printf '\nStop any old bot instance using this token before starting services.\n' >&3
        ask 'Start and enable both application services now? [y/N]: ' start_services
        if is_yes "$start_services"; then
            begin_stage 'Starting application services' "Check sudo systemctl status $web_unit $bot_unit and their journal before retrying."
            systemctl enable --now "$web_unit" "$bot_unit"
            started_services=1
        fi
    fi
else
    if ! systemctl is-active --quiet "$web_unit"; then
        begin_stage 'Starting the Admin Web App for restore' "Check sudo systemctl status $web_unit. Keep the bot stopped."
        systemctl start "$web_unit"
    fi
fi

printf '\nTLS certificates verified · certbot.timer active\n' >&3
report_unit "$web_unit"
report_unit "$bot_unit"
if systemctl is-active --quiet "$web_unit" || (( started_services )) || [[ $mode == 2 ]]; then
    begin_stage 'Checking app listener and HTTPS routes' \
        "Check sudo systemctl status $web_unit and its journal. Check both URLs from another network if the VPS cannot reach its public IP."
    check_app_https || fail 'The app listener or an HTTPS route failed its check. The sites are not ready.'
    printf 'Admin login and Mini App: HTTP 200 over public HTTPS from this VPS\n' >&3
else
    printf 'Admin Web App is stopped. HTTPS routes are not ready.\n' >&3
    printf 'Start the web app: sudo systemctl enable --now %s\n' "$web_unit" >&3
fi
if [[ $mode == 1 ]]; then
    if systemctl is-active --quiet "$bot_unit" || (( started_services )); then
        begin_stage 'Checking Telegram bot startup' \
            "Check sudo systemctl status $bot_unit and its journal. Confirm the token and stop any other bot instance using it."
        check_bot_startup || fail 'The Telegram bot process did not stay active.'
        printf 'Telegram bot: systemd process stayed active. Check bot replies in Telegram.\n' >&3
    else
        printf 'Telegram bot is stopped.\nStart the bot: sudo systemctl enable --now %s\n' "$bot_unit" >&3
    fi
fi
printf 'Admin login: https://%s/login\nMini App:    https://%s/mini\n' "$admin_domain" "$mini_domain" >&3
if [[ $mode == 1 ]]; then
    printf 'Press Start in the Telegram bot once from the Owner account to receive backups and alerts.\n' >&3
    printf 'Store FERNET_KEY and BACKUP_ENCRYPTION_KEY from %s/.env securely off the VPS.\n' "$app_dir" >&3
else
    printf 'Apply the backup using deploy/install.md. The bot is stopped and backup scheduling is off.\n' >&3
fi
printf 'Optional BotFather menu or Main Mini App URL: https://%s/mini\nLog: %s\n' "$mini_domain" "$log_path" >&3

}

if [[ ${BASH_SOURCE[0]} == /dev/fd/* || ${BASH_SOURCE[0]} == /proc/*/fd/* ]]; then
    stream_entry "$@"
else
    install_main "$@"
fi
