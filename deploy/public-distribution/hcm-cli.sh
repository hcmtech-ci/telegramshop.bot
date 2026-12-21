#!/bin/sh
set -eu
exec /usr/bin/python3 -B /usr/local/libexec/hcm-manager.py "$@"
