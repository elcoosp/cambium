# ADR 0004: Trace v1 schema and canonical JSON encoding

- Status: accepted
- Date: 2026-12-25

## Context

Traces are the input to simulations, explain runs and tests. They must be
unambiguous, diffable, validated before use and stable across releases so
golden files and external generators keep working. A permissive decoder hides
typos and schema drift.

## Decision

A trace is a single JSON object with a `version` field; only version `1` is
accepted (`trace.Version`). The JSON Schema lives at
`spec/trace-v1.schema.json` and mirrors `trace.Trace`:

- required top-level fields: `version`, `id`, `seed`, `fanout`, `depth`,
  `sandboxes`;
- each sandbox has `id` (non-zero, unique), `parent` (`0` for the root, and a
  parent that appears earlier in the array otherwise), `layers`, `demand`
  (`milli_cpu`, `mem_bytes`), `created_ns`;
- layer IDs are 64 lowercase hex characters (a SHA-256 digest); layer bytes
  are positive;
- child layers list inherited parent layers first, then private deltas.

`trace.Parse` decodes with `DisallowUnknownFields`, rejects any second JSON
value with `ErrTrailingData`, and runs `trace.Validate`; validation failures
are `*trace.ValidationError{Field, Message}`. `trace.Encode` emits one JSON
object with `SetEscapeHTML(false)` and a trailing newline, so output is
canonical and round-trips through `Parse`. `trace.Generate` is deterministic
for a `Config`: same seed and parameters give the same lineage and SHA-256
content identifiers.

## Consequences

- Trace files are reviewable in git and machine-checkable against the JSON
  schema.
- Adding optional fields requires a schema version change; unknown fields are
  rejected rather than silently ignored.
- Golden traces in `pkg/cambium/v1/trace/testdata/golden/` are covered by
  round-trip and fuzz tests and must not change within v1.
- Error messages name the failing field (`sandboxes[2].layers[0].id`), which
  makes validation errors actionable.

## Alternatives

- **Protobuf trace**: rejected for the interchange format because JSON is
  diffable and the schema is already enforced at the API boundary; protobuf
  remains for the live gRPC service.
- **YAML**: rejected because the standard library has no YAML decoder and JSON
  is sufficient.
- **Permissive parsing with defaults**: rejected because schema drift would go
  unnoticed and golden outputs would become unstable.
