#!/bin/sh
# Install root-owned at /usr/local/libexec/hcm-go-launch.
set -eu
root=/opt/hcm-go
version=$(/usr/local/bin/hcm-release status --root "$root")
case "$version" in
  inactive|'') echo "No active HCM release" >&2; exit 1 ;;
esac
# status validates the version and installed checksum before returning it.
exec "$root/releases/$version/hcm" serve
