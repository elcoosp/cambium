# ADR 0005: Semantic versioning and the v1 stability contract

- Status: accepted
- Date: 2026-12-25

## Context

Integrators pin Cambium in their `go.mod`. They need to know which changes are
safe within v1, how to branch on errors, and how a breaking change will be
delivered. The policy packages also expose deterministic output (`Place`,
`Explain`, eviction order, trace encoding) that callers may snapshot in tests.

## Decision

The public import path carries the major version (`pkg/cambium/v1/...`) and
the module follows [Semantic Versioning 2.0.0](https://semver.org/). The
contract is documented in [`docs/VERSIONING.md`](../VERSIONING.md) and applies
to `model`, `placement`, `eviction` and `trace`:

- patch: bug fixes that preserve documented behaviour and outputs;
- minor: new exported identifiers, fields, constants, sentinel errors or
  opt-in entry points; documentation and examples;
- major (new import path `pkg/cambium/v2/...`): removed/renamed identifiers,
  signature or field-type changes, new methods on existing exported interfaces,
  or changes to deterministic output, cost semantics, tie-breaks or trace
  schema.

Deprecated identifiers carry a `// Deprecated:` comment and remain for the
lifetime of v1. Exported sentinel errors are matched with
`errors.Is`/`errors.As`. Every exported symbol has a godoc comment and a
runnable `Example`, enforced by `go test ./...` and the doc-comment guard in
`tools/apidocs`.

## Consequences

- Callers can safely upgrade minor and patch releases and rely on unchanged
  placements and trace bytes.
- Adding a method to `model.Policy` is breaking; new optional capabilities get
  a new interface instead.
- A v2 is allowed to break, but v1 keeps building during a documented
  migration window.
- The public packages never import `internal/`, keeping the dependency surface
  small and auditable.

## Alternatives

- **No stability promise**: rejected because callers snapshot placement
  output and traces.
- **Go module major versions without the `/v1` path**: rejected because a
  future v2 would force a path change anyway; the path makes the version
  visible in imports.
- **Calendar versioning**: rejected because compatibility claims would be
  unclear to Go module consumers.
