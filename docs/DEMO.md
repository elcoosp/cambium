# Cambium terminal demo

`make demo` runs a deterministic three-minute terminal tour of Cambium using the
real simulator, placement, explain, layer store and executor code paths. It needs
only the Go toolchain and `/bin/sh`.

## One command

```bash
make demo
```

## Run of show

| Time | Section | What it shows |
|---|---|---|
| 0:00–0:45 | 1. Fork tree | A generated fork lineage (`trace.Generate`) with inherited layers and byte sizes per sandbox. |
| 0:45–1:45 | 2. Live placement | `placement.Placer.Place` over the fork batch: chosen host and `transfer`/`contention`/`eviction` cost breakdown per sandbox, host load, and the simulator's shared-cost comparison against least-loaded, locality, random and round-robin. |
| 1:45–2:30 | 3. Explain trace | `placement.Placer.Explain` for one sandbox: the chosen reason and why every other candidate host lost. The same command is available from the `cambium-explain` CLI. |
| 2:30–3:00 | 4. Real layer store and executor | Content-addressed `layerstore` Put/Get/Pin/Remove and `executor.Run` starting a real command in a per-sandbox work directory. |

The scenario is fixed in `cmd/demo/main.go`: seed 7, fan-out 3, depth 2, 4 hosts,
10 MB/s link, 1 MiB cache and 1 ms contention slowdown. Running the demo twice
produces byte-identical output (`cmd/demo/main_test.go` asserts this).

## Transcript

```text
$ make demo
go run ./cmd/demo
Cambium terminal demo
deterministic config: seed=7 fanout=3 depth=2 hosts=4 link=10000000B/s cache=1048576B slowdown=1000000ns

== 1. Fork tree ==
trace trace-0000000000000007: 10 sandboxes across 2 fork generations
sandbox 1 (parent 0)  layers=2 bytes=8192
├── sandbox 2 (parent 1)  layers=3 bytes=9175
│   └── sandbox 5 (parent 2)  layers=6 bytes=14127
├── sandbox 3 (parent 1)  layers=3 bytes=8459
│   ├── sandbox 6 (parent 3)  layers=6 bytes=13958
│   └── sandbox 7 (parent 3)  layers=6 bytes=10960
└── sandbox 4 (parent 1)  layers=5 bytes=10253
    ├── sandbox 8 (parent 4)  layers=8 bytes=12045
    ├── sandbox 9 (parent 4)  layers=7 bytes=13274
    └── sandbox 10 (parent 4)  layers=8 bytes=12746

== 2. Live placement ==
  sandbox 1 -> host 1  transfer=0ns contention=2000000ns eviction=0ns total=2000000ns
  sandbox 2 -> host 1  transfer=0ns contention=1000000ns eviction=0ns total=1000000ns
  sandbox 3 -> host 2  transfer=0ns contention=2000000ns eviction=0ns total=2000000ns
  sandbox 4 -> host 4  transfer=0ns contention=1000000ns eviction=0ns total=1000000ns
  sandbox 5 -> host 1  transfer=1412700ns contention=0ns eviction=0ns total=1412700ns
  sandbox 6 -> host 2  transfer=1395800ns contention=0ns eviction=0ns total=1395800ns
  sandbox 7 -> host 2  transfer=250100ns contention=1000000ns eviction=0ns total=1250100ns
  sandbox 8 -> host 4  transfer=1204500ns contention=0ns eviction=0ns total=1204500ns
  sandbox 9 -> host 3  transfer=1327400ns contention=0ns eviction=0ns total=1327400ns
  sandbox 10 -> host 3  transfer=249300ns contention=1000000ns eviction=0ns total=1249300ns
  host load: host1=3 host2=3 host3=2 host4=2
  cost breakdown: transfer=5839800ns contention=8000000ns eviction=0ns total=13839800ns
  simulation (same scenario and shared cost evaluator):
  policy       assigned   transfer_ns contention_ns  eviction_ns       total_ns  lower_bound
  cambium            10       5839800       8000000            0       13839800      3176100
  leastloaded        10       6170900       8000000            0       14170900      3176100
  locality           10       6170900       8000000            0       14170900      3176100
  random             10       5351700      18000000            0       23351700      3176100
  roundrobin         10       6170900       8000000            0       14170900      3176100

== 3. Explain trace ==
cambium-explain -seed 7 -fanout 3 -depth 2 -hosts 4 -link 10000000 -cache 1048576 -slowdown 1000000 -sandbox 10
sandbox 10 -> host 3
chosen reason: transfer=249300ns contention=1000000ns eviction=0ns total=1249300ns
candidates:
  host 1 higher-cost transfer=455400ns contention=1000000ns eviction=0ns total=1455400ns
  host 2 higher-cost transfer=455400ns contention=1000000ns eviction=0ns total=1455400ns
  host 3 chosen transfer=249300ns contention=1000000ns eviction=0ns total=1249300ns
  host 4 higher-cost transfer=1274600ns contention=0ns eviction=0ns total=1274600ns

== 4. Real layer store and executor ==
layerstore: 24 unique layers, 2160 bytes stored and sha256-verified; pinned layer removal refused (layerstore: layer is pinned)
executor: sandbox 10 exit=0 stdout="sandbox 10 ready" stderr=""

Demo complete.
```

## What is real in each act

- **Fork tree**: `trace.Generate` builds the lineage with real SHA-256 content
  identifiers and inherited layers; `trace.Validate` checks the schema.
- **Live placement**: `sim.BuildView` produces the cluster and sibling batch;
  `placement.Placer.Place` makes the per-sandbox decision. The comparison table
  comes from `sim.RunAll`, which runs every policy over the heap-ordered
  discrete-event clock with the shared cost evaluator.
- **Explain trace**: `placement.Placer.Explain` is the same code path as the
  `cambium-explain` CLI. Running the printed command produces exactly the
  decision block shown above. Sandboxes with larger unique layer sets are placed
  first, so their ancestors' shared layers are already cached when the ancestors
  are placed (the zero-transfer entries for sandboxes 1–4).
- **Layer store**: a temporary `layerstore.Store` stores one blob per unique
  layer (`Put`), reads each back through SHA-256 verification (`Get`), pins the
  first layer, and observes `layerstore.ErrPinned` on removal.
- **Executor**: `executor.NewExecutor` runs `/bin/sh` directly (never through a
  shell wrapper) in a per-sandbox work directory with an empty environment
  whitelist and reports exit code and captured stdout.

## Explain CLI

```bash
go run ./cmd/cambium-explain -seed 7 -fanout 3 -depth 2 -hosts 4 \
  -link 10000000 -cache 1048576 -slowdown 1000000 -sandbox 10
```

This prints the same decision as act 3 above.

## Reproducing the figures

Every generated figure and the losing-region table come from the sweep:

```bash
make eval
go run ./tools/claims
```

`make eval` runs `go run ./tools/sweep` and `go run ./tools/figures`, rewriting
`bench/raw/sweep.ndjson`, `bench/sweep-summary.json`, `docs/figures/sweep-total.svg`
and `docs/figures/losing-regions.md`. On a fresh clone the regenerated files match
the committed ones byte for byte.

## Fresh clone verification

Verified on 2026-12-24 from a fresh clone of `cb-p6-release`:

```bash
git clone --branch cb-p6-release --depth 1 https://github.com/elcoosp/cambium.git /tmp/cambium-fresh-clone
cd /tmp/cambium-fresh-clone
make demo > /tmp/fresh-demo.txt
shasum -a 256 /tmp/fresh-demo.txt
go run ./cmd/cambium-explain -seed 7 -fanout 3 -depth 2 -hosts 4 \
  -link 10000000 -cache 1048576 -slowdown 1000000 -sandbox 10
make eval
git status --short
go run ./tools/claims
go test -count=1 ./cmd/demo
```

Observed output at commit `c334a83`:

```text
clone commit: c334a83
=== make demo ===
62043ec9581315a2f0962e3d4e7e4e8cfa34a85f655532e07416f5f5d1e028fe  /tmp/fresh-demo.txt
=== explain CLI ===
sandbox 10 -> host 3
chosen reason: transfer=249300ns contention=1000000ns eviction=0ns total=1249300ns
candidates:
  host 1 higher-cost transfer=455400ns contention=1000000ns eviction=0ns total=1455400ns
  host 2 higher-cost transfer=455400ns contention=1000000ns eviction=0ns total=1455400ns
  host 3 chosen transfer=249300ns contention=1000000ns eviction=0ns total=1249300ns
  host 4 higher-cost transfer=1274600ns contention=0ns eviction=0ns total=1274600ns
=== make eval ===
go run ./tools/sweep
wrote 4800 raw rows, 160 summary rows, 0 losing configs
go run ./tools/figures
figures regenerated
=== git status after eval ===
(empty; regenerated raw rows, summary, SVG and losing-region table match committed files)
=== claims ===
claims: 8 ledger row(s), all claims resolve
=== demo test ===
ok  github.com/elcoosp/cambium/cmd/demo 0.811s
```

The `make demo` output (including make's echoed command line) matches the
transcript above byte for byte. The program output alone hashes to
`7928b230bcb1818c8fd1ee7d57eba5e38ef210f11a0c11b3f60ce0a8a60bdc28` in both the
working repo and the fresh clone; `/tmp/fresh-demo.txt` hashes differently only
because `make` echoes its `go run ./cmd/demo` command line first.
