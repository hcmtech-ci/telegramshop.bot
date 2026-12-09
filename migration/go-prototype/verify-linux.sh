#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "$0")"
if [[ $(uname -s) != Linux ]]; then
    echo 'This rehearsal requires a disposable Linux environment.' >&2
    exit 1
fi
: "${PYTHON:=python3}"
for tool in go gcc curl /usr/bin/time; do
    command -v "$tool" >/dev/null || { echo "Missing prerequisite: $tool" >&2; exit 1; }
done
umask 077
scratch=$(mktemp -d)
pid=
cleanup() {
    if [[ -n $pid ]]; then kill -TERM "$pid" 2>/dev/null || true; fi
    rm -rf -- "$scratch"
}
trap cleanup EXIT
export SHOP_PHASE_B_DIR="$scratch/b" SHOP_FIXTURE_DIR="$scratch/a"
"$PYTHON" -B phaseb_fixture.py "$SHOP_PHASE_B_DIR"
"$PYTHON" -B fixture.py "$SHOP_FIXTURE_DIR"
CGO_ENABLED=1 go test -race -count=1 ./...
go vet ./...
go test -run '^$' -bench 'BenchmarkPythonSchema' -benchmem -cpu 1 -count 5
go test -c -o "$scratch/restore.test"
/usr/bin/time -v "$scratch/restore.test" -test.run '^TestGoRestoreActivationAndRollback$'
go build -o "$scratch/shop-go" .
wc -c "$scratch/shop-go"
export GO_ADMIN_BIND=127.0.0.1:18099 ADMIN_WEB_ORIGIN=https://fixture.example.test
export ADMIN_DB_PATH="$SHOP_PHASE_B_DIR/admin.sqlite3"
export DB_PATH="$SHOP_PHASE_B_DIR/shop.sqlite3"
FERNET_KEY=$("$PYTHON" -c 'from cryptography.fernet import Fernet; print(Fernet.generate_key().decode())')
export FERNET_KEY
"$scratch/shop-go" serve &
pid=$!
for ((i=0; i<50; i++)); do
    if curl -fsS -o /dev/null http://127.0.0.1:18099/health 2>/dev/null; then break; fi
    kill -0 "$pid"
    sleep 0.1
done
curl -fsS -o /dev/null http://127.0.0.1:18099/health
ps -p "$pid" -o rss,%cpu,etimes
seq 1 200 | xargs -n1 -P4 sh -c 'curl -fsS -o /dev/null -w "%{time_total}\n" http://127.0.0.1:18099/health' health > "$scratch/latency"
sort -n "$scratch/latency" | awk 'NR==100 {print "p50 seconds",$1} NR==190 {print "p95 seconds",$1}'
ps -p "$pid" -o rss,%cpu,etimes
kill -TERM "$pid"
wait "$pid"
pid=
