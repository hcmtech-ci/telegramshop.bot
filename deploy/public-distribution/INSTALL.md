# HCM Manager guided Linux installation

Use a fresh Ubuntu or Debian host with systemd, Python 3, OpenSSL 3, useradd,
runuser and systemd-analyze. The wizard checks prerequisites. On a fresh host,
install missing packages with your distribution package manager, for example

~~~sh
sudo apt-get update
sudo apt-get install python3 openssl passwd util-linux systemd
~~~

The installer starts the private backend without configuring a public
listener. Set up managed HTTPS separately with `sudo hcm ssl`, or provision
an external HTTPS reverse proxy. For managed HTTPS, install trusted Caddy,
socat, and [acme.sh](https://github.com/acmesh-official/acme.sh). HCM uses
a root-owned client at /usr/local/bin/acme.sh or /root/.acme.sh/acme.sh.

Prepare separate public Admin and Mini App DNS names. The standalone challenge
uses TCP 80, which must be free and reachable when issuing or renewing. The
Cloudflare DNS-01 option can issue without inbound TCP 80 using a scoped DNS token.
The dedicated proxy serves HTTPS only on TCP 443. Never expose loopback
port 8099 or stop unrelated services to claim a port. An external proxy
must preserve Host and Origin and restrict the Mini App host to /mini,
 /mini/* and /api/mini/*.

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
password must have at least 15 characters. Telegram polling starts disabled. Enable it only after verifying HTTPS and confirming the staging bot has no other consumer or webhook. The wizard
asks for Yes/No confirmation and reports progress from 0% through verified
completion at 100%. It prints the Admin login URL and Owner username. Use the
password you entered privately during setup.

After confirmation, the wizard creates dedicated accounts and directories,
initializes both databases, creates independent encryption and backup keys,
creates an initial encrypted coordinated backup, installs systemd units and
the signed update worker, and checks loopback before enabling backend startup.
It installs the hcm command. The optional Caddy unit stays stopped until
certificate activation passes both HTTPS health checks. Verify the Owner login and take both encryption keys from the
protected /etc/hcm-go/service.env into an offline vault using a trusted local
secret-management process. Never paste them into chat or shell history.

## Existing or interrupted installation

The wizard refuses existing paths, accounts and units. It never replaces a
database. On a backend installation failure it stops services it started and retains all files,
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
VERSION='v1.0.2_hcm'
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

The wizard validates the bot token before creating files. HTTPS issuance
uses a separate command and never rolls back a healthy backend. Review
the private ACME log if issuance fails and retry `sudo hcm ssl`. Keep the
database and configuration and avoid reinstalling. Verify Admin and Mini App
from another network before enabling the test bot.
