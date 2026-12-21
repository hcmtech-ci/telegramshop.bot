# HCM Manager guided Linux installation

Use a fresh Ubuntu or Debian host with systemd, Python 3, OpenSSL 3, useradd,
runuser and systemd-analyze. The wizard checks prerequisites. On a fresh host,
install missing packages with your distribution package manager, for example

~~~sh
sudo apt-get update
sudo apt-get install python3 openssl passwd util-linux systemd
~~~

For the optional dedicated HTTPS ingress, install the distribution's Caddy
package first. Check whether its default service has already claimed ports 80
or 443. The wizard refuses occupied ports and never stops other services.
Alternatively use an existing trusted HTTPS reverse proxy on the same host.
Do not change a shared proxy or firewall without its operator's approval.

Prepare separate public DNS names for Admin and Mini App. For Caddy, both names
must resolve to this host and inbound TCP 80/443 must be permitted by your
provider. The wizard does not change firewall rules. For an existing local
proxy, configure both names to proxy to 127.0.0.1:8099 with the original Host and
Origin. Restrict the Mini App hostname to /mini, /mini/* and /api/mini/*.
Overwrite forwarded client IP headers at the trusted proxy. Configure valid
public TLS certificates and preserve the Admin origin. Never expose port 8099.

## Verify before execution

Obtain the production public-key fingerprint through an independent trusted
channel. Extract the package into a new directory as an unprivileged user.
Compare release-public.pem with that fingerprint, then verify manifest.json
with OpenSSL and all file hashes against its files object. See the public
installation command below. Stop on any mismatch.
The installer's own checks supplement this initial verification.

~~~sh
sha256sum release-public.pem
openssl pkeyutl -verify -pubin -inkey release-public.pem -rawin -in manifest.json -sigfile manifest.sig
sha256sum -c SHA256SUMS
~~~

Before relying on SHA256SUMS, verify its hash against the signed manifest:

~~~sh
python3 -c 'import hashlib,json; assert hashlib.sha256(open("SHA256SUMS","rb").read()).hexdigest()==json.load(open("manifest.json"))["files"]["SHA256SUMS"]'
~~~

The checksum list verifies every listed file. For complete signed-manifest
verification the wizard also verifies each file and the host architecture.
Run in a private interactive terminal, using the independently verified pin.

~~~sh
sudo sh install.sh --trusted-key-sha256 FINGERPRINT
~~~

The production fingerprint for this release is
3ebc0c418e34b99bb895e7090b01fc019f3031d2761977a9457110f1e1d7415c.
Confirm it independently before use. The wizard asks for both hostnames,
public GitHub release repository, Owner username, numeric Telegram ID,
password and bot token. Password and token entry are hidden. The Owner
password must have at least 15 characters. Telegram polling is off unless
explicitly enabled. Ensure no other consumer or webhook uses the bot. The wizard
asks for Yes/No confirmation and reports progress from 0% through verified
completion at 100%. It prints the Admin login URL and Owner username. Use the
password you entered privately during setup.

After confirmation, the wizard creates dedicated accounts and directories,
initializes both databases, creates independent encryption and backup keys,
creates an initial encrypted coordinated backup, installs systemd units and
the signed update worker, and checks loopback and public HTTPS health before
enabling startup. It installs the hcm command. A managed Caddy service is
optional. Verify the Owner login and take both encryption keys from the
protected /etc/hcm-go/service.env into an offline vault using a trusted local
secret-management process. Never paste them into chat or shell history.

## Existing or interrupted installation

The wizard refuses existing paths, accounts and units. It never replaces a
database. On failure it stops services it started and retains all files,
including partial databases and encrypted backups. Inspect the exact paths and
systemd state as root. Do not rerun over the partial installation or delete
markers. Preserve /etc/hcm-go, /var/lib/hcm-go, /var/lib/hcm-update-backups,
the signed installer and any Caddy state. Use the coordinated restore and
rollback instructions in ROLLBACK.md. For an unrecognized partial install,
recover on a fresh host after preserving evidence.

Use hcm help or hcm for management. See CLI.md. Updates and rollback use the
Owner-authenticated signed worker. Keep both encryption keys and verified
backups offline. The installer does not configure a public firewall, change
3x-UI or create VPN clients.

## Download from a public GitHub release

Use the Owner-approved public repository and independently verified fingerprint.
The publication owner supplies the repository name. Download as an unprivileged
user into a new directory. Verify the manifest signature and its checksum-list
binding before running the installer. The complete command below assumes
Linux amd64 or arm64, Python 3 and OpenSSL are installed.

~~~sh
set -eu
PUBLIC_REPO='OWNER/REPO'
PIN='3ebc0c418e34b99bb895e7090b01fc019f3031d2761977a9457110f1e1d7415c'
VERSION='v1.0.0_hcm'
case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo 'Unsupported architecture' >&2; exit 1 ;;
esac
WORK=$(mktemp -d)
cd "$WORK"
curl --fail --location --proto '=https' --tlsv1.2 -o release.tar.gz \
  "https://github.com/$PUBLIC_REPO/releases/download/$VERSION/install-linux-$ARCH.tar.gz"
python3 - <<'PYEXTRACT'
import pathlib, tarfile
with tarfile.open("release.tar.gz", "r:gz") as archive:
    members = archive.getmembers()
    names = [m.name for m in members]
    assert len(names) == len(set(names)) and len(names) < 100
    assert all(m.isfile() and pathlib.PurePosixPath(m.name).name == m.name
               and m.name not in (".", "..") and m.size < 500_000_000 for m in members)
    for m in members:
        with open(m.name, "xb") as out:
            out.write(archive.extractfile(m).read())
PYEXTRACT
printf '%s  %s\n' "$PIN" release-public.pem | sha256sum -c -
openssl pkeyutl -verify -pubin -inkey release-public.pem -rawin -in manifest.json -sigfile manifest.sig
python3 - <<'PYVERIFY'
import hashlib, json
assert hashlib.sha256(open("SHA256SUMS","rb").read()).hexdigest() == json.load(open("manifest.json"))["files"]["SHA256SUMS"]
PYVERIFY
sha256sum -c SHA256SUMS
chmod u+x hcm hcm-release
sudo sh install.sh --trusted-key-sha256 "$PIN"
~~~

Review the installation prompts in a private terminal. Keep the downloaded
directory until installation succeeds. Replace OWNER/REPO with the approved
public distribution repository before executing these commands.

## Next signed build: Telegram and external acceptance

The source wizard verifies the bot token with Telegram getMe before creating files. If polling is requested, it also checks getWebhookInfo and rejects an active webhook without changing it. Token/network failure stops before installation; stop any other poller yourself. Never share a raw token. Check the Admin URL at /console/ and Mini App URL at /mini/ from an independent network, then send /start to the bot. VPS-side TLS checks alone do not prove outside access. Existing installations should use the public bootstrap --diagnose, not the fresh wizard. This source change requires a newly signed package before it can affect a released binary distribution.
