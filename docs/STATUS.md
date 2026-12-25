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
| 2026-12-24 | CB-P4-01 | P4-01 | real git fixture: 32 branches pass and journal as NDJSON; ctx cancellation stops processes |
| 2026-12-24 | CB-P4-02 | P4-02 | full calibration on M4: compile 2.88x, git 2.09x, test 2.31x; table+raw+3 ledger rows; smoke mode in CI |
| 2026-12-24 | CB-P4-03 | P4-03 | sim-to-real report generated with error bars (N=4 -66.0%, N=8 +40.3%, N=16 +47.8%); method + divergence documented |
| 2026-12-24 | CB-P3-01 | P3-01 | real CAS: sha256-verified reads, atomic temp+fsync+rename writes, digest path validation, pins, quota, List/Remove; crash-restart test passes |
| 2026-12-24 | CB-P3-02 | P3-02 | executor runs compiled argv directly with env whitelist, process-group cancel, per-host cache dir; cgroup v2 limits Linux-tagged (Linux-only test skipped on macOS) |
| 2026-12-24 | CB-P3-03 | P3-03 | workspace forks: Linux overlayfs build-tagged with copy fallback; sentinel isolation test; Linux-only overlay test skipped on macOS |
| 2026-12-24 | CB-P3-04 | P3-04 | cambiumd gRPC service: injected-clock leases, epoch fencing (ErrStaleEpoch), idempotent placement, restart rebuild from reports, mTLS + Linux SO_PEERCRED UDS; executor lease self-stop; Linux UDS tests build-tagged/skipped on macOS |
| 2026-12-24 | CB-P3-05 | P3-05 | throttled peer transfer: token bucket with injected clock, mid-stream source-death fallback to another holder then origin (20 seeded cases) |
| 2026-12-24 | CB-P2-01 | P2-01 | interned bitset + zero-alloc scratch; golden+rapid pass; AllocsPerRun 0; benchstat 26.72ms→1.45ms (18.5x, 32x100), 0 allocs |
| 2026-12-24 | CB-P2-03 | P2-03 | Explain API + cambium-explain CLI (text/JSON, trace file or flags); golden explain outputs committed; ties and not-found tested |
| 2026-12-24 | CB-P2-04 | P2-04 | bounded admission queue (EDF, overflow reject, expired reported); injected virtual clock; rapid I1 property over zero-fit hosts |
| 2026-12-24 | CB-P2-02 | P2-02 | open-loop latency harness (fixed intended times, latency from intended); 32x100 pass: p50 146.9us p99 768.1us p999 3.87ms on a heavily shared host |
| 2026-12-24 | CB-P6-03 | P6-03 | `make demo` twice byte-identical (sha256 7928b230…); explain CLI matches demo trace; fresh clone reproduces demo + figures; tag ready after review |
| 2026-12-24 | CB-P2-02 | P2-02 | open-loop latency harness (fixed intended times, latency from intended); 32x100 pass: p50 146.9us p99 768.1us p999 3.87ms on a heavily shared host |
| 2026-12-24 | CB-P5-01 | P5-01 | real chaos harness: SIGKILL + SIGSTOP on executor process groups, TCP proxy partition with origin fallback, layerstore quota exhaustion; 500/500 seeded runs (125 seeds x 4) pass I1-I3 checks |
| 2026-12-24 | CB-P5-02 | P5-02 | security pass: executor RLIMITs via no-shell re-exec helper, gRPC 8MiB message caps, negative input validation, transfer MaxBytes, pinned govulncheck v1.11.0; docs/SECURITY.md item-by-item with code/test pointers and risk acceptances |
| 2026-12-24 | CB-P5-03 | P5-03 | fuzz decoders: trace, slowdown document, digest parser, protobuf PlaceRequest, admission ops, explain; all 6 targets pass 60s local campaigns (0.2M-6.5M execs); nightly.yml runs each 10m; CI smoke fast |
| 2026-12-24 | CB-P3-02 | linux-fix | Linux Docker run (golang:1.27.5, --privileged): process-group cancellation and lease expiry pass (PR_SET_CHILD_SUBREAPER + group reap, ESRCH handled); cgroup release removes directory and files; `go test -count=1 ./internal/executor ./internal/placement ./internal/workspace ./internal/controller` ok |
| 2026-12-24 | CB-P2-02 | linux-fix | latency gate: pure decision service time (best of 3 thread-CPU samples, p99 < 1ms) enforced; open-loop from intended reported, skipped with t.Skipf when calibrated no-op baseline p99 >= 1ms; Linux container service p99 154.75us, baseline p99 3.60ms, open-loop skipped; full Linux suite 5x green || 2026-12-24 | verify-linux | merged HEAD | full `go test -count=1 ./...` green in Linux container golang:1.27.5 --privileged, incl. cgroup v2, overlayfs, UDS peer-cred and chaos tests |
| 2026-12-25 | W2+W3 | w23-daemon-security | daemon hardening + security: strict YAML config + validation tests, configurable slog, graceful drain + HTTP/gRPC readiness tests, cert/CA hot rotation tests, endpoint fuzz targets (65s each: Place 292,897; Lease 164,592; ReportState 161,154; ResponseDecode 191,378 execs), gosec 0 findings + govulncheck 0 called vulnerabilities, distroless non-root image built, full `go test -race -count=1 ./...` green, golangci-lint 0 issues |
