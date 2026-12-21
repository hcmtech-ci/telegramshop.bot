#!/bin/sh
set -u
r=$1
cd "$r/src" || exit 1
export SHOP_PHASE_B_DIR="$r/phaseb-fixed" SHOP_FIXTURE_DIR="$r/vector"
go test -run '^$' -bench 'BenchmarkWalletRead|BenchmarkPythonSchemaWallet|BenchmarkPythonSchemaPrepared' -benchtime=1s -count=1 -cpu=1 -benchmem > "$r/evidence-last/bench-fixture.txt" 2>&1
echo $? > "$r/evidence-last/bench-fixture-status"
