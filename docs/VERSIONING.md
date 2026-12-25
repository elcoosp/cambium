# Versioning contract

Cambium publishes the core policy packages under a semantic import version:

```
github.com/elcoosp/cambium/pkg/cambium/v1/model
github.com/elcoosp/cambium/pkg/cambium/v1/placement
github.com/elcoosp/cambium/pkg/cambium/v1/eviction
github.com/elcoosp/cambium/pkg/cambium/v1/trace
```

The `/v1/` path and the Go module version follow [Semantic Versioning
2.0.0](https://semver.org/). The contract below applies to those four packages.
Packages under `internal/` are implementation details and carry no stability
guarantee.

## What a version means

| Change | Version bump | Allowed |
|---|---|---|
| Bug fix that preserves documented behaviour and output | patch (v1.0.x) | yes |
| New exported type, function, method, field or constant | minor (v1.x.0) | yes |
| New behaviour behind a new opt-in entry point | minor (v1.x.0) | yes |
| New `Example*` or documentation only | patch or minor | yes |
| Changing a function signature, removing an exported identifier, changing field types, adding a method to an exported interface | major (v2.0.0) | only at v2 |
| Changing placement cost semantics, tie-break rules, trace schema or encoding | major (v2.0.0) | only at v2 |

### Breaking changes (major only)

The following are breaking and cannot happen inside v1:

- Removing or renaming an exported type, function, method, field, constant or
  sentinel error.
- Changing the type, parameter list or result list of an exported function or
  method, including `Placer.Place`, `Placer.Explain`, `BytesToNs`,
  `Parse`, `Encode`, `Generate`, and the LRU cache methods.
- Adding a method to an exported interface (`model.Policy`). Add a new,
  separate interface instead.
- Changing the meaning of a field, enum-like constant (`OutcomeChosen`,
  `StageCompile`, `UnassignedHost`, `Version`) or error sentinel.
- Changing deterministic outputs: placement assignment, cost breakdown,
  eviction order, trace encoding, or the `String()` formats of `Decision` and
  `ValidationError`/`InvariantError` messages.
- Changing the trace schema in `spec/trace-v1.schema.json` in an
  incompatible way.

A major release ships under a new import path
(`pkg/cambium/v2/...`). The v1 packages remain buildable during a documented
migration window, and the migration guide for the new major version is
published with the release.

## What is compatible inside v1

- Adding exported identifiers, including new fields on structs that are
  constructed with keyed literals by callers.
- Adding new `Outcome*` constants or new stage names.
- Adding new sentinel errors; callers must branch with `errors.Is`/`errors.As`
  rather than comparing error strings.
- Improving error messages, provided sentinel errors and field names in
  `ValidationError` stay stable.
- Performance improvements that keep the same observable results and keep the
  zero-allocation guarantee of `Placer.Place` after warm-up.
- Adding examples, tests, benchmarks and docs.

### Struct field additions

Adding an exported field to an exported struct is compatible for keyed
literals and is treated as a minor change. Callers who use unkeyed composite
literals do so at their own risk; the godoc examples use keyed literals.

### Determinism guarantees

Within v1, given identical inputs:

- `Placer.Place` returns identical assignments and reasons, independent of
  map iteration order and independent of prior calls (beyond reusable scratch
  state, which never changes results).
- `Placer.Explain` matches `Place` for the same input and reports candidates
  sorted by host ID.
- `eviction.ComputeEvictionOrder` is deterministic, lowest value first, ties
  broken by `LayerID` ascending.
- `trace.Generate` is deterministic for a given `Config`, and `trace.Encode`
  is canonical.
- All cost arithmetic in `placement` is saturating, never wrapping.

## Deprecation policy

- A deprecated exported identifier is marked with a `// Deprecated:` comment
  that names the replacement and the version that introduced the deprecation.
- Deprecated identifiers remain present and keep their documented behaviour
  for the remaining lifetime of v1. They are not removed in a v1 minor or
  patch release.
- A field is deprecated before any semantic change to it. The replacement
  path is documented in the deprecation comment and in `docs/MIGRATION.md`.
- Removal happens only in the next major version.

## Stability guarantees for exported types

- All exported identifiers in `pkg/cambium/v1/...` have a godoc comment and at
  least one tested `Example` covering correct and incorrect usage.
- Exported sentinel errors are comparable with `errors.Is`; wrapped errors keep
  the sentinel in the chain via `%w`.
- Library code in these packages never panics on malformed input: validation
  returns errors or booleans as documented.
- Values passed to `Placer.Place` and `Placer.Explain` are treated as
  immutable and are never mutated.
- `Placer` is documented as not safe for concurrent use; concurrent callers
  must guard it or use one per goroutine.

## Toolchain and dependencies

The Go toolchain and tool versions are pinned in `go.mod`, `Makefile` and CI.
Adding a dependency to the public packages is a breaking change for consumers
who vendor or audit dependencies, so it is treated as a minor change only with
maintainer approval and is recorded in the release notes. The public packages
must not import anything under `internal/`.
