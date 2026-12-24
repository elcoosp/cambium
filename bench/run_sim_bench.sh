#!/usr/bin/env bash
# Runs the discrete-event engine benchmark and appends a ledger row.
set -euo pipefail
cd "$(dirname "$0")/.."
COMMIT="${COMMIT:-$(git rev-parse --short HEAD)}"
HW="$(sysctl -n machdep.cpu.brand_string 2>/dev/null || uname -m)"
GO="$(go version | awk '{print $3}')"
RAW_FILE="bench/raw/sim_bench_${COMMIT}.txt"
mkdir -p bench/raw
go test -run='^$' -bench=BenchmarkClockRun -benchtime=5x ./internal/sim/ | tee "$RAW_FILE" >/dev/null
VALUE="$(awk '/BenchmarkClockRun/ {for (i=1;i<=NF;i++) if ($i == "events/s") print $(i-1)}' "$RAW_FILE")"
if [ -z "$VALUE" ]; then echo "failed to parse events/s" >&2; exit 1; fi
python3 - "$COMMIT" "$GO" "$HW" "$RAW_FILE" "$VALUE" >> bench/ledger.jsonl <<'PY'
import json, sys
commit, go, hw, raw, value = sys.argv[1:6]
print(json.dumps({
    "id": "sim-des-throughput",
    "commit": commit,
    "go": go,
    "hardware": hw,
    "cmd": "go test -run=^$ -bench=BenchmarkClockRun -benchtime=5x ./internal/sim/",
    "raw_path": raw,
    "metric": "events_per_second",
    "value": float(value),
    "ci": None,
}, separators=(",", ":")))
PY
