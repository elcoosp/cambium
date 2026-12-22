# Cambium: Architecture

> Put a branching agent sandbox where its family already lives, unless that makes it slower.

## 1. Problem
A code agent forks its workspace into N candidates that build and test in parallel. Children share almost all parent state. A load-only scheduler spreads them and pays N transfers; a locality-only scheduler stacks them and pays CPU and memory contention. Cambium prices both.

Inspired by ForkTide (arXiv:2612.01191). Independent design, smaller scope.

## 2. Goals and non-goals
- Lineage-aware placement and eviction, joint placement of sibling batches.
- One policy core used unchanged by a deterministic simulator and a live daemon.
- Honest comparison against strong baselines.
- Non-goals: memory snapshotting, microVMs, page sharing, Kubernetes, multi-tenant security.

## 3. Components
```
 trace / load gen ──▶ sim (virtual clock) ──┐
                                            ├──▶ policy core (pure, no I/O)
 client ──gRPC──▶ cambiumd (controller) ────┘
                     │  leases, heartbeats
                     ▼
                  executor (per host): layer cache, overlayfs workspace, runs commands
```
The live mode runs in one Linux VM on the Mac (Lima). Each "host" is an executor with its own cache directory, cgroup CPU/memory limits and a throttled link for peer transfer. Results are labelled as emulated hosts.

## 4. Model
```go
type SandboxID uint64
type LayerID [32]byte // content hash

type Layer struct {
	ID    LayerID
	Bytes int64
}

type Sandbox struct {
	ID, Parent SandboxID
	Layers     []LayerID // base first; immutable after fork
	Demand     Resources
}

type Resources struct{ MilliCPU, MemBytes int64 }

type Host struct {
	ID        uint32
	Free      Resources
	Running   int
	Cached    map[LayerID]struct{}
	LinkBytes int64 // bytes per second
}

type Cluster struct {
	Hosts  []Host
	Layers map[LayerID]Layer
}

type Policy interface {
	// Place assigns a sibling batch. It is pure: same input, same output.
	Place(view *Cluster, batch []Sandbox, out []Assignment) []Assignment
}

type Assignment struct {
	Sandbox SandboxID
	Host    uint32
	Reason  Reason // cost breakdown, for explainability
}

type Reason struct{ TransferNs, ContentionNs, EvictionNs int64 }
```

## 5. Placement
```
for each sandbox in batch (largest missing state first, ties by ID):
    for each host that fits:
        transfer   = bytes(layers missing on host) / link
        contention = slowdown[stage](running + already assigned here) * expected_runtime
        eviction   = refetch cost of what must be evicted
        cost       = transfer + contention + eviction
    assign to min cost (ties by host ID)
    update the tentative view: its layers are now "in flight" on that host
```
- A layer already in flight to a host is paid once, and is available only when the transfer ends.
- `slowdown` is a table **measured** on the executor per stage type (compile, test, git), never guessed.
- Phase 2: local search (move and swap) under a fixed time budget, kept only if it beats greedy in benchmarks.
- Admission: if no host fits, queue with a deadline. Memory is never overcommitted.

## 6. Eviction
`value(layer) = live_descendants * refetch_time / bytes`, where `refetch_time = fetch_latency + bytes / bandwidth` (the fixed latency term makes small shared layers worth keeping). Evict lowest value first. Pinned: layers of running sandboxes and in-flight transfers. Compare with LRU and ancestor-aware LRU.

## 7. Control plane and failures
| Failure | Behaviour |
|---|---|
| Executor freezes or dies | Lease expires; sandboxes re-placed; old epoch is fenced, its results rejected |
| Stale cache view | The view is advisory; the executor verifies digests and fetches what is missing |
| Controller restarts | State rebuilt from executor reports; placements are idempotent by request ID |
| Transfer source dies | Retry from another holder, then from the origin store |
| Disk full | Evict unpinned, else reject placement with a typed error |

A partitioned executor cannot be killed remotely: it stops its own sandboxes when its lease expires (monotonic clock).

## 8. Invariants (property-tested)
1. Committed resources never exceed host capacity.
2. A running sandbox has all its layers present and pinned.
3. A sandbox has at most one accepted result, from the current epoch.
4. Same seed and trace give a byte-identical event log.

## 9. Performance design
- Intern `LayerID` to dense `uint32`; host caches are bitsets, so missing bytes is a word-wise AND-NOT.
- Policy reuses scratch buffers: zero allocations per decision after warm-up.
- Single goroutine owns cluster state; updates arrive on a bounded channel.
- Targets (to measure): p99 decision < 1 ms for a 32-sibling batch on 100 hosts; simulator > 1M events/s.

The `map` types above are the readable model; the hot path uses the interned form behind the same `Policy` contract.

## 10. Evaluation
Baselines: random, least-loaded, round-robin, pure locality, ancestor-aware LRU with greedy locality. Include a lower bound (infinite bandwidth, no contention) to show remaining headroom.
Sweeps: fan-out 2-64, private growth per stage, link speed, cache size, contention strength.
Report p50/p95/p99 time-to-start, makespan, bytes moved, cache hit ratio, with confidence intervals over 30 seeds. **Publish the region where Cambium loses.**
Sim-to-real: replay one trace in both modes and report the error.

## 11. Layout
```
cmd/{cambiumd,cambium-exec,cambium-sim}
internal/{model,policy,evict,sim,trace,controller,executor,layerstore}
api/ (protobuf)   bench/   docs/adr/
```
