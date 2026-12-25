# ADR 0006: Unadmitted sandboxes return `UnassignedHost`, not a queue entry

- Status: accepted
- Date: 2026-12-25

## Context

A batch may contain a sandbox that fits no host, either because demand exceeds
every host's free capacity or because there are no hosts. The policy core
could return an error, block, or enqueue it. Placement must remain pure,
deterministic and free of time or I/O, while the live system still needs
waiting, deadlines and bounded overflow.

## Decision

`Placer.Place` does not error or wait. When the view has at least one host it
returns one `model.Assignment` per input sandbox and marks every sandbox it
cannot admit with `Host: model.UnassignedHost` (`^uint32(0)`) and a zero
`Reason`. An empty batch or a view with no hosts is a no-op that returns `out`
unchanged, so callers must treat a short result as "nothing was placed".
`Explain` reports the same choice with `ChosenHost == model.UnassignedHost`
and lists infeasible hosts with outcome `does-not-fit`.

Queueing lives outside the policy core: `internal/admission.Queue` is a
bounded earliest-deadline-first queue with an injected clock and documented
overflow (reject at capacity) that calls `Place` one sandbox at a time against
a working copy of the view. Callers that want different queueing (for example
a Kubernetes scheduler) can implement their own around `UnassignedHost`.

## Consequences

- `Place` stays a pure function of its arguments and keeps its
  zero-allocation contract; it never needs a clock, timer or goroutine.
- Partial success is representable: the rest of the batch is still placed.
- Schedulers can use `UnassignedHost` directly as a feasibility gate, as the
  example plugin's `Filter` does.
- Callers that want waiting must supply their own deadline, bound and
  overflow behaviour; they cannot accidentally grow an unbounded queue inside
  the library.

## Alternatives

- **Return an error for the batch**: rejected because it discards the valid
  assignments and cannot express per-sandbox outcomes.
- **Block until capacity frees up**: rejected because it requires a clock,
  context and state inside `Place`, breaking purity and the allocation gate.
- **Internal queue on `Placer`**: rejected because it makes `Placer` stateful
  and concurrency-hostile, and hides the overflow policy from callers.
