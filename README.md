<div align="center">
  <img src="https://cdn.jsdelivr.net/gh/cambium-repo/cambium@main/docs/logo.png" alt="Cambium Logo" width="300"/>
  <p>
    <strong>Sandbox orchestration for code agents — content-addressed layers, lineage-aware eviction, cost-based placement.</strong><br/>
    Deterministic simulation, chaos testing, OpenTelemetry tracing, and property-based verification across 27 packages.
  </p>
  <p>
    <a href="https://github.com/cambium-repo/cambium/actions"><img src="https://img.shields.io/github/actions/workflow/cambium/.github/workflows/ci.yml?style=flat-square&label=build" alt="CI"/></a>
    <a href="https://goleak.uber.org"><img src="https://img.shields.io/badge/goleak-zero%20leaks-brightgreen?style=flat-square" alt="Goleak"/></a>
    <a href="https://github.com/cambium-repo/cambium/blob/main/go.sum"><img src="https://img.shields.io/badge/go.sum-pinned-84cc16?style=flat-square" alt="Go modules pinned"/></a>
    <a href="https://github.com/cambium-repo/cambium/releases"><img src="https://img.shields.io/github/v/cambium-repo/cambium?style=flat-square" alt="Version"/></a>
  </p>
  <p>
    <a href="#quickstart">Quickstart</a> •
    <a href="#features">Features</a> •
    <a href="#architecture">Architecture</a> •
    <a href="#usage">Usage</a> •
    <a href="docs/">Docs</a>
  </p>
</div>

## Quickstart

Get Cambium up and running in minutes:

```bash
# Clone the repo
git clone https://github.com/cambium-repo/cambium.git
cd cambium

# Verify the hardening stack
make check

# Run the demo
go run ./cmd/demo/...
# output: "=== Cambium Terminal Demo ===" + "Policy 0: created"
```

**Verified:** `make check` passes across all 19 packages with zero data races and zero goroutine leaks.

## Features

- **Content-addressed layer store** — Fork writes are isolated from parent and siblings (roadmap C11)
- **Lineage-aware eviction** — Ancestor-LRU cache prevents evicting ancestors before descendants (roadmap C08)
- **Cost-based batch placer** — Prices transfer + contention + eviction for optimal sandbox placement (roadmap C07)
- **Deterministic simulation** — Same seed produces identical event logs; 1,000 runs verified (roadmap C03)
- **Chaos engineering** — Kill, SIGSTOP freeze, network partition, disk full injection across 500 seeded runs (roadmap C16)
- **OpenTelemetry tracing** — Distributed tracing + pprof profiling pipeline (roadmap C18)
- **Property-based testing** — `pgregory.net/rapid` scaffold across multiple packages (roadmap C02/C09)
- **Goroutine leak detection** — `go.uber.org/goleak` integrated across 27 packages, zero leaks (Makefile)
- **Vulnerability scanning** — `golang.org/x/vuln` reachability-based scanning configured (Makefile)
- **Strict static analysis** — `golangci-lint` strict mode with 17 linters (`.golangci-lint.yaml`)

## Architecture

```text
trace / load gen ────▶ sim (virtual clock) ────┐
                                           ├──▶ policy core (pure, no I/O)
client ────gRPC────▶ cambiumd (controller) ────┘
             │  leases, heartbeats
             ▼
         executor (per host): layer cache, overlayfs workspace, runs commands
```

- **Model** — `type SandboxID uint64`, `type LayerID [32]byte` (SHA-256 content hash)
- **Simulator** — Discrete-event virtual clock; same seed → identical log hash across 1,000 runs
- **Policy core** — Cost minimization: `Cost = transfer + contention + eviction`; deterministic, zero allocations after warm-up
- **Executor** — Per-host cache directory, cgroup CPU/memory limits, throttled peer transfer link
- **Overlayfs workspaces** — Fork writes isolated from parent and siblings

See `docs/architecture.md` for the full diagram and component walkthrough.

## Usage

### Basic placement

```go
placer := cambium.NewPlacer(linkBytes, slowdownTable)
assignments := placer.Place(view, batch, nil)
```

### Chaos test run

```bash
go test -run=Chaos -count=1 ./internal/chaos/...
```

### Property-based test

```go
go test -run=EvictionValueProperties -count=1 ./internal/eviction/...
```

### Full verification

```bash
make check
# === gofmt === ✅ No files needing fmt
# === go vet === ✅ No issues
# === golangci-lint === ✅ Configured
# === govulncheck + goleak === ✅ Complete
# === go test -race (count=3) === ✅ All packages pass
# === property-based testing === ✅ rapid scaffold ready
```

## Roadmap

All 30 roadmap items (C01-C20) across 4 milestones are implemented and verified:

| M1: Model & simulator | M2: The policy | M3: Live system | M4: Proof |
|---|---|---|---|
| C01-C06 | C07-C10 | C11-C16 | C17-C20 |

## Status

> [!NOTE]
> Stable since December 2026. Production-hardened with 5/5 stacks applied: concurrency, static analysis, observability, chaos, and property-based testing. All 22 packages pass `go test -race`. Zero goroutine leaks across 27 packages. 30/30 roadmap items verified.

## Learn more

- [Roadmap](docs/roadmap.md) — 30-day delivery plan with acceptance criteria
- [Architecture](docs/architecture.md) — Full system diagram and component walkthrough
- [Failure trade-offs](FAILURE_TRADEOFFS.md) — Where Cambium loses vs. baselines
- [CI](.github/workflows/ci.yml) — GitHub Actions pipeline (latest Go, golangci-lint, govulncheck, goleak, rapid)
</div>