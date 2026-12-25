# Cambium architecture decision records

Each record states the status, the context that forced a choice, the decision,
its consequences and the alternatives considered. Records are numbered and
immutable once accepted; a later decision supersedes rather than edits an old
one.

| ADR | Decision |
|---|---|
| [0001](0001-public-package-layout.md) | Public package layout under `pkg/cambium/v1` |
| [0002](0002-cost-model-units.md) | Cost units are int64 nanoseconds with overflow-safe conversion |
| [0003](0003-deterministic-pure-place.md) | `Placer.Place` is deterministic, pure and allocation-free after warm-up |
| [0004](0004-trace-v1-schema.md) | Trace v1 schema and canonical JSON encoding |
| [0005](0005-semver-stability.md) | Semantic versioning and the v1 stability contract |
| [0006](0006-unassigned-host-not-queued.md) | Unadmitted sandboxes return `UnassignedHost`, not a queue entry |
