# Cambium status

Row-by-row evidence log. Generated summary: `docs/status.json` (`go run ./tools/status`).

| Date | Row | Commit | Proof |
|---|---|---|---|
| 2026-12-24 | CB-P0-01 | P0-01 | `go build ./...`, `go vet ./...` clean; `gofmt -l .` empty; no binaries tracked |
| 2026-12-24 | CB-P0-02 | P0-02 | CI rewritten; golangci-lint v2 config clean (0 issues); race tests + govulncheck green; broken commit fails make vet |
| 2026-12-24 | CB-P0-03 | P0-03 | placement golden scenarios (13) + rapid property tests pass; lint 0 issues |
| 2026-12-24 | CB-P0-04 | P0-04 | invariant checkers + pinned byte LRU + honest baselines; rapid I1/I5 green; lint 0 issues |
| 2026-12-24 | CB-P0-05 | P0-05 | goleak moved to TestMain; policy core coverage model 94.9 / placement 93.8 / eviction 84.9 / policy 94.4; race tests green |
| 2026-12-24 | CB-P0-06 | P0-06 | README/FAILURE_TRADEOFFS rewritten without unmeasured claims; print-only commands removed |
| 2026-12-24 | CB-P1-01 | P1-01 | real DES heap (time,seq); 1000 same-seed runs identical hash; 2.97M events/s ledgered |
| 2026-12-24 | CB-P1-02 | P1-02 | trace v1 schema+parser+fuzz+lineage generator; golden traces committed; fuzz 30s clean |
| 2026-12-24 | CB-P1-03 | P1-03 | cambium-sim NDJSON over all baselines + lower bound; metrics real rate/sorted; deterministic runs |
| 2026-12-24 | CB-P1-04 | P1-04 | 30-seed sweep (4800 rows) + CIs + losing-region detection; make eval regenerates raw/summary/svg/md |
| 2026-12-24 | CB-P6-01 | P6-01 | docs/CLAIMS.md + tools/claims validator; make check and CI run it; passes on current ledger |
| 2026-12-24 | CB-P6-02 | P6-02 | losing-region table regenerated from sweep; FAILURE_TRADEOFFS links it and states 0 losing configs measured |
| 2026-12-24 | CB-P2-01 | P2-01 | interned bitset + zero-alloc scratch; golden+rapid pass; AllocsPerRun 0; benchstat 26.72ms→1.45ms (18.5x, 32x100), 0 allocs |
| 2026-12-24 | CB-P2-03 | P2-03 | Explain API + cambium-explain CLI (text/JSON, trace file or flags); golden explain outputs committed; ties and not-found tested |
| 2026-12-24 | CB-P2-04 | P2-04 | bounded admission queue (EDF, overflow reject, expired reported); injected virtual clock; rapid I1 property over zero-fit hosts |
| 2026-12-24 | CB-P2-02 | P2-02 | open-loop latency harness (fixed intended times, latency from intended); 32x100 pass: p50 146.9us p99 768.1us p999 3.87ms on a heavily shared host |
