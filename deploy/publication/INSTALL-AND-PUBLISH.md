# Owner-approved publication procedure

No repository creation or publication has been performed. Choose separate
private source and public distribution repository names with the Owner.
Never upload the working tree to the public repository.

## Private source

Review git status and the full tracked/untracked file inventory. Scan for
secrets and exclude local databases, backups, signing stores and operational
configuration. Include source, internal tests, documentation and build tools.
After explicit approval, create the private repository with
`gh repo create OWNER/PRIVATE_REPO --private`. Review and commit the approved
source locally, then push only after Owner approval. Keep signing material in
the protected external signing store.

## Public distribution

Use a separate clean repository containing only the verified release assets,
public documentation, public verification key and approved release workflow.
Copy the final candidate assets after running
`python deploy/publication/verify-assets.py ASSETS --version v1.0.0_hcm --pin PIN`.
Use the provided public-release.yml.template and verify-assets.py. Configure
the repository variable HCM_RELEASE_KEY_SHA256 with the independently verified
production public-key fingerprint and the release-owner-approval environment
with required reviewers. Review workflow permissions and release asset names.
Create the repository only after approval using
`gh repo create OWNER/PUBLIC_REPO --public`. Commit and push the reviewed public
files only after approval. Push the matching version tag to trigger the
verification workflow, then review the draft release before publishing.
Do not upload private signing material or use test signing keys.

## Installation

The intended public installation is the verified download procedure in
INSTALL.md. Replace OWNER/REPO with the approved public repository. It downloads
the architecture-specific signed archive, verifies the independently pinned
key and checksums, then launches the interactive installer. Do not use a
curl-to-shell command. Verify the public URL and fingerprint before sharing it.

## Rollback

Keep the previous signed release assets and tags. Use the signed update worker
and ROLLBACK.md on installations. Never replace the permanent signing key.
