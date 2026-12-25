<div align="center">
  <img src="https://cdn.jsdelivr.net/gh/elcoosp/cambium@main/docs/logo.jpg" alt="Cambium logo" width="300"/>
  <p>
    <strong>Lineage-aware placement and eviction for branching agent sandboxes in Go.</strong><br/>
    Cambium schedules the sibling workspaces a code agent forks, pricing layer transfer against CPU contention and cache eviction instead of spreading or stacking blindly.
  </p>
  <p>
    <a href="https://github.com/elcoosp/cambium/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/elcoosp/cambium/ci.yml?style=flat-square&label=build" alt="CI status"/></a>
    <a href="go.mod"><img src="https://img.shields.io/badge/go-1.27-00ADD8?style=flat-square" alt="Go 1.27"/></a>
    <a href="LICENSE"><img src="https://img.shields.io/github/license/elcoosp/cambium?style=flat-square" alt="License"/></a>
    <img src="https://img.shields.io/badge/status-hardening-orange?style=flat-square" alt="Status: hardening"/>
  </p>
</div>

## What is real today

Roadmap rows CB-P0-01 through CB-P6-03 are implemented; row-by-row evidence lives in [`docs/STATUS.md`](docs/STATUS.md) and [`docs/status.json`](docs/status.json). Linux-only paths (cgroup v2, overlayfs, UDS peer credentials) are build-tagged and cross-compiled on macOS; the full suite including those tests was executed green in a privileged Linux container (`golang:1.27.5`), and CI runs it natively on Ubuntu.

| Component | State | Notes |
|---|---|---|
| `pkg/cambium/v1/model` | Implemented, tested | Types, `Reason{TransferNs, ContentionNs, EvictionNs}`, real invariant checkers I1/I2/I3 (`ValidateInvariant1/2/3`). |
| `pkg/cambium/v1/placement` | Implemented, tested | Cost-minimizing batch placement: real layer bytes, nanoseconds (`BytesToNs`), byte-capacity eviction pricing, demand/free admission, per-host in-flight dedup, deterministic ordering, interned bitset hot path with reusable scratch. `Explain` returns the chosen host, cost breakdown and why each candidate host lost. Golden scenarios + rapid properties + zero-allocation gate. |
| `pkg/cambium/v1/eviction` | Implemented, tested | Byte-capacity LRU with pinning, ancestor-aware LRU, overflow-safe value density `live_descendants × refetch_ns / bytes`. |
| `internal/policy` | Implemented, tested | Pure, fit-aware baselines: least-loaded, random (seeded, pure), round-robin, locality. |
| `internal/slowdown` | Implemented, tested | Per-stage factor table with deterministic `String()`. Defaults are placeholders, not measurements. |
| `internal/eval` | Implemented, tested | 30-seed sweep with 95% CIs, losing-region detection; `make eval` regenerates raw rows, summary and figures ([`docs/figures/`](docs/figures/)). |
| `internal/sim` | Implemented, tested | Heap-ordered (time, seq) discrete-event engine, virtual clock, injected seed, canonical NDJSON log with SHA-256 hash; 1 000 same-seed runs byte-identical. 2.97 M events/s on Apple M4 <!-- claim:sim-des-throughput -->. |
| `pkg/cambium/v1/trace` | Implemented, tested | Version 1 JSON schema ([`spec/trace-v1.schema.json`](spec/trace-v1.schema.json)), strict parser, `FuzzParseTrace`, lineage generator (children inherit all parent layers + private SHA-256 deltas), golden traces. |
| `internal/metrics` | Implemented, tested | Injected-clock event rate, sorted deterministic `Summary()`. |
| `internal/admission` | Implemented, tested | Bounded admission queue with deadlines: earliest-deadline-first, rejects on overflow, expires against an injected virtual clock, no overcommit (rapid I1 property). |
| `internal/layerstore` | Implemented, tested | Content-addressed store: SHA-256-verified reads, atomic temp+fsync+rename writes, hex digest paths, pin refcounts, quota, sorted List/Remove; crash-restart test. |
| `internal/executor` | Implemented, tested | Direct argv runner, env whitelist, per-sandbox cache dir, process-group kill on cancel, cgroup v2 limits on Linux. |
| `internal/controller` | Implemented, tested | cambiumd gRPC service: injected-clock leases, epoch fencing, idempotent placement, restart rebuild from reports, mTLS and Linux UDS peer-cred transport. |
| `internal/workspace` | Implemented, tested | Linux overlayfs fork isolation with a documented copy fallback. |
| `internal/transfer` | Implemented, tested | Token-bucket throttled peer transfer; source-death fallback to another holder then origin. |
| `internal/calibrate`, `internal/simtoreal` | Implemented, measured | Real compile/test/git slowdown calibration (`bench/slowdown.json`) and sim-to-real error report ([`docs/sim-to-real.md`](docs/sim-to-real.md)). |
| `internal/chaos` | Implemented, tested | Seeded real-failure harness: SIGKILL/SIGSTOP on executor process groups, TCP proxy partition with origin fallback, layerstore quota exhaustion; 500 seeded runs check I1-I3. |
| `internal/workload` | Implemented, tested | Real git fork/workload driver with NDJSON journal. |

Security checklist: [`docs/SECURITY.md`](docs/SECURITY.md). Demo: `make demo` ([`docs/DEMO.md`](docs/DEMO.md)). Claims validator: `go run ./tools/claims`.

## Build and test

Requires Go 1.27.5 (see [`go.mod`](go.mod)).

```bash
go build ./...
go test -race ./...
make check   # gofmt check, go vet, golangci-lint, go test -race -count=2, govulncheck
```

`golangci-lint` and `govulncheck` must be installed for `make check`; CI installs/uses them pinned.

## Quickstart

```go
placer := placement.NewPlacer(linkBytes, slowdown)
assignments := placer.Place(view, batch, make([]model.Assignment, len(batch)))
// Each assignment carries Host and Reason{TransferNs, ContentionNs, EvictionNs}.
// Unadmissible sandboxes get model.UnassignedHost.
```

Eviction order for a host cache:

```go
order := eviction.ComputeEvictionOrder(layers)
// Lowest value first: live_descendants * refetch_ns / bytes.
```

Decision trace for one sandbox (chosen host, cost breakdown and why every candidate lost):

```go
decision, err := placer.Explain(view, batch, 4)
fmt.Print(decision)
```

```bash
go run ./cmd/cambium-explain -trace pkg/cambium/v1/trace/testdata/golden/trace-small.json -sandbox 4
go run ./cmd/cambium-explain -seed 1 -fanout 2 -depth 2 -sandbox 4 -json
```

> The core policy packages are importable from another module under `pkg/cambium/v1/` (`model`, `placement`, `eviction`, `trace`). See [`docs/VERSIONING.md`](docs/VERSIONING.md) for the v1 stability contract and [`docs/MIGRATION.md`](docs/MIGRATION.md) for the mapping from the old `internal/` paths.

## Performance claims

Every performance number in this repository resolves to a row in [`bench/ledger.jsonl`](bench/) with raw output under `bench/raw/`. The placement hot path is gated by `testing.AllocsPerRun` (zero allocations after warm-up) and benchmarked against the committed map-based baseline; see the ledger rows `place-32x100-baseline` and `place-32x100-interned`. Public-API SLOs, the integration overlayfs placement rate and the `make perf-gate` regression gate are documented in [`docs/SLO.md`](docs/SLO.md); the public path currently measures 145.625 µs p99 <!-- claim:place-public-latency-p99 --> with 0 allocs/op <!-- claim:place-public-zero-allocs -->.

## Design and tracking

- [`docs/architecture.md`](docs/architecture.md): design notes, invariants, failure behaviour (some sections describe the target state).
- [`FAILURE_TRADEOFFS.md`](FAILURE_TRADEOFFS.md): the hypotheses about where Cambium should lose, marked as untested until the sweep runner exists.
- [`docs/STATUS.md`](docs/STATUS.md): dated evidence log per roadmap row.
- [`milestones/`](milestones/): one card per roadmap row with front matter.
