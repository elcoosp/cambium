# Failure Trade-offs

> **Status: hypotheses, not results.** No sweep has been run yet (the sweep runner lands in CB-P1-04). Everything below is a prediction to be tested and replaced with measured losing regions; nothing here is evidence that Cambium wins anywhere.

## Predicted regions where Cambium may lose

### 1. High contention regions

When many sandboxes compete for the same hosts, a greedy cost minimizer that prices contention can spread work more than a simple least-loaded policy, paying extra transfers. The contention term is `slowdown_factor × co-resident sandboxes` (nanoseconds), evaluated against transfer and eviction costs.

**Prediction**: if the slowdown factor is overestimated, Cambium will over-spread relative to least-loaded. To be measured by sweeping slowdown values.

### 2. Small cache, high fan-out

With a tiny host cache, most layers must be fetched regardless of host choice, while stacking siblings pays contention. The eviction term prices the bytes that must be evicted to fit a new layer into `Host.CacheBytes`.

**Prediction**: the advantage of locality-aware placement shrinks as `CacheBytes` falls relative to sibling working-set size. To be measured by sweeping cache size.

### 3. Cold start

With no cached layers anywhere, every host pays the full transfer, so the placement policy has little to choose between hosts beyond contention. This is inherent to content-addressed state.

### 4. Admission and backpressure

A host with insufficient free CPU/RAM is never selected; the sandbox is returned as `model.UnassignedHost`. Under tight capacity, the policy has no queueing decision yet (admission queue with deadlines is CB-P2-04), so a greedy pass can leave a sandbox unassigned while a different first-fit ordering would have admitted it.

## Predicted advantages (also untested)

- **Lineage-aware eviction**: keeping ancestors pinned while a live descendant needs them should reduce refetch cost compared with plain LRU; the ancestor-LRU implementation exists and is property-tested for I5, but the slowdown/cache benefit is unmeasured.
- **Determinism**: placement is pure and deterministic; the simulator determinism gate (I4) is not yet implemented.

## How this document changes

This file is regenerated from measured sweeps (CB-P6-02). A claim stays here only if a ledger entry in `bench/ledger.jsonl` backs it.
