#!/usr/bin/env bash
set -euo pipefail
umask 077
if [[ $(uname -s) != Linux || $(id -u) == 0 ]]; then
  echo 'Run on Linux as an unprivileged test account.' >&2
  exit 1
fi
: "${SHOP_PHASE_B_DIR:?synthetic Phase B fixture directory required}"
: "${SHOP_FIXTURE_DIR:?synthetic vector directory required}"
: "${RELEASE_EVIDENCE_DIR:?new isolated evidence directory required}"
mkdir -m 700 "$RELEASE_EVIDENCE_DIR"
trap 'echo $? > "$RELEASE_EVIDENCE_DIR/exit-code"' EXIT
export GOMAXPROCS="${GOMAXPROCS:-1}"
export GOMEMLIMIT="${GOMEMLIMIT:-500MiB}"
CGO_ENABLED=1 go test -race -p 1 -timeout 45m -count=1 -json ./... > "$RELEASE_EVIDENCE_DIR/race.jsonl"
go vet ./... > "$RELEASE_EVIDENCE_DIR/vet.txt" 2>&1
echo passed > "$RELEASE_EVIDENCE_DIR/vet-status"
