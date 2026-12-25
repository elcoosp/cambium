# ADR 0002: Cost units are int64 nanoseconds with overflow-safe conversion

- Status: accepted
- Date: 2026-12-25

## Context

Placement compares transfer, contention and eviction costs. Floats make
results platform- and compiler-sensitive, `time.Duration` already is an int64
but obscures the arithmetic, and naive `bytes * 1e9 / link` overflows for
large layers or low link speeds. Integrators need costs that can be compared,
summed and printed deterministically.

## Decision

Every cost component in the public API is an `int64` number of nanoseconds
(`model.Reason`, `placement.CostBreakdown`, `CandidateDecision`).

```
TransferNs   = BytesToNs(missing unique layer bytes, link bytes per second)
ContentionNs = slowdown[StageCompile] * co-resident sandboxes
EvictionNs   = BytesToNs(bytes to evict to fit, link bytes per second)
```

`placement.BytesToNs(bytes, linkBytesPerSec)`:

- returns `0` when either argument is non-positive;
- computes `bytes * 1e9 / linkBytesPerSec` with `math/bits.Mul64` and
  `bits.Div64`, checking the high word before dividing;
- saturates at `math.MaxInt64` instead of wrapping.

`Reason.Total()` is the plain sum of the three int64 components. A non-positive
link speed passed to `NewPlacer` is clamped to 1 byte/s inside `Place`, so
transfer and eviction costs saturate rather than divide by zero. The eviction
term is charged in the same time unit as transfer: evicting bytes costs
re-fetch time.

## Consequences

- Results are bit-identical across architectures and Go versions; no floats
  or rounding appear in the placement hot path.
- Extremely large inputs produce `math.MaxInt64` costs rather than negative
  numbers, keeping comparisons sane.
- Callers constructing `Reason` values by hand are responsible for keeping
  components non-negative and in nanoseconds; `Total()` does not clamp.
- The formula is simple enough to reimplement in an Explain UI or simulator
  without importing the package.

## Alternatives

- **`float64` seconds**: rejected because NaN/Inf and rounding make tie-breaks
  platform-sensitive, and the zero-allocation hot path would still need
  conversions.
- **`time.Duration`**: rejected because it is the same underlying int64 with
  extra API noise; arithmetic would be identical.
- **`math/big`**: rejected because it allocates and is unnecessary for the
  bounded magnitude of the inputs.
