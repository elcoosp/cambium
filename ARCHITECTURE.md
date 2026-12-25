# Cambium architecture for integrators

This document describes what you can import, what it guarantees, and how the
optional live daemon runs. If you are changing Cambium internals, read
[`docs/architecture.md`](docs/architecture.md) (design notes) and the
[ADRs](docs/adr/README.md); this file is the contract you program against.

## What Cambium is

A code agent forks a workspace into a batch of sibling sandboxes that build
and test in parallel. Siblings share almost all layers, so spreading them
forces repeated transfers; stacking them causes CPU and cache contention.
Cambium prices both and chooses, per sandbox, the host with the lowest
`transfer + contention + eviction` cost in nanoseconds.

The decision core is pure Go with no I/O and no dependencies outside the
standard library. A simulator and a gRPC daemon use the same core.

## Integration surface

Module: `github.com/elcoosp/cambium` (Go 1.27.5).

| Package | Import path | What it gives you | Stability |
|---|---|---|---|
| `model` | `github.com/elcoosp/cambium/pkg/cambium/v1/model` | `Sandbox`, `Layer`, `Host`, `Cluster`, `Assignment`, `Reason`, `Policy`, invariant checkers I1/I2/I3 | v1 |
| `placement` | `github.com/elcoosp/cambium/pkg/cambium/v1/placement` | `Placer.Place`, `Placer.Explain`, `BytesToNs`, cost breakdown types | v1 |
| `eviction` | `github.com/elcoosp/cambium/pkg/cambium/v1/eviction` | `LRUCache`, `AncestorLRUCache`, `EvictValue`, `ComputeEvictionOrder` | v1 |
| `trace` | `github.com/elcoosp/cambium/pkg/cambium/v1/trace` | Trace v1 schema types, `Parse`, `Encode`, `Validate`, `Generate` | v1 |

These four packages import nothing under `internal/`. Everything else —
controller, executor, layer store, admission queue, transfer, workspace,
simulator, metrics, chaos harness, calibration, CLI commands and the gRPC
protobuf — is an implementation detail without a compatibility promise (see
[`docs/VERSIONING.md`](docs/VERSIONING.md)).

A worked scheduler wrapper lives in
[`examples/k8s-scheduler-plugin`](examples/k8s-scheduler-plugin/README.md):
`Filter` uses `UnassignedHost` as its feasibility gate, `Score` reads the
`Explain` cost breakdown, and `Schedule` places a whole batch in one call.

## Data flow

```
trace v1 JSON ──trace.Parse──▶ trace.Trace
                                  │  build view + sibling batch
                                  ▼
                   model.Cluster (hosts, capacities, caches, layers)
                   []model.Sandbox (batch, demand, layer lists)
                                  │
                                  ▼
             placement.Placer.Place(view, batch, out)  ──▶ []model.Assignment
                                  │                       Host + Reason
                                  └─ Explain(view, batch, id) ─▶ Decision
                                                                 (chosen host,
                                                                  cost breakdown,
                                                                  why each host lost)
```

A typical integrator loop:

1. Build a `model.Cluster` from your scheduler's node state: per host `ID`,
   `Free`, `Running`, `Cached` layer set, `CacheBytes`, and a `Layers` catalog
   with byte sizes for every layer ID.
2. Convert the pending siblings into `[]model.Sandbox` with their full layer
   list (base first) and `Demand`.
3. Call `placer.Place(view, batch, out)` once for the batch. One call lets
   sandboxes share in-flight transfers and the demand committed by earlier
   sandboxes in the same batch.
4. Read `Assignment.Host` and `Assignment.Reason`. `model.UnassignedHost`
   means the sandbox was not admitted (see below).
5. For one sandbox, call `placer.Explain(view, batch, sandboxID)` to get the
   same decision plus one `CandidateDecision` per host with the outcome
   (`chosen`, `does-not-fit`, `higher-cost`, `tie-break-host-id`).

The `trace` package is the standard input format for simulations and the
`cambium-explain` CLI; an integrator that already has its own workload model
can construct `model` values directly and skip traces.

## Cost model and units

Every cost is an `int64` count of nanoseconds. There are no floating-point
costs in placement.

| Component | Formula | Notes |
|---|---|---|
| `TransferNs` | `BytesToNs(missing unique layer bytes, link)` | Layers already cached **or already in flight** on a host in this batch count as present. |
| `ContentionNs` | `slowdown[placement.StageCompile] * co-resident count` | Co-resident count is `Host.Running` plus sandboxes already assigned to that host earlier in the batch. Only the `StageCompile` key of the slowdown map is read today; `StageTest` and `StageGit` are reserved names. |
| `EvictionNs` | `BytesToNs(bytes that must be evicted to fit, link)` | Driven by `Host.CacheBytes`. If the pending layer bytes plus resident bytes exceed capacity, the excess resident bytes are priced as re-fetch time. A zero `CacheBytes` disables cache accounting and eviction pricing. |

`placement.BytesToNs(bytes, linkBytesPerSec)` returns `0` for non-positive
inputs and saturates at `math.MaxInt64` instead of overflowing
(`bits.Mul64`/`bits.Div64`). `Reason.Total()` is the plain sum of the three
components. A non-positive link passed to `NewPlacer` is clamped to 1 byte/s
inside `Place`, so costs saturate rather than divide by zero.

Ordering and tie-breaks are part of the contract:

- Sandboxes are processed by **total unique layer bytes descending**, then
  sandbox ID ascending. Large unique state is placed while hosts are least
  loaded.
- Hosts are considered in `view.Hosts` order; equal total cost is broken by
  **host ID ascending**.
- A layer is cached on a host when it is in `Host.Cached` or was assigned to
  that host earlier in the same batch.

The link speed comes from `NewPlacer(linkBytes, slowdown)`, not from
`Host.LinkBytes`; the model field is carried for callers and the simulator but
is not read by `Place` today. `Host.Pinned` is likewise not read by placement;
pins matter to eviction caches.

### Admissibility

A host fits a sandbox when `Free.MilliCPU >= Demand.MilliCPU` and
`Free.MemBytes >= Demand.MemBytes` and both free values are non-negative.
`Place` updates its working copy of each host's free resources and running
count as it assigns, so a batch never overcommits a host.

When at least one host is present, an unadmitted sandbox gets
`Host: model.UnassignedHost` (`^uint32(0)`) and a zero `Reason`. `Place` never
returns an error and never queues: waiting, deadlines and overflow belong to
the caller (or to the optional internal admission queue). If `view.Hosts` is
empty or the batch is empty, `Place` is a no-op and returns `out` unchanged.
`Explain` on an unadmitted sandbox returns `ChosenHost == UnassignedHost`; an
ID not in the batch returns `ErrSandboxNotFound` (wrapped, match with
`errors.Is`).

### Eviction helpers

`eviction.LRUCache` is a byte-capacity least-recently-used cache with counted
pins: `Add` evicts unpinned LRU layers until the new layer fits and leaves the
cache unchanged if pinned layers block it; `Remove` refuses pinned layers;
`Keys` returns layers least- to most-recently-used. `AncestorLRUCache` pins
the ancestors of each resident descendant and releases those pins when the
last descendant is removed. `ComputeEvictionOrder` sorts `LayerValue`s by
`live_descendants * refetch_ns / bytes` ascending (lowest value evicted
first), ties by `LayerID` ascending; zero-byte layers score `+Inf` so they are
never evicted first.

## Invariants a caller can rely on

1. **No input mutation.** `Place` and `Explain` do not modify `view`, `batch`
   or any host/sandbox value. Values may be shared read-only across goroutines
   as long as each goroutine has its own `Placer`.
2. **Determinism.** Identical inputs produce identical assignments, reasons,
   candidate order (`Explain` sorts candidates by host ID) and
   `Decision.String()` output, independent of Go map iteration order and prior
   calls.
3. **Capacity.** Committed demand never exceeds a host's `Free` resources
   within a `Place` call; `model.ValidateInvariant1` checks the same rule for
   committed running sandboxes across the cluster.
4. **Residency (I2).** `model.ValidateInvariant2` checks that a running
   sandbox's layers are resident and pinned on its host.
5. **Result fencing (I3).** `model.ValidateInvariant3` checks that a sandbox
   has at most one accepted result and that it came from the current epoch.
6. **Deterministic eviction.** `ComputeEvictionOrder` is total-ordered by
   value then `LayerID`; cache `Keys` and `Len`/`Used` reflect only resident
   layers.
7. **Trace validity.** `trace.Parse` either returns a validated `*Trace` or an
   error; unknown fields, trailing JSON, bad digests, duplicate IDs, negative
   demand and forward parent references are rejected. `trace.Encode` is
   canonical and round-trips.
8. **No panics on malformed input.** Library functions return errors, false or
   `UnassignedHost` as documented rather than panicking.
9. **Error comparison.** Branch with `errors.Is`/`errors.As` on sentinels and
   `*trace.ValidationError`; messages are informative but not a stable API.
10. **Concurrency.** `Placer`, `LRUCache`, `AncestorLRUCache` and
    `model.InternTable` are not safe for concurrent use. Create one per
    goroutine or guard with a mutex.

The zero-allocation guarantee of `Placer.Place` after warm-up is enforced by
`testing.AllocsPerRun` in the package tests. Trace parsing, explain output and
the admission/eviction helpers are covered by fuzz and property tests; golden
placement, explain and trace files are committed under the packages.

## Public versus internal

| Area | Location | Contract |
|---|---|---|
| Policy core | `pkg/cambium/v1/{model,placement,eviction,trace}` | Stable v1 API, godoc + runnable examples, no `internal/` imports |
| Control plane | `internal/controller`, `api/cambium/v1` | Implementation detail; gRPC service with leases, epochs, idempotent placement |
| Execution | `internal/executor`, `internal/workspace`, `internal/layerstore`, `internal/transfer`, `internal/admission` | Implementation detail |
| Simulation and evaluation | `internal/sim`, `internal/policy`, `internal/eviction`, `internal/metrics`, `internal/calibrate`, `internal/simtoreal`, `internal/eval`, `internal/chaos`, `internal/workload` | Implementation detail |
| Commands | `cmd/cambiumd`, `cmd/cambium-explain`, `cmd/cambium-sim`, `cmd/demo` | Operator tools; flags may change |
| Examples | `examples/k8s-scheduler-plugin` | Runnable consumer of the public API |

## Live system lifecycle

The live system is optional and built on the same policy core. It consists of
a controller daemon (`cambiumd`), per-host executors, a content-addressed
layer store, workspaces and a throttled peer transfer path.

### Controller (`cambiumd`)

- **Transport.** Only authenticated serving is exposed: mutual TLS on TCP
  (`-listen` plus `-cert`, `-key`, `-client-ca`; TLS 1.3 minimum, client
  certificates required and verified) or a Unix socket on Linux (`-unix`
  with same-UID `SO_PEERCRED`, `-uid` to select the allowed user, socket mode
  0600). gRPC messages are capped at 8 MiB. There is no per-caller
  authorization: all authenticated callers are one trusted control plane.
- **Placement.** `Place` takes a request ID and a serialized cluster view,
  runs `placement.Placer`, and caches the response per request ID. Retries
  return the cached assignment. The idempotency table is bounded
  (`MaxPlacementRecords`, default 1024, FIFO eviction).
- **Leases.** `GrantLease` gives a sandbox to an executor with an epoch and a
  TTL (`-lease-duration`, default 30 s). Renewing with the same executor
  extends the TTL without changing the epoch. Replacing a lease held by a
  different executor, or granting after expiry, advances the global epoch.
  `RenewLease` fails with `ErrLeaseExpired` once the lease is gone.
- **Epochs.** `SubmitResult` accepts a result only if the sandbox has an
  active lease held by that executor, its epoch matches the lease and the
  current epoch, and no result was accepted before. Anything else returns
  `ErrStaleEpoch` or `ErrAlreadyAccepted`. Expiry of any lease advances the
  epoch, fencing results from expired leases. `StartEpoch` clears leases and
  reported running state and advances the epoch.
- **Restart rebuild.** `ReportState` lets an executor report its live
  sandboxes after a controller restart. A newer reported epoch advances the
  controller epoch; unexpired sandboxes restore their leases and running
  state; zero IDs and negative demand are rejected.

### Executor

- Runs an argv slice directly (`exec.CommandContext` / `syscall.Exec`), never
  through a shell. Environment is a whitelist (`EnvWhitelist`), secrets not on
  the list are never passed or logged.
- Per-sandbox work directory under `CacheDir`; output capture is bounded
  (`MaxOutputBytes`, default 4 MiB, with a `Truncated` flag).
- Limits: `RLIMIT_CORE=0`, `MaxOpenFiles` (default 256), `MaxFileBytes`
  (default 256 MiB) on Unix; cgroup v2 `cpu.max`/`memory.max` on Linux when
  configured. On non-Linux hosts cgroup limits are configuration only and
  `LimitsSupported()` reports false.
- Cancellation kills the whole process group. `RunWithLease` stops the
  command when the lease TTL expires against an injected clock, so a
  partitioned executor does not keep running orphaned work forever.

### Layer store and workspaces

- `layerstore.Store` is a content-addressed store rooted at `Root` with an
  optional byte `QuotaBytes`. Digests are validated as 64 lowercase hex
  characters and map to paths under the root; every write re-hashes the
  content before an atomic temp + fsync + rename, and every read re-hashes and
  returns `ErrCorrupt` on mismatch. Pinned layers cannot be removed
  (`ErrPinned`); writes beyond quota fail with `ErrQuotaExceeded` before bytes
  are written. Temp files are dot-prefixed and never listed as layers.
- `workspace.Manager` creates a new work directory per sandbox and forks
  siblings. On Linux it uses overlayfs when available; otherwise it copies
  the parent, with `ErrOverlayUnavailable` available for callers that need to
  know.

### Peer transfer and admission

- `transfer.Fetcher` fetches a layer from the listed holders first and falls
  back to the origin store; a token bucket (`transfer.NewBucket`) throttles
  the link. Every byte is checksummed before the layer is accepted
  (`ErrChecksumMismatch`), streams are capped by `MaxBytes` (default 1 GiB,
  `ErrLayerTooLarge`), and a dead source falls through to the next holder
  (`ErrNoSource` if none succeed).
- `admission.Queue` is a bounded earliest-deadline-first queue with an
  injected clock: `Submit` rejects at capacity (`StateRejected`) and keeps
  existing entries, `Admit` expires overdue entries (`StateExpired`) and
  places the rest one at a time against a working copy of the view so it
  never overcommits.

## Failure modes

| Failure | Behaviour |
|---|---|
| Executor dies or freezes | Lease expires; the controller advances the epoch; results from the old epoch are rejected (`ErrStaleEpoch`). The executor self-stops running commands when its lease expires. |
| Stale cache view | The view is advisory. The layer store verifies SHA-256 on every read/write; the executor fetches anything missing. |
| Controller restarts | State is rebuilt from executor `ReportState` reports; placements are idempotent by request ID. |
| Transfer source dies | Retry the next holder, then the origin; fail with `ErrNoSource`. |
| Disk full / quota | `layerstore` returns `ErrQuotaExceeded`; evict unpinned layers or reject the placement. |
| Corrupt layer | `layerstore` returns `ErrCorrupt` after re-hashing; transfer rejects a bad stream with `ErrChecksumMismatch`. |
| No host fits | `Place` returns `UnassignedHost`; the caller decides whether to queue, retry or fail. |
| Invalid trace or request | `trace` returns `*ValidationError` or `ErrTrailingData`; gRPC returns `InvalidArgument` for negative resources, malformed layer IDs or an empty request ID. |
| Stale or duplicate result | `ErrStaleEpoch` / `ErrAlreadyAccepted`. |
| Misconfigured controller | `controller.New` rejects negative lease duration or negative placement record bound; `cambiumd` requires exactly one of `-listen` or `-unix`, and `-listen` requires all three TLS files. |

## Configuration knobs

Public API:

| Knob | Meaning |
|---|---|
| `placement.NewPlacer(linkBytes, slowdown)` | Link speed in bytes/s and a stage-to-ns-per-co-resident-sandbox table (`placement.StageCompile` is read). |
| `model.Host.Free`, `Running` | Admission capacity and current contention count. |
| `model.Host.Cached`, `CacheBytes` | Resident layers and cache capacity priced for eviction. |
| `model.Cluster.Layers` | Layer byte sizes; missing entries price as zero bytes. |
| `eviction.NewLRUCache(cap)` / `NewAncestorLRUCache(cap)` | Cache capacity in bytes (negative clamps to zero). |
| `trace.Config` / `trace.DefaultConfig` | Seed, fan-out, depth, base/private layer sizing, demand, creation spacing. |

Daemon and implementation:

| Knob | Meaning |
|---|---|
| `cambiumd -listen/-cert/-key/-client-ca` | Mutual TLS endpoint (TLS 1.3, verified client certificates). |
| `cambiumd -unix/-uid` | Linux Unix socket with same-UID peer credentials. |
| `cambiumd -lease-duration` | Default lease TTL (30 s). |
| `controller.Options` | Controller ID, lease duration, placer, injected clock, idempotency bound. |
| `executor.Config` | Executor ID, cgroup CPU/memory limits, cache directory, env whitelist, output/file limits, cgroup root. |
| `layerstore.Config` | Store root and byte quota. |
| `admission.NewQueue` | Capacity, submission TTL, injected clock, placer. |
| `transfer.Fetcher` | Bucket, chunk size, maximum layer bytes. |

## Production posture and boundaries

What is ready to integrate:

- The v1 policy packages are self-contained, deterministic, fuzzed and
  example-tested, with a documented semantic-version contract and ADRs for
  the decisions that shape the API.
- The live control plane authenticates every connection (mTLS or same-UID
  Unix socket), fences results by epoch, bounds idempotency state, message
  sizes and output capture, and verifies every stored layer by digest.
- Every performance number shown in the README resolves to a ledger row and
  raw output under `bench/` (`go run ./tools/claims`).

Boundaries to account for:

- The executor runs trusted workload binaries with path/argument control,
  environment whitelisting, resource limits and process-group kill; it does
  not provide namespaces or seccomp. Untrusted multi-tenant code needs a
  container runtime in front.
- There is no per-caller authorization in the controller; the transport is
  the trust boundary.
- Linux-only features (cgroup v2 limits, overlayfs workspaces, UDS peer
  credentials, tc netem chaos) are build-tagged with documented non-Linux
  fallbacks.
- Cambium does not snapshot memory, share pages, manage Kubernetes itself or
  replace a cluster scheduler; it prices placement and eviction decisions for
  you.

## Further reading

- [`README.md`](README.md) — quickstart and production posture.
- [`docs/API.md`](docs/API.md) — generated API reference (`make apidocs`).
- [`docs/VERSIONING.md`](docs/VERSIONING.md) — v1 stability contract.
- [`docs/MIGRATION.md`](docs/MIGRATION.md) — mapping from the old `internal/`
  paths.
- [`docs/SECURITY.md`](docs/SECURITY.md) — security checklist and risk
  acceptances.
- [`docs/CLAIMS.md`](docs/CLAIMS.md) — how performance claims are validated.
- [`docs/adr/`](docs/adr/README.md) — architecture decision records.
- [`examples/k8s-scheduler-plugin`](examples/k8s-scheduler-plugin/README.md) —
  runnable scheduler-plugin wrapper.
- [`docs/DEMO.md`](docs/DEMO.md) — deterministic terminal demo.
