# Production release signing

The permanent HCM release identity is Ed25519. The public key is
[release-public.pem](publication/release-public.pem). Its SHA-256 fingerprint is
[release-key.sha256](publication/release-key.sha256). Distribute the fingerprint
through an independent trusted channel before installation. The private key
and its unlock material must never enter Git, release archives, logs or chat.

## Local signing

The current Windows Owner account holds an encrypted PKCS#8 private key in
C:\Users\heinh\Documents\Codex\HCM-Release-Signing. Its unlock secret is
protected by Windows DPAPI for that account. Directory permissions allow only
the current user and SYSTEM. The signing utility checks those permissions and
passes the passphrase to OpenSSL through a pipe. It never writes an unencrypted
private key. Use a trusted checkout, Python with cryptography, and OpenSSL 3.

From the repository root in a local PowerShell console

~~~powershell
$store = 'C:\Users\heinh\Documents\Codex\HCM-Release-Signing'
py -3 scripts/hcm-signing-store.py verify --directory $store
py -3 scripts/hcm-signing-store.py build --directory $store --platform linux -- --source . --app C:\ProtectedBuild\hcm --tool C:\ProtectedBuild\hcm-release --output C:\ProtectedBuild\linux-package --version v1.0.0_hcm --arch amd64
~~~

Use matching verified binaries for each architecture. For Windows select
--platform windows and omit --tool. Output directories must not exist. The
builders reject keys that do not match the pinned public key. Review the
manifest, hashes, package contents and version before any separate publication
approval. The local signer does not publish.

## Recovery

A second encrypted PKCS#8 copy and its separate DPAPI-protected unlock secret
are stored in C:\Users\heinh\Documents\Codex\HCM-Release-Recovery. This copy
was verified locally. DPAPI binds recovery to the Windows account and machine;
this is not an independent disaster-recovery backup.

The Owner should export a portable encrypted copy from a trusted local
interactive console, choosing a strong unique passphrase. Do not enter it in
chat or shell arguments.

~~~powershell
py -3 scripts/hcm-signing-store.py export-backup --directory $store --output C:\Users\heinh\Documents\Codex\HCM-Release-Recovery\owner-portable.pem
~~~

The command verifies the exported key against the pinned public key. Move a
copy to Owner-controlled offline storage and store the passphrase separately
in the Owner's password manager. This off-device step requires Owner action.

To recover, create a new empty directory outside the repository, protect its
ACL against inheritance and grant access only to the current user and SYSTEM.
Use the independently verified public key and the portable backup.

~~~powershell
py -3 scripts/hcm-signing-store.py restore-backup --directory C:\ProtectedRecoveryStore --backup C:\OfflineBackup\owner-portable.pem --public-key deploy/publication/release-public.pem
~~~

The command verifies the public identity before creating a new DPAPI-protected
store. Never overwrite the original store during recovery.

## Installer and update worker

Install the public key only at the protected operator-managed path
/etc/hcm-go/release-public.pem. Set HCM_RELEASE_PUBLIC_KEY to that path,
HCM_RELEASE_KEY_SHA256 to the independently verified fingerprint, and
HCM_PUBLIC_RELEASE_REPO to the Owner-approved public repository. The worker
checks the pin, signed manifest, artifact hashes and application signature.
The installer requires --trusted-key-sha256 with the independently verified
fingerprint. Verify the signature and checksum list before executing any
downloaded installer, as described in public-distribution/INSTALL.md.
These are configuration instructions; no live host was changed.

## GitHub publication

The public repository receives the public key, fingerprint, reviewed release
assets and workflow templates after Owner approval. Set the protected
HCM_RELEASE_KEY_SHA256 repository variable to the independently verified
fingerprint. The workflow compares it to the pinned repository public key
and verifies both architecture manifests and their allowlisted assets.
Configure the release-owner-approval environment before enabling workflows.
Never upload a private key or DPAPI file to GitHub or Actions.

## Rotation

For planned rotation, generate a new key in a new protected directory using
an independently reviewed procedure. Verify its portable backup. Approve the
new public fingerprint and update the installer trust distribution, worker
pin and GitHub public pin through an explicit coordinated change. Retain the
old key securely for historical verification under the retention policy.
For suspected compromise, stop publishing and disable update requests until
the Owner establishes a new trust root out of band. Do not accept a new key
merely because it accompanies a release.
