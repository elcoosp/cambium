# Migration guide: `internal/` to `pkg/cambium/v1/`

The core Cambium packages moved out of `internal/` so that other modules can
import them. The code is the same canonical implementation; only the import
paths and test locations changed. No type, function or behaviour changed.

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

## What stays internal

Only the four core policy packages were extracted. The simulator, admission
queue, controller, executor, workspace, layer store, transfer, metrics, chaos
harness and CLI commands remain under `internal/` or `cmd/` and are not part of
the public API contract. See [`VERSIONING.md`](VERSIONING.md) for what is
stable.

## Compatibility notes

- `model`, `placement`, `eviction` and `trace` no longer import anything under
  `internal/`. If your own code imports `pkg/cambium/v1/...`, you do not pull
  internal packages into your module.
- Simulation concurrency, seeds and log hashes are unchanged; the simulator
  now imports the public packages.
- The former `internal/` packages do not exist anymore; there is no shim. Update
  the import path in one commit.
