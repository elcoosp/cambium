# bench/

Every performance number quoted anywhere in this repository must come from a script here and be recorded in `ledger.jsonl`:

```json
{"id":"...","commit":"...","go":"...","hardware":"...","cmd":"...","raw_path":"...","metric":"...","value":0,"ci":[0,0]}
```

## Placement hot path

- `bench/raw/placement_bench_baseline_91fdb55.txt` — map-based baseline (`BenchmarkPlace32x100`, `BenchmarkPlaceSmall`, `-count=10`).
- `bench/raw/placement_bench_interned.txt` — interned bitset hot path (`-count=10`).
- `bench/raw/placement_benchstat_baseline_vs_interned.txt` — benchstat comparison (loaded host).
- `bench/raw/placement_bench_final.txt` and `bench/raw/placement_benchstat_final.txt` — end-of-phase rerun (186.3 µs/op, 0 allocs/op).
- `bench/raw/placement_latency.txt` — open-loop latency harness output (p50/p99/p999 from intended send time, 32 siblings × 100 hosts).
- `bench/run_place_bench.sh` — re-runs the placement benchmarks and latency harness on the public `pkg/cambium/v1/placement` path.
- `bench/raw/placement_bench_f5c2ab1.txt`, `placement_latency_f5c2ab1.txt`, `placement_benchstat_f5c2ab1.txt` — public-path rerun on the shared Mac mini (load ~64–93).
- `bench/run_integration_bench.sh` — runs the overlayfs workspace-fork integration benchmark and calibrated SLO test in privileged `golang:1.27.5` with a tmpfs for overlay upper/work.
- `bench/raw/integration_bench_f5c2ab1.txt`, `integration_slo_f5c2ab1.txt` — overlayfs integration benchmark (`overlay=1`) and thread-CPU SLO test.

Ledger rows: `place-32x100-baseline`, `place-32x100-interned`, `place-32x100-interned-rerun`, `place-latency-32x100`, plus the public-path rows `place-public-32x100`, `place-public-zero-allocs`, `place-public-latency-p50`, `place-public-latency-p99`, `place-public-latency-p999`, `integration-placements-wall`, `integration-service-p50`, `integration-service-p99`, `integration-service-p999`, `integration-rate-capacity`.

Latency is measured with an open-loop generator: intended send times are fixed ahead of time and each decision's latency is measured from its intended time, so a slow decision is never hidden behind the previous one (no coordinated omission). `TestPlaceLatencyOpenLoop` enforces p50 < 500 µs, p99 < 1 ms and p999 < 2 ms on the pure decision service time in non-race runs; the open-loop assertion is only enforced when a calibrated no-op baseline is clean. `make perf-gate` runs the zero-allocation and SLO gates. SLO targets and caveats are in [`../docs/SLO.md`](../docs/SLO.md).
