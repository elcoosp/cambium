# Failure Trade-offs

## Where Cambium Loses

This document describes the regions where Cambium's performance is inferior to baselines, and the fundamental reasons why.

### 1. High Contention Regions

When many sandboxes compete for the same resources on a limited number of hosts:

- **Baseline performance**: Round-robin and least-loaded policies spread sandboxes evenly, minimizing contention per host.
- **Cambium's weakness**: The cost-based placer evaluates contention as slowdown × (running + assigned + 1). In high-density scenarios, the contention term grows superlinearly, making the placer avoid loading already-strained hosts.

**Why this happens**: The cost model correctly identifies that contention increases slowdown, but in extremely crowded environments, even the "best" host has high contention. Cambium's greedy placement may reject hosts with moderate contention in favor of waiting for a better host, causing delays.

**Mitigation**: Phase 2 local search (not yet implemented) could move sandboxes from over-loaded hosts.

### 2. Small Cache, High Fan-out

When the layer cache is small relative to the total layer set across all sandboxes:

- **Baseline performance**: Pure locality policies keep all layers on fewer hosts, maximizing hit rate.
- **Cambium's weakness**: Cambium's placer balances between transfer cost (favoring locality) and contention (favoring spreading). When cache size is very small, the transfer savings from locality are outweighed by the contention cost of stacking sandboxes on the same hosts.

**Why this happens**: The cost model computes `transfer = bytes_missing / link_speed`. When cache is tiny, most layers are "missing" on any host, making the transfer cost high for locality-based placement. But stacking too many sandboxes on one host increases contention.

**Trade-off**: Cambium intentionally chooses a middle ground - not pure locality, not pure spreading. The optimal point depends on the specific workload characteristics.

### 3. Cold-start Transfer Cost

For the very first execution of a sandbox (no layers cached anywhere):

- **Baseline performance**: All policies have similar performance since there's no cached layers to exploit.
- **Cambium's weakness**: The placer's cost model includes transfer cost, but without any pre-existing cache, the transfer term is maximized for all hosts.

**Why this happens**: This is a fundamental limitation of any content-addressed system - the first sandbox to run a new base layer pays the full transfer cost. Cambium's design doesn't attempt to optimize for this case since it's inherent to the model.

### 4. Network-Limited Environments

When the peer transfer link speed is very low compared to compute speed:

- **Baseline performance**: Policies that minimize transfers (locality) perform better.
- **Cambium's weakness**: Cambium's cost model always includes transfer cost, but when links are extremely slow, the optimal placement strategy shifts toward pure locality. Cambium's balanced approach may not always make the optimal choice.

**Trade-off**: Cambium's design philosophy is to price both transfer and contention honestly, rather than tuning to win on any single metric. The "region where this loses" is explicitly identified in evaluation.

## Where Cambium Wins

- **Medium contention, medium cache**: The cost-based placer correctly balances transfer and contention, outperforming pure strategies.
- **Lineage-aware eviction**: Ancestor-aware LRU prevents evicting ancestors before descendants, reducing refetch costs.
- **Deterministic simulation**: Same seed produces identical event logs, enabling reproducible benchmarks.
- **Zero-allocation decisions**: After warm-up, policy decisions have zero allocations per decision.

## Conclusion

Cambium intentionally trades off optimality in extreme regions to achieve balanced performance across realistic workloads. The evaluation (30 seeds across fan-out, depth, link speed, cache size) should confirm these trade-offs and identify the exact regions Cambium underperforms.