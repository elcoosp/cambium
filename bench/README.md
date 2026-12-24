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
- `bench/run_place_bench.sh` — re-runs the placement benchmarks and latency harness.

Ledger rows: `place-32x100-baseline`, `place-32x100-interned`, `place-32x100-interned-rerun`, `place-latency-32x100`.

Latency is measured with an open-loop generator: intended send times are fixed ahead of time and each decision's latency is measured from its intended time, so a slow decision is never hidden behind the previous one (no coordinated omission). `TestPlaceLatencyOpenLoop` enforces p99 < 1 ms in non-race runs.
