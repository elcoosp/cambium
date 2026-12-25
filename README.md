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
    <img src="https://img.shields.io/badge/status-v1%20public%20API-orange?style=flat-square" alt="Status: v1 public API"/>
  </p>
</div>

## Cambium v1

The policy core is importable from another module:

```
github.com/elcoosp/cambium/pkg/cambium/v1/model
github.com/elcoosp/cambium/pkg/cambium/v1/placement
github.com/elcoosp/cambium/pkg/cambium/v1/eviction
github.com/elcoosp/cambium/pkg/cambium/v1/trace
```

These four packages import nothing under `internal/` and carry a semantic
version contract: [`docs/VERSIONING.md`](docs/VERSIONING.md). For the
integration surface, cost model, invariants and live-system lifecycle see
[`ARCHITECTURE.md`](ARCHITECTURE.md). The generated API reference is
[`docs/API.md`](docs/API.md) (published on
[pkg.go.dev](https://pkg.go.dev/github.com/elcoosp/cambium/pkg/cambium/v1)).
Moving from the old `internal/` paths? See
[`docs/MIGRATION.md`](docs/MIGRATION.md).

```bash
go get github.com/elcoosp/cambium
```

## Quickstart

Place a sibling batch, then inspect one decision:

```go
lid := model.LayerID{0x01}
view := &model.Cluster{
	Hosts: []model.Host{
		{ID: 1, Free: model.Resources{MilliCPU: 4000, MemBytes: 8 << 30}, CacheBytes: 1 << 30},
		{
			ID: 2, Free: model.Resources{MilliCPU: 4000, MemBytes: 8 << 30},
			Cached: map[model.LayerID]struct{}{lid: {}}, CacheBytes: 1 << 30,
		},
	},
	Layers: map[model.LayerID]model.Layer{lid: {ID: lid, Bytes: 4096}},
}
batch := []model.Sandbox{{
	ID:     1,
	Layers: []model.LayerID{lid},
	Demand: model.Resources{MilliCPU: 500, MemBytes: 1 << 20},
}}

placer := placement.NewPlacer(100_000_000, map[string]int64{
	placement.StageCompile: 1_000_000,
})
out := placer.Place(view, batch, make([]model.Assignment, len(batch)))
// out[0].Host is the chosen host; out[0].Reason carries
// {TransferNs, ContentionNs, EvictionNs}; model.UnassignedHost means
// no host could admit the sandbox.

decision, err := placer.Explain(view, batch, 1)
if err != nil {
	// errors.Is(err, placement.ErrSandboxNotFound) when ID is not in batch.
}
fmt.Print(decision)
// prints the chosen host, cost breakdown, and why every candidate lost.
```

Eviction order for a host cache:

```go
order := eviction.ComputeEvictionOrder(layers)
// Lowest value first: live_descendants * refetch_ns / bytes.
```

Trace v1 input (schema: [`spec/trace-v1.schema.json`](spec/trace-v1.schema.json)):

```go
tr, err := trace.Parse(file)
enc, err := trace.Encode(tr) // canonical JSON with trailing newline
```

Runnable CLIs over the same policy core:

```bash
go run ./cmd/cambium-explain -trace pkg/cambium/v1/trace/testdata/golden/trace-small.json -sandbox 4
go run ./cmd/cambium-explain -seed 1 -fanout 2 -depth 2 -sandbox 4 -json
```

A scheduler-style wrapper (Filter / Score / Schedule) lives in
[`examples/k8s-scheduler-plugin`](examples/k8s-scheduler-plugin/README.md).

## Production posture

| Area | State | Evidence |
|---|---|---|
| Public v1 policy packages | Stable, deterministic, example-tested | [`docs/VERSIONING.md`](docs/VERSIONING.md), [`docs/API.md`](docs/API.md), doc-comment guard in [`tools/apidocs`](tools/apidocs) |
| Placement hot path | Cost-minimizing, deterministic, allocation-free after warm-up | `testing.AllocsPerRun` gate and benchmark ledger rows `place-32x100-baseline` / `place-32x100-interned` |
| Trace input | Versioned schema, strict parser, canonical encoder, fuzzed | [`spec/trace-v1.schema.json`](spec/trace-v1.schema.json), golden traces in `pkg/cambium/v1/trace/testdata` |
| Live control plane | Authenticated gRPC (mTLS or Linux same-UID socket), leases, epoch fencing, idempotent placement | [`docs/SECURITY.md`](docs/SECURITY.md), [`ARCHITECTURE.md`](ARCHITECTURE.md) |
| Failure behaviour | Lease expiry, stale-epoch rejection, restart rebuild, source fallback, quota failure | [`ARCHITECTURE.md`](ARCHITECTURE.md), `internal/chaos` |
| Claims | Every performance number resolves to a ledger row | `go run ./tools/claims`, [`docs/CLAIMS.md`](docs/CLAIMS.md) |

Boundaries: the executor runs trusted workload binaries with argv control,
environment whitelisting, resource limits and process-group kill, not
namespaces or seccomp; the controller treats authenticated callers as one
trusted control plane; Linux-only paths have documented fallbacks. See
[`docs/SECURITY.md`](docs/SECURITY.md) for the item-by-item checklist and
risk acceptances.

## What is real today

Roadmap rows CB-P0-01 through CB-P6-03 are implemented; row-by-row evidence
lives in [`docs/STATUS.md`](docs/STATUS.md) and
[`docs/status.json`](docs/status.json). Linux-only paths (cgroup v2, overlayfs,
UDS peer credentials) are build-tagged and cross-compiled on macOS; the full
suite including those tests was executed green in a privileged Linux container
(`golang:1.27.5`), and CI runs it natively on Ubuntu.

| Component | State | Notes |
|---|---|---|
| `pkg/cambium/v1/model` | Implemented, tested | Types, `Reason{TransferNs, ContentionNs, EvictionNs}`, real invariant checkers I1/I2/I3 (`ValidateInvariant1/2/3`). |
| `pkg/cambium/v1/placement` | Implemented, tested | Cost-minimizing batch placement: real layer bytes, nanoseconds (`BytesToNs`), byte-capacity eviction pricing, demand/free admission, per-host in-flight dedup, deterministic ordering, interned bitset hot path with reusable scratch. `Explain` returns the chosen host, cost breakdown and why each candidate host lost. Golden scenarios + rapid properties + zero-allocation gate. |
| `pkg/cambium/v1/eviction` | Implemented, tested | Byte-capacity LRU with pinning, ancestor-aware LRU, overflow-safe value density `live_descendants × refetch_ns / bytes`. |
| `pkg/cambium/v1/trace` | Implemented, tested | Version 1 JSON schema ([`spec/trace-v1.schema.json`](spec/trace-v1.schema.json)), strict parser, `FuzzParseTrace`, lineage generator (children inherit all parent layers + private SHA-256 deltas), golden traces. |
| `internal/policy` | Implemented, tested | Pure, fit-aware baselines: least-loaded, random (seeded, pure), round-robin, locality. |
| `internal/slowdown` | Implemented, tested | Per-stage factor table with deterministic `String()`. Defaults are placeholders, not measurements. |
| `internal/eval` | Implemented, tested | 30-seed sweep with 95% CIs, losing-region detection; `make eval` regenerates raw rows, summary and figures ([`docs/figures/`](docs/figures/)). |
| `internal/sim` | Implemented, tested | Heap-ordered (time, seq) discrete-event engine, virtual clock, injected seed, canonical NDJSON log with SHA-256 hash; 1 000 same-seed runs byte-identical. 2.97 M events/s on Apple M4 <!-- claim:sim-des-throughput -->. |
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

## Build and test

Requires Go 1.27.5 (see [`go.mod`](go.mod)).

```bash
go build ./...
go test -race ./...
make check   # gofmt check, go vet, golangci-lint, go test -race, govulncheck, claims, API doc check
make apidocs # regenerate docs/API.md from the v1 packages
```

`golangci-lint` and `govulncheck` must be installed for `make check`; CI
installs/uses them pinned.

## Performance claims

Every performance number in this repository resolves to a row in [`bench/ledger.jsonl`](bench/) with raw output under `bench/raw/`. The placement hot path is gated by `testing.AllocsPerRun` (zero allocations after warm-up) and benchmarked against the committed map-based baseline; see the ledger rows `place-32x100-baseline` and `place-32x100-interned`. Public-API SLOs, the integration overlayfs placement rate and the `make perf-gate` regression gate are documented in [`docs/SLO.md`](docs/SLO.md); the public path currently measures 145.625 µs p99 <!-- claim:place-public-latency-p99 --> with 0 allocs/op <!-- claim:place-public-zero-allocs -->.

## Design and tracking

- [Production readiness checklist](docs/PRODUCTION_READINESS.md).

- [`ARCHITECTURE.md`](ARCHITECTURE.md): the integrator contract — integration
  surface, cost model, data flow, invariants, live-system lifecycle, failure
  modes and configuration knobs.
- [`docs/adr/`](docs/adr/README.md): architecture decision records for the
  public API choices.
- [`docs/architecture.md`](docs/architecture.md): original design notes and
  non-goals.
- [`docs/VERSIONING.md`](docs/VERSIONING.md): v1 stability and deprecation
  contract.
- [`docs/MIGRATION.md`](docs/MIGRATION.md): moving from `internal/` imports.
- [`docs/SECURITY.md`](docs/SECURITY.md): security checklist and risk
  acceptances.
- [`docs/CLAIMS.md`](docs/CLAIMS.md): claims ledger contract.
- [`docs/DEMO.md`](docs/DEMO.md): deterministic terminal demo (`make demo`).
- [`FAILURE_TRADEOFFS.md`](FAILURE_TRADEOFFS.md): where Cambium is expected
  to lose, with measured results.
- [`docs/STATUS.md`](docs/STATUS.md): dated evidence log per roadmap row.
- [`milestones/`](milestones/): one card per roadmap row with front matter.
