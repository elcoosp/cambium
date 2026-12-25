# ADR 0003: `Placer.Place` is deterministic, pure and allocation-free after warm-up

- Status: accepted
- Date: 2026-12-25

## Context

The same policy core runs in a deterministic simulator, a gRPC controller and
caller-provided schedulers. All of them need reproducible decisions for tests,
golden files and audits. The hot path must also meet a latency budget that
forbids per-decision heap allocation. A map-based reference implementation is
easy to read but relies on map iteration order and allocates.

## Decision

`Placer.Place(view, batch, out) []model.Assignment`:

- never mutates `view`, `batch` or any host/sandbox value; only the `Placer`'s
  own scratch buffers change between calls;
- processes sandboxes in descending order of unique layer bytes, ties broken
  by sandbox ID ascending;
- evaluates hosts in `view.Hosts` order and picks the minimum total cost,
  ties broken by host ID ascending;
- counts layers already cached or already in flight on a host as present, so
  a shared layer is transferred once per host per batch;
- writes results to `out` when it is long enough, allocates `len(batch)`
  assignments otherwise, and returns the slice holding the results;
- is not safe for concurrent use: the scratch buffers (intern table, bitsets,
  sort order) are owned by the `Placer`. Callers use one `Placer` per goroutine
  or guard with a mutex.

`Placer.Explain` runs the same code path with a capture hook so its chosen host
and reason always agree with `Place`. Candidates are reported sorted by host
ID. The zero-allocation guarantee is enforced by `testing.AllocsPerRun` after
warm-up and benchmarked against the committed map-based baseline.

## Consequences

- Identical inputs always produce identical assignments and reasons,
  independent of map iteration order or prior calls.
- Callers may share one `Cluster`/`Sandbox` view across goroutines, provided
  each goroutine has its own `Placer`.
- Adding a field to the scratch state is safe; changing ordering or tie-breaks
  is a major change (ADR 0005).
- Error paths are out-of-band: unadmissible sandboxes get
  `model.UnassignedHost`; the only `Explain` error is `ErrSandboxNotFound`.

## Alternatives

- **Stateless `Place`**: rejected because recomputing interning and bitsets per
  call breaks the allocation and latency gates.
- **Concurrency-safe `Placer`**: rejected because per-call locking or pools
  would add overhead; per-goroutine instances are cheaper and explicit.
- **Map-based cost evaluation in the public API**: rejected because map
  iteration order would leak into tie-breaks; it remains only in the simulator
  reference path.
