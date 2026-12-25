# ADR 0001: Public package layout under `pkg/cambium/v1`

- Status: accepted
- Date: 2026-12-25

## Context

Cambium's core policy code started under `internal/`, which Go refuses to
import from another module. Integrators (for example a Kubernetes scheduler
plugin) need the placement, model, eviction and trace types without depending
on the simulator, controller, executor or CLI. A single monolithic public
package would force callers to import unrelated concerns and would make the
semantic version surface impossible to describe.

## Decision

Publish four per-concern packages under a semantic import version:

```
github.com/elcoosp/cambium/pkg/cambium/v1/model
github.com/elcoosp/cambium/pkg/cambium/v1/placement
github.com/elcoosp/cambium/pkg/cambium/v1/eviction
github.com/elcoosp/cambium/pkg/cambium/v1/trace
```

`model` holds the shared data types and invariant checkers. `placement` owns
the cost-minimizing placer and `Explain`. `eviction` owns the byte-capacity
LRU variants and value ordering. `trace` owns the v1 schema, parser, encoder
and generator. These packages import only the Go standard library and each
other; they never import anything under `internal/`, and nothing under
`internal/` is required to use them. A future major release ships under
`pkg/cambium/v2/...` (see ADR 0005).

## Consequences

- Callers can use the policy core with a single module dependency and no
  transitive internal packages.
- The stability boundary is exactly the exported API of these four packages;
  everything else is an implementation detail.
- Types shared by packages live in `model` to keep the dependency graph acyclic
  (`placement -> model`, `eviction -> model`, `trace` standalone).
- Test fixtures (golden traces, golden explains) move with their package so
  the public packages are testable on their own.

## Alternatives

- **Keep everything in `internal/`**: rejected because external modules cannot
  import it.
- **One `pkg/cambium/v1` package**: rejected because it couples placement,
  eviction and trace, and makes naming collisions and API review harder.
- **Top-level packages without `v1`**: rejected because Go's module rules
  require a major-version path (`/v1/` or a `v1` module) to keep a stable
  import path while allowing a future v2.
