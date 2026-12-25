# Migration guide: `internal/` to `pkg/cambium/v1/`

The core Cambium packages moved out of `internal/` so that other modules can
import them. The code is the same canonical implementation; only the import
paths and test locations changed. No type, function or behaviour changed.

Start with [`ARCHITECTURE.md`](../ARCHITECTURE.md) for the integration surface
and [`VERSIONING.md`](VERSIONING.md) for the v1 stability contract.

## Import mapping

| Old import | New import |
|---|---|
| `github.com/elcoosp/cambium/internal/model` | `github.com/elcoosp/cambium/pkg/cambium/v1/model` |
| `github.com/elcoosp/cambium/internal/placement` | `github.com/elcoosp/cambium/pkg/cambium/v1/placement` |
| `github.com/elcoosp/cambium/internal/eviction` | `github.com/elcoosp/cambium/pkg/cambium/v1/eviction` |
| `github.com/elcoosp/cambium/internal/trace` | `github.com/elcoosp/cambium/pkg/cambium/v1/trace` |

The exported API is identical. If you imported one of these packages from
inside this module, replace each import string and run `go mod tidy`; package
qualifiers (`model.Sandbox`, `placement.Placer`, `eviction.LRUCache`,
`trace.Parse`, ...) do not change.

## Before and after

Before:

```go
import (
	"github.com/elcoosp/cambium/internal/model"
	"github.com/elcoosp/cambium/internal/placement"
	"github.com/elcoosp/cambium/internal/trace"
)
```

After:

```go
import (
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)
```

From another module, add the module requirement and import the same paths:

```bash
go get github.com/elcoosp/cambium
```

```go
package main

import (
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

func schedule(view *model.Cluster, batch []model.Sandbox) []model.Assignment {
	p := placement.NewPlacer(100_000_000, map[string]int64{placement.StageCompile: 1_000_000})
	return p.Place(view, batch, make([]model.Assignment, len(batch)))
}
```

## Migration checklist

1. Replace every `github.com/elcoosp/cambium/internal/{model,placement,eviction,trace}`
   import with the matching `pkg/cambium/v1/...` path.
2. Update test and tool paths that read golden data by relative path (see
   below).
3. Run `go build ./...`, `go test ./...` and `go mod tidy`.
4. If you branch on trace parse errors, keep using `errors.Is` /
   `errors.As` against `trace.ErrTrailingData` and `*trace.ValidationError`;
   the sentinels are unchanged.
5. Confirm you do not rely on `internal/` packages from outside this module:
   they remain implementation details with no stability promise.

## Golden data and test fixtures

Golden traces moved with their package:

| Old path | New path |
|---|---|
| `internal/trace/testdata/golden/` | `pkg/cambium/v1/trace/testdata/golden/` |

Tests that read golden traces by relative path must point at the new
location (for example the CLI golden test uses
`pkg/cambium/v1/trace/testdata/golden/trace-small.json`). Benchmark and CI
commands that named `./internal/placement` or `./internal/trace` now name
`./pkg/cambium/v1/placement` and `./pkg/cambium/v1/trace`.

Explain golden fixtures live with the command at
`cmd/cambium-explain/testdata/`; they were never part of the public packages.

## What stays internal

Only the four core policy packages were extracted. The simulator, admission
queue, controller, executor, workspace, layer store, transfer, metrics, chaos
harness and CLI commands remain under `internal/` or `cmd/` and are not part of
the public API contract. See [`VERSIONING.md`](VERSIONING.md) for what is
stable and [`ARCHITECTURE.md`](../ARCHITECTURE.md) for how those components
fit together.

## Compatibility notes

- `model`, `placement`, `eviction` and `trace` no longer import anything under
  `internal/`. If your own code imports `pkg/cambium/v1/...`, you do not pull
  internal packages into your module.
- Simulation concurrency, seeds and log hashes are unchanged; the simulator
  now imports the public packages.
- The former `internal/` packages do not exist anymore; there is no shim. Update
  the import path in one commit.
- The v1 API reference is generated at [`docs/API.md`](API.md) with
  `go run ./tools/apidocs`; `go run ./tools/apidocs -check` (part of
  `make check`) fails if it is stale.
- A future breaking release ships under `pkg/cambium/v2/...`; v1 keeps
  building during the published migration window.
