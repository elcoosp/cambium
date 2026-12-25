# Public-surface performance claims

Every measurable performance claim about the exported `pkg/cambium/v1/...`
packages resolves to a row in [`ledger.jsonl`](ledger.jsonl) and a raw output
under [`raw/`](raw/). The machine-checked contract is
[`../docs/CLAIMS.md`](../docs/CLAIMS.md); the SLO targets and enforced gates
are in [`../docs/SLO.md`](../docs/SLO.md).

## Public placement claims

| Claim id | Metric | Meaning | Gate |
|---|---|---|---|
| `place-public-32x100` | `ns_per_op` | 32-sibling x 100-host batch through `pkg/cambium/v1/placement.Place`, public import path | benchmarked, not a hard gate (host-load sensitive) |
| `place-public-zero-allocs` | `allocations_per_op` | `testing.AllocsPerRun` on the public `Place` after warm-up | `TestPlaceZeroAllocs` in `make perf-gate` |
| `place-public-latency-p50` | `p50_ns` | pure decision service time, thread CPU clock, best of 3 | `TestPlaceLatencyOpenLoop` in `make perf-gate` |
| `place-public-latency-p99` | `p99_ns` | pure decision service time, thread CPU clock | `TestPlaceLatencyOpenLoop` in `make perf-gate` |
| `place-public-latency-p999` | `p999_ns` | pure decision service time, thread CPU clock | `TestPlaceLatencyOpenLoop` in `make perf-gate` |
| `integration-placements-wall` | `placements_per_second` | parallel end-to-end placements with real Linux overlayfs workspace fork, write and destroy | benchmark only; wall time is host-load sensitive |
| `integration-service-p50` | `p50_ns` | per-placement thread-CPU service time including overlayfs fork, write and destroy | `TestIntegrationPlacementSLO` when overlayfs is available |
| `integration-service-p99` | `p99_ns` | same as above, p99 | `TestIntegrationPlacementSLO` when overlayfs is available |
| `integration-service-p999` | `p999_ns` | same as above, p999 | `TestIntegrationPlacementSLO` when overlayfs is available |
| `integration-rate-capacity` | `placements_per_second_cpu_capacity` | `GOMAXPROCS / p50 thread-CPU service time` | `TestIntegrationPlacementSLO` when overlayfs is available |

## How to reproduce

- Public placement benchmark and latency harness:
  `./bench/run_place_bench.sh` (writes `bench/raw/placement_*_<commit>.txt`
  and the benchstat comparison).
- Overlayfs integration benchmark and calibrated SLO test:
  `./bench/run_integration_bench.sh` (runs in privileged `golang:1.27.5`, uses
  a tmpfs for overlayfs upper/work directories, and requires the benchmark to
  report `overlay=1` via `CAMBIUM_REQUIRE_OVERLAY=1`).
- Regression gate: `make perf-gate`.
- Crash/regression check: `go run ./tools/claims`.

## Updating a baseline or SLO intentionally

1. Re-run the relevant script above on an idle host and save the new raw file
   under `bench/raw/`.
2. Append a new ledger row (never edit the historical rows) with the current
   commit, Go version, hardware, command, raw path, metric and value.
3. Update the threshold constant only in the same PR that explains why the
   cost or target changed; do not relax a threshold to make a noisy run pass.
4. Update [`../docs/SLO.md`](../docs/SLO.md) and the claim display strings, then
   run `go run ./tools/claims` and `make perf-gate`.
