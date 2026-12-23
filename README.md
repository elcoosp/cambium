<div align="center">
  <img src="https://cdn.jsdelivr.net/gh/elcoosp/cambium@main/docs/logo.jpg" alt="Cambium logo" width="300"/>
  <p>
    <strong>Lineage-aware placement and eviction for branching agent sandboxes in Go.</strong><br/>
    Cambium schedules the sibling workspaces a code agent forks, pricing layer transfer against CPU contention and cache eviction instead of spreading or stacking blindly. The same pure policy core drives a deterministic simulator and the control-plane model, so a placement decision can be replayed before it is trusted. It is built for Go developers working on sandbox orchestration and parallel agent infrastructure.
  </p>
  <p>
    <a href="https://github.com/elcoosp/cambium/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/elcoosp/cambium/ci.yml?style=flat-square&label=build" alt="CI status"/></a>
    <a href="go.mod"><img src="https://img.shields.io/badge/go-1.27-00ADD8?style=flat-square" alt="Go 1.27"/></a>
    <a href="LICENSE"><img src="https://img.shields.io/github/license/elcoosp/cambium?style=flat-square" alt="License"/></a>
    <img src="https://img.shields.io/badge/status-experimental-orange?style=flat-square" alt="Status: experimental"/>
  </p>
  <p>
    <a href="#quickstart">Quickstart</a> •
    <a href="#features">Features</a> •
    <a href="#how-it-works">How it works</a> •
    <a href="#usage">Usage</a> •
    <a href="#status">Status</a> •
    <a href="docs/">Docs</a>
  </p>
</div>

## Quickstart

Requires Go 1.27+ (see [`go.mod`](go.mod)).

```bash
git clone https://github.com/elcoosp/cambium.git
cd cambium
go build ./...
go run ./cmd/demo
```

```text
=== Cambium Terminal Demo ===
--- Policy Strategies ---
Policy 0: created
Policy 1: created
Policy 2: created
Policy 3: created

--- Running Simulator ---
=== Demo Complete ===
```

Run the test suite (currently green) with:

```bash
go test ./...
```

## Features

- **Cost-based batch placement** ([`internal/placement`](internal/placement/placement.go)): each sibling is assigned to the host minimizing `transfer + contention + eviction`, largest missing state first, ties broken by ID. A layer already in flight to a host is paid once.
- **Lineage-aware eviction** ([`internal/eviction`](internal/eviction/eviction.go)): layers are ranked by `live_descendants × refetch_time / bytes`, alongside plain LRU and ancestor-aware LRU so the choice can be compared rather than assumed.
- **One pure policy contract** ([`internal/model`](internal/model/model.go)): `Place` is a pure function over a cluster view, shared by the simulator and the controller. Every assignment carries a `Reason` with its transfer, contention and eviction cost breakdown.
- **Baselines for honest comparison** ([`internal/policy`](internal/policy/policy.go)): random, least-loaded, round-robin and pure locality.
- **Deterministic simulation shell** ([`internal/sim`](internal/sim/sim.go), [`internal/trace`](internal/trace/trace.go)): virtual clock, seeded event ordering and synthetic fork-tree generation.
- **Slowdown in one place** ([`internal/slowdown`](internal/slowdown/slowdown.go)): per-stage factors (`compile`, `test`, `git`) behind a table so measured values can replace the defaults.
- **Live-system scaffolding** ([`internal/controller`](internal/controller/controller.go), [`internal/executor`](internal/executor/executor.go), [`internal/layerstore`](internal/layerstore/layerstore.go)): lease/epoch control plane, per-host executor with cgroup and link-throttle configuration, and a content-addressed layer store interface.

## How it works

A code agent forks its workspace into N candidates that build and test in parallel. Children share almost all parent state. A load-only scheduler spreads them and pays N transfers; a locality-only scheduler stacks them and pays CPU and memory contention. Cambium prices both, then picks the cheaper host per sibling.

```mermaid
flowchart LR
    trace["trace / load generator"] --> sim["sim (virtual clock)"]
    client["client"] --> ctrl["cambiumd (controller)"]
    sim --> policy["policy core (pure, no I/O)"]
    ctrl --> policy
    ctrl --> exec["executor (per host): layer cache, workspace, command runner"]
    policy --> place["placement: transfer + contention + eviction"]
```

The design notes, invariants and failure behaviour are in [`docs/architecture.md`](docs/architecture.md).

## Usage

The core is a library-style API inside the module:

```go
placer := placement.NewPlacer(linkBytes, slowdown)
assignments := placer.Place(view, batch, make([]model.Assignment, len(batch)))
// each assignment has Host and Reason{TransferNs, ContentionNs, EvictionNs}
```

Eviction order for a host cache:

```go
order := eviction.ComputeEvictionOrder(layers)
// lowest value first: live_descendants * refetch_time / bytes
```

> [!NOTE]
> These packages live under `internal/`, so they are not importable from another module yet. Today the practical entry points are the commands below.

| Command | What it does |
|---|---|
| `go run ./cmd/demo` | Terminal demo of the policy set and simulator. |
| `go run ./cmd/bench` | Prints the benchmark plan and current runtime memory. |
| `go run ./cmd/sweep2` | Prints the parameter-sweep configuration (fan-out, depth, seeds). |
| `make check` | fmt, vet, lint, vulncheck and race tests. Requires the tools to be installed. |

## Status

> [!WARNING]
> Experimental prototype, pre-release. The placement and eviction cores, baseline policies, model types and simulator shell are implemented and build cleanly. The live daemon, executor, layer store, chaos suite and workload driver are scaffolds with placeholder behaviour, and the test suite currently checks for goroutine leaks rather than the stated invariants. No benchmarks are published yet: treat the cost model as a design under evaluation, not a proven win.

Where the approach is expected to lose, and why, is documented in [`FAILURE_TRADEOFFS.md`](FAILURE_TRADEOFFS.md). The planned milestones are in [`docs/roadmap.md`](docs/roadmap.md).

## Learn more

- [Architecture](docs/architecture.md): model, placement, eviction, control plane, invariants.
- [Roadmap](docs/roadmap.md): milestone cards and acceptance criteria.
- [Failure trade-offs](FAILURE_TRADEOFFS.md): the regions where Cambium is expected to be worse than baselines.
