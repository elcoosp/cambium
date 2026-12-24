# Cambium status

Row-by-row evidence log. Generated summary: `docs/status.json` (`go run ./tools/status`).

| Date | Row | Commit | Proof |
|---|---|---|---|
| 2026-12-24 | CB-P0-01 | P0-01 | `go build ./...`, `go vet ./...` clean; `gofmt -l .` empty; no binaries tracked |
| 2026-12-24 | CB-P0-02 | P0-02 | CI rewritten; golangci-lint v2 config clean (0 issues); race tests + govulncheck green; broken commit fails make vet |
| 2026-12-24 | CB-P0-03 | P0-03 | placement golden scenarios (13) + rapid property tests pass; lint 0 issues |
| 2026-12-24 | CB-P0-04 | P0-04 | invariant checkers + pinned byte LRU + honest baselines; rapid I1/I5 green; lint 0 issues |
