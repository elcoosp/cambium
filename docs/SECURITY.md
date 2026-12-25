# Cambium security checklist (CB-P5-02)

Every item names the code and test that backs it. Items that are not fully
enforced are marked **risk-accepted** with the reason and the boundary.

## 1. Content-addressed store (`internal/layerstore`)

| Check | Status | Evidence |
|---|---|---|
| Digests are hex-validated (64 lowercase hex chars) and cannot escape the store root | Checked | `ParseDigest` rejects any length/uppercase/non-hex input (`layerstore.go:106`); `TestParseDigestRejectsTraversal` |
| Hash is verified on every write and read | Checked | `PutDigest` recomputes SHA-256 before writing (`layerstore.go:143`); `Get` re-hashes bytes on every read and returns `ErrCorrupt` on mismatch (`layerstore.go:243`); `TestPutDetectsDigestMismatch`, `TestGetRejectsCorruptChunk` |
| Writes are atomic and durable: temp file, fsync, rename, directory fsync | Checked | `PutDigest` creates `.tmp-*`, `Sync`, `Close`, `Chmod(0600)`, `Rename`, `syncDir` (`layerstore.go:175-213`); crash/restart test `TestCrashMidWriteLeavesNoVisibleEntry` |
| Temporary files are never visible as layers | Checked | `scan` skips dot-prefixed names (`layerstore.go:350`); chaos disk-full run asserts no `.tmp-*` remains |
| Quota is enforced before any bytes are written | Checked | projected size check under the store mutex (`layerstore.go:160`); `TestQuotaEnforcement` |
| Pinned layers cannot be removed | Checked | `Remove` returns `ErrPinned` (`layerstore.go:310`); `TestPinRefCountsAndRemove` |

Residual: a single blob is read fully into memory by `Get`; callers bound
layer size via transfer limits (`Fetcher.MaxBytes`) and store quotas.

## 2. gRPC transport (`internal/controller`)

| Check | Status | Evidence |
|---|---|---|
| No unauthenticated controller server | Checked | Only `ServeMutualTLS` (`transport.go:70`) and Linux `ServeUnix` (`transport_linux.go:24`) start a server; both wrap the service in an authenticated listener/server. `serverOptions()` is internal. |
| Mutual TLS requires and verifies client certificates | Checked | `ServerTLSConfig` sets `ClientAuth: tls.RequireAndVerifyClientCert` and TLS 1.3 minimum (`transport.go:23`); `grpcServerWithTLS` refuses anything else (`transport.go:59`); `TestGRPCMutualTLSFencingAndPlacement` |
| Unix socket authenticates peer UID via `SO_PEERCRED` and rejects foreign UIDs | Checked | `peerCredListener.Accept` reads `SO_PEERCRED` and closes connections whose uid differs (`transport_linux.go:49`); `TestServeUnixPeerCredAllowsSameUID`, `TestServeUnixRejectsForeignUID` (Linux-tagged, skipped on macOS); socket chmod 0600 (`transport_linux.go:32`) |
| Request-ID replay protection | Checked (bounded idempotency) | `Controller.Place` caches the response per request ID, rejects empty IDs (`ErrEmptyRequestID`), and evicts the oldest record beyond `MaxPlacementRecords` (`controller.go:156-186`); replay returns the original assignment without recomputing. `TestIdempotentPlacementByRequestID`, `TestPlacementRecordBoundEvictsOldest` |
| Mutations are fenced | Checked | Lease results only accepted for the current epoch and lease holder (`SubmitResult`, `controller.go:259`); one result per sandbox (`ErrAlreadyAccepted`); `TestStaleEpochResultRejected`, `TestLeaseExpiryFencesOldEpoch` |
| Message size bounded | Checked | `grpc.MaxRecvMsgSize`/`MaxSendMsgSize = 8 MiB` on both server constructors (`transport.go:MaxMessageBytes`); client call options match |
| Negative/untrusted numeric inputs rejected | Checked | `clusterFromProto` rejects negative layer bytes, capacities, free, running, demand; `ReportState` rejects negative demand (`security_test.go`) |

**Risk-accepted**: the controller does not implement per-caller authorization.
All callers are authenticated by the transport (mTLS client cert or same-UID
Unix peer) and are treated as one trusted control-plane identity. Adding
per-executor ACLs is out of scope; the epoch/lease checks fence stale or
replayed results regardless of caller.

## 3. Executor (`internal/executor`)

| Check | Status | Evidence |
|---|---|---|
| Commands run as argv only, never through a shell | Checked | `buildCommand` passes argv directly to `exec.CommandContext`; the Unix rlimit helper re-execs the target with `syscall.Exec(argv[0], argv, env)` (no shell string). `TestRunNeverUsesShellInterpolation` runs `$(id)` and `a;b` literally. |
| Environment is a whitelist only | Checked | `env()` builds `cmd.Env` only from `EnvWhitelist` names present in the parent (`executor.go:227`); `TestRunRealCompiledCommandWithEnvWhitelist` verifies a non-whitelisted secret is absent. |
| RLIMITs applied before the target starts | Checked | Unix helper sets `RLIMIT_CORE=0`, `RLIMIT_NOFILE` (default 256), `RLIMIT_FSIZE` (default 256 MiB) then `exec`s (`rlimit_unix.go`); `TestRunAppliesRLimits`. |
| Linux cgroup v2 CPU/memory caps | Checked (Linux) | `applyLimits` writes `cpu.max`, `memory.max`, `cgroup.procs` (`limits_linux.go`); `TestApplyLimitsWritesCgroupV2Files`, `TestRunAppliesLimitsOnLinux`; off Linux `LimitsSupported()==false` (`limits_other.go`, tested). |
| Process-group kill on context cancel and lease expiry | Checked | `configureProcessGroup` sets `Setpgid` and `cmd.Cancel` kills `-pid` (`proc_unix.go`); `TestRunCancellationKillsProcessGroup`, `TestRunWithLeaseSelfStopsOnExpiry`, chaos `kill`/`sigstop` runs. |
| Output capture is bounded | Checked | `limitedBuffer` truncates at `MaxOutputBytes` (default 4 MiB) (`executor.go:256`); `TestRunTruncatesLargeOutput`. |

**Risk-accepted**: executed commands are not moved into separate namespaces or
seccomp filters; isolation is process-group + cgroups/RLIMITs + env whitelist.
The executor is intended to run trusted workload binaries (a git checkout of
the target repo); untrusted multi-tenant code needs a container runtime in
front. On macOS cgroups are unavailable: CPU/memory caps are configuration only
(`LimitsSupported()==false`); argv, env whitelist, RLIMITs and process-group
kill still apply.

## 4. Inputs and bounded resources

| Check | Status | Evidence |
|---|---|---|
| Admission queue is bounded with documented overflow | Checked | `Queue.Submit` rejects at capacity with `StateRejected` and keeps existing entries (`admission.go:90`); queue is documented at `admission.go:46`; `TestQueueZeroCapacityRejects`, `TestQueueRapidInvariant1AndExpiry`. |
| Controller idempotency table is bounded | Checked | FIFO eviction at `MaxPlacementRecords` (default 1024) (`controller.go:34`, `controller.go:180`). |
| Executor output is bounded | Checked | `limitedBuffer` above. |
| Transfer is bounded and checksums every byte | Checked | `Fetcher.MaxBytes` (default 1 GiB) rejects oversized streams with `ErrLayerTooLarge`; SHA-256 verified before returning; `TestFetchRejectsLayerOverMaxBytes`. |
| gRPC message size bounded | Checked | `MaxMessageBytes` above. |
| Parsers are fuzzed | Checked | CB-P5-03 plus W3: trace, slowdown document, digest, admission, and the controller gRPC surface (`FuzzClusterFromProto`, `FuzzPlaceEndpoint`, `FuzzLeaseEndpoints`, `FuzzReportState`, `FuzzAPIResponseDecode` in `internal/controller/fuzz_test.go`) with committed seeds under `internal/controller/testdata/fuzz/`; nightly runs each target for 10m. |
| Executor env names validated | Checked | `NewExecutor` rejects empty or `=`/NUL names. |

## 5. Logging, secrets and dependencies

| Check | Status | Evidence |
|---|---|---|
| Structured logging, no hot-path logging | Checked | Library packages import no logger; `cmd/cambiumd` is the only `log/slog` user. Level and JSON/text handler are configurable (`internal/daemon/config.go:NewLogger`), and lifecycle events (start, shutdown/drain, TLS reload) are logged as structured fields (`cmd/cambiumd/main.go`, `internal/controller/transport.go`). |
| No secrets logged | Checked | Logged fields are socket path, UID, listen address, drain timeout, version and certificate file paths; certificate/key contents, executor env values and lease payloads are never logged. |
| `govulncheck` and `gosec` run in CI with pinned tool versions | Checked | `.github/workflows/ci.yml` pins Go 1.27.5, golangci-lint `v2.16.0`, gosec `v2.31.0` and `golang.org/x/vuln/cmd/govulncheck@v1.11.0`; `tools/security/check.sh` runs the same surface locally. SBOM generation runs in the CI `sbom` job. |

## Scope and non-goals

- No network-exposed plaintext controller endpoint exists.
- No authentication is provided inside the serialized `Cluster`/`Sandbox`
  messages; the transport is the trust boundary.
- `internal/chaos`'s optional tc netem partition is opt-in
  (`CAMBIUM_CHAOS_TC_IFACE`) and requires `CAP_NET_ADMIN`; default chaos runs use
  the unprivileged TCP proxy.

## 6. Daemon hardening and certificate rotation (W2/W3)

| Check | Status | Evidence |
|---|---|---|
| Config file is strict YAML with validation | Checked | `internal/daemon/config.go`: `yaml.Decoder.KnownFields(true)` rejects unknown fields; `Validate` rejects both/neither listener, unreadable or non-regular cert/key/CA paths, non-positive `lease_duration`/`drain_timeout`/`reload_interval`, invalid log level/format, bad listen addresses and negative placement bounds. `internal/daemon/config_test.go`, example `deploy/cambiumd.example.yaml`. |
| Daemon logs are structured and configurable | Checked | `internal/daemon/config.go:NewLogger`; no `fmt.Printf` in the daemon path; startup/drain/reload events use `log/slog` with fields (no cert or key bytes). |
| Graceful shutdown drains in-flight RPCs | Checked | `internal/controller/transport.go`: readiness flips to NOT_SERVING, `GracefulStop` runs for up to `DrainTimeout`, then `Stop` cancels survivors. `TestGracefulShutdownDrainsInFlightRPC`, `TestDrainTimeoutCancelsInFlightRPC` (`shutdown_test.go`). |
| gRPC and HTTP health/readiness | Checked | `internal/controller/health.go`: `grpc.health.v1.Health` for `""` and `cambium.v1.Cambium`, plus HTTP `/healthz` (200 while alive) and `/readyz` (200 ready, 503 draining). `TestGRPCHealthReflectsReadiness`, `TestHealthHTTPHandler`. Semantics in `docs/RUNBOOK.md`. |
| Server cert/key and client CA rotate without restart | Checked | `internal/controller/certreload.go`: files are polled/parsed as a bundle and swapped atomically; `GetConfigForClient` selects current material per handshake; failed reload keeps old material. `TestReloadableServerTLSRotatesWithoutRestart` proves new connections use the new cert/CA, old-CA connections are rejected and pre-rotation connections keep working. `TestReloadableTLSWatchDetectsFileChanges`, `TestReloadableTLSKeepsOldMaterialOnParseError`. |
| Client-side rotation | Checked | `ReloadableClientTLS` + `DialReloadableMutualTLS` load current client cert and server CA per new connection; `TestDialReloadableMutualTLSRotatesClientAndServer`. |
| Fuzzing covers the gRPC API and controller state machine | Checked | `internal/controller/fuzz_test.go`: arbitrary bytes into `Place`, `GrantLease`, `RenewLease`, `RevokeLease`, `SubmitResult`, `ReportState`, plus response decoding. Invariants include assignment count/host validity, non-negative reasons, lease/epoch fencing and idempotency. Locally run for 65s each (see `docs/STATUS.md`). |
| Fuzzing found an empty-host assignment bug | Fixed | `Controller.Place` now fills unadmissible assignments with `UnassignedHost` when the request has no hosts instead of returning zero host 0 (`controller.go`); regression seed `internal/controller/testdata/fuzz/FuzzPlaceEndpoint/9fd10f3ac1ce32b6`. |
| systemd and container hardening | Checked | `deploy/cambiumd.service` (dedicated user, `NoNewPrivileges`, empty capability set, read-only filesystem, syscall allow-list), root `Dockerfile` (static `CGO_ENABLED=0` binary, distroless non-root 65532), `.dockerignore`. |
| Multi-tenant threat model | Present | `docs/THREAT_MODEL.md`: assets, actors, trust boundaries, isolation assumptions, risks/mitigations, explicit risk acceptances. |
| Release image workflow | Present | `.github/workflows/release.yml` builds and pushes `ghcr.io/elcoosp/cambium` on `v*` tags using `GITHUB_TOKEN` and buildx (amd64 + arm64). |
