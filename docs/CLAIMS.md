# Claims ledger contract

Every performance number in the README or other user-facing docs must be
resolvable to a row in [`bench/ledger.jsonl`](../bench/ledger.jsonl). The
public-surface contract for `pkg/cambium/v1/...` is summarized in
[`bench/CLAIMS.md`](../bench/CLAIMS.md), and the SLO targets, methodology and
raw paths are in [`docs/SLO.md`](SLO.md).

## How to add a claim

1. Produce the number with a script under `bench/` (or `tools/`) and save the raw output under `bench/raw/`.
2. Append a row to `bench/ledger.jsonl`:
   `{"id","commit","go","hardware","cmd","raw_path","metric","value","ci","display"}`
   where `display` is the exact substring shown in the docs (e.g. `2.97 M events/s`).
3. Put the number in the doc on the same line as an HTML marker: `<!-- claim:<id> -->`.
4. Run `go run ./tools/claims`.

## Current claims

| Claim id | Where | Metric |
|---|---|---|
| `sim-des-throughput` | README status table | discrete-event engine events/s |
| `place-public-32x100` | `docs/SLO.md` | public placement batch benchmark ns/op |
| `place-public-zero-allocs` | `docs/SLO.md`, README | allocations/op after warm-up |
| `place-public-latency-p50` | `docs/SLO.md`, README | pure decision service time p50 |
| `place-public-latency-p99` | `docs/SLO.md`, README | pure decision service time p99 |
| `place-public-latency-p999` | `docs/SLO.md`, README | pure decision service time p999 |
| `integration-placements-wall` | `docs/SLO.md` | end-to-end Linux overlayfs placement rate |
| `integration-service-p50` | `docs/SLO.md` | end-to-end per-placement CPU service time p50 |
| `integration-service-p99` | `docs/SLO.md` | end-to-end per-placement CPU service time p99 |
| `integration-service-p999` | `docs/SLO.md` | end-to-end per-placement CPU service time p999 |
| `integration-rate-capacity` | `docs/SLO.md` | end-to-end CPU-normalized placement capacity |

## Validator rules (`go run ./tools/claims`)

- Every `<!-- claim:id -->` marker must match a ledger row and the row's `display` must appear on that line.
- Every ledger row's `raw_path` must exist.
- Performance-looking numbers (`%`, `ms`, `µs`, `ns/op`, `events/s`, `allocations`, `x faster`) in README.md, FAILURE_TRADEOFFS.md and docs/SLO.md must sit on a line carrying a claim marker (code fences excluded).

## Enforced performance gate

`make perf-gate` is the single regression command. It runs the public
placement zero-allocation test, the calibrated thread-CPU decision service-time
gate (p50/p99/p999) and, when overlayfs is available on Linux, the integration
placement-rate gate. CI invokes it after the race test suite.
