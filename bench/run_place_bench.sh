#!/usr/bin/env bash
# Runs the placement hot-path benchmarks and the open-loop latency harness.
set -euo pipefail
cd "$(dirname "$0")/.."
COMMIT="${COMMIT:-$(git rev-parse --short HEAD)}"
mkdir -p bench/raw
BENCH_RAW="bench/raw/placement_bench_${COMMIT}.txt"
LATENCY_RAW="bench/raw/placement_latency_${COMMIT}.txt"
COMPARE_RAW="bench/raw/placement_benchstat_${COMMIT}.txt"
go test -run='^$' -bench='BenchmarkPlace' -benchmem -count=10 ./internal/placement/ | tee "$BENCH_RAW" >/dev/null
go run golang.org/x/perf/cmd/benchstat@latest bench/raw/placement_bench_baseline_91fdb55.txt "$BENCH_RAW" | tee "$COMPARE_RAW" >/dev/null
go test -run TestPlaceLatencyOpenLoop -v ./internal/placement/ | tee "$LATENCY_RAW" >/dev/null
echo "bench: $BENCH_RAW"
echo "benchstat: $COMPARE_RAW"
echo "latency: $LATENCY_RAW"
