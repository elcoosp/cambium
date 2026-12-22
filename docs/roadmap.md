# Cambium: Roadmap (30 days)

Each card: **ID, deliverable, depends on, acceptance**.

## M1: Model and simulator (Days 1-7)
| ID | Deliverable | Deps | Acceptance |
|---|---|---|---|
| C01 | Repo, `make check`, CI | - | CI green on empty packages |
| C02 | Model, interning, bitsets | C01 | Property test vs map reference |
| C03 | Discrete-event simulator, virtual clock | C02 | Same seed gives identical log hash, 1,000 runs |
| C04 | Trace format + synthetic fork-tree generator | C02 | Fuzzed parser; fan-out distribution test |
| C05 | Random, least-loaded, round-robin, locality policies | C03 | Invariants 1-2 hold under fuzzing |
| C06 | Metrics and plots | C03 | One command regenerates all figures |

## M2: The policy (Days 8-14)
| ID | Deliverable | Deps | Acceptance |
|---|---|---|---|
| C07 | Cost-based batch placement (**human-written**) | C05 | Hand-computed golden scenarios |
| C08 | Lineage eviction, LRU, ancestor-LRU | C05 | Pinned layers never evicted |
| C09 | Parameter sweeps, 30 seeds | C07, C08 | Report with CIs and losing cases |
| C10 | Allocation and latency benchmarks | C07 | 0 allocs after warm-up; p99 recorded |

**Gate (Day 14):** if Cambium does not beat pure locality and least-loaded in any realistic region, analyze why and publish that. Do not tune the workload to win.

## M3: Live system (Days 15-24)
| ID | Deliverable | Deps | Acceptance |
|---|---|---|---|
| C11 | Content-addressed layer store + overlayfs workspaces | C02 | Fork writes are isolated from parent and siblings |
| C12 | Executor with cgroups, peer transfer, throttling | C11 | Corrupt chunk is rejected |
| C13 | Controller, gRPC, leases, epochs | C12 | Stale-epoch result rejected |
| C14 | Real workload: fork a Go repo, apply patches, `go test` | C13 | 32 branches complete |
| C15 | Measured slowdown tables fed back to the policy | C14 | Calibration script reproducible |
| C16 | Chaos: kill, freeze (SIGSTOP), partition, disk full | C13 | Invariants hold in 500 seeded runs |

## M4: Proof (Days 25-30)
| ID | Deliverable | Acceptance |
|---|---|---|
| C17 | Sim-to-real error report | Published with method |
| C18 | pprof + PGO pass | benchstat before/after |
| C19 | Terminal demo: fork tree with live placement and `explain <sandbox>` | 3-minute recording |
| C20 | README, figures, failure-trade-offs document | Fresh clone reproduces results |

## Definition of Done
- [ ] Figure: cache hits and cold-start p99 vs every baseline
- [ ] One section "where this loses"
- [ ] Chaos suite green, reproducible by seed
- [ ] You can draw the decision path and each failure path from memory

## If late, cut
Local search, peer transfer (origin only), live demo UI. Never cut baselines, determinism or chaos.
