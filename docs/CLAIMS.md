# Claims ledger contract

Every performance number in the README or other user-facing docs must be
resolvable to a row in [`bench/ledger.jsonl`](../bench/ledger.jsonl).

## How to add a claim

1. Produce the number with a script under `bench/` (or `tools/`) and save the raw output under `bench/raw/`.
2. Append a row to `bench/ledger.jsonl`:
   `{"id","commit","go","hardware","cmd","raw_path","metric","value","ci","display"}`
   where `display` is the exact substring shown in the docs (e.g. `2.97 M events/s`).
3. Put the number in the doc on the same line as an HTML marker: `<!-- claim:<id> -->`.
4. Run `go run ./tools/claims`.

## Current claims

| Claim id | Where | Metric |
|---|---|---|
| `sim-des-throughput` | README status table | discrete-event engine events/s |

## Validator rules (`go run ./tools/claims`)

- Every `<!-- claim:id -->` marker must match a ledger row and the row's `display` must appear on that line.
- Every ledger row's `raw_path` must exist.
- Performance-looking numbers (`%`, `ms`, `µs`, `ns/op`, `events/s`, `allocations`, `x faster`) in README.md and FAILURE_TRADEOFFS.md must sit on a line carrying a claim marker (code fences excluded).
