# Cambium threat model: multi-tenant deployment

This document describes the assets, trust boundaries, tenant isolation
assumptions and residual risks when one `cambiumd` instance and its executors
serve more than one tenant. It is scoped to the controller daemon, its
authentication transports, certificate rotation, the executor and the
content-addressed layer store as they exist today. `internal/placement`,
`internal/eviction`, `internal/model` and `internal/trace` are pure policy
libraries with no I/O, credentials or network surface.

## Assets

| Asset | Where it lives | Why it matters |
|---|---|---|
| Tenant workload code and build state | Executor workspace, layer store | Confidentiality and integrity of arbitrary repository content. |
| Layer blobs | Executor cache / origin store (`internal/layerstore`) | Content-addressed; corruption or substitution changes what is built. |
| Controller state (leases, epochs, placements, accepted results) | `cambiumd` memory | Fencing correctness; forged or lost state lets a stale executor act. |
| Server private key and certificate | Files under `transport.tls.*` | Identity of the control plane; compromise allows impersonation. |
| Client CA bundle and client private keys | Operator PKI / executor hosts | Authentication of executors. |
| Placement request metadata (cluster views, batch IDs) | gRPC messages and logs | Reveals infrastructure topology and tenant activity patterns. |
| Host resources (CPU, memory, disk, network) | Executor hosts | Availability and fair sharing across tenants. |

## Actors

* **Tenant / workload author**: supplies code and sandbox requests, normally
  through an executor or a trusted orchestrator.
* **Executor**: authenticated gRPC client (mTLS client certificate or
  same-UID Unix peer) that runs sandbox processes and reports state.
* **Operator**: writes the config, certificates and unit/container runtime
  options; has local root-equivalent power over the host.
* **Network attacker**: can observe or inject traffic on paths not covered by
  mTLS.
* **Compromised peer**: an authenticated executor, tenant workload process, or
  co-located tenant that attempts privilege escalation or denial of service.

## Trust boundaries

```
 tenant code ──▶ executor process (cgroups/RLIMITs/process group)
                     │ authenticated gRPC (mTLS or SO_PEERCRED UDS)
                     ▼
                  cambiumd (events, leases, epochs, placement cache)
                     │
                     ▼
                  layer store (SHA-256 verified, digest paths)
```

1. **Network / transport boundary (mTLS).** Only TLS 1.3, client certificates
   required and verified against `client_ca`. Server certificate and client CA
   rotate without restart (`docs/SECURITY.md`, `internal/controller/certreload.go`).
2. **Local IPC boundary (Unix socket).** `SO_PEERCRED` checks the peer uid;
   socket mode is 0600. Anyone able to run as the allowed uid is inside the
   trust domain.
3. **Controller API boundary.** One authenticated identity equals one
   trusted control-plane caller. There is no per-tenant authorization in the
   API.
4. **Executor boundary.** Process group kill, environment whitelist, RLIMITs
   and Linux cgroup v2 limits. No PID/mount/user namespace and no seccomp.
5. **Layer store boundary.** SHA-256 is recomputed on read and write; digest
   paths are validated; temp files are invisible; pins and quotas are enforced.
6. **Workspace boundary.** Linux overlayfs fork where available, documented
   copy fallback otherwise.

## Tenant isolation assumptions

The model assumes all of the following. If any does not hold, the residual
risks grow and the deployment should not be considered multi-tenant safe.

1. Each tenant gets its own client certificate (or a distinct allowed uid on
   the Unix transport) and certificates are issued by an operator-controlled
   CA. The CA does not issue to tenants themselves.
2. One `cambiumd` instance, or each executors' host, is operated within a
   single security domain per CA. Sharing one CA across mutually untrusted
   tenants means every tenant can call every controller RPC as any executor.
3. Executor commands are trusted binaries or are already isolated by a
   container runtime. The executor's cgroup/RLIMIT/process-group controls are
   resource accounting and best-effort containment, not a security sandbox
   for hostile code.
4. Tenants do not share an OS user on an executor host when they must not
   read each other's files; `internal/workspace` isolation is a filesystem
   fork mechanism, not a DAC bypass.
5. The controller's state directory, config and TLS key files are readable
   only by the daemon user/group; the systemd unit and container example
   enforce this.
6. The layer origin and peer transfer endpoints are reached over an
   authenticated or trusted network path; layer digests are verified on
   receipt, but availability depends on the origin.

## Risks and mitigations

| # | Risk | Mitigation in this tree | Residual |
|---|---|---|---|
| 1 | Network attacker steals or alters control-plane traffic | TLS 1.3 mutual auth, 8 MiB message caps, server cert + client CA rotation. | Traffic metadata (sizes, timing) is visible to a network observer. |
| 2 | Unauthenticated client calls `Place`/`GrantLease` | mTLS `RequireAndVerifyClientCert`; Unix peer uid checks; no plaintext listener exists. | A stolen client key is indistinguishable from the executor until CA/client rotation. |
| 3 | Stale or replayed result accepted | Epoch and lease-holder fencing (`SubmitResult`); leases expire on an injected clock; revocation bumps epoch; one result per sandbox. | No durable replay protection across restart; controller state is rebuilt from reports. |
| 4 | Compromised executor manipulates other tenants' sandboxes | None at the API layer: any authenticated caller can request leases or results for any sandbox ID. | **Risk-accepted** (see below). |
| 5 | Hostile tenant code escapes its process | argv-only execution, env whitelist, RLIMITs, cgroup v2 caps, process-group kill; Linux overlayfs workspace. | **Risk-accepted**: no namespaces/seccomp; use a container runtime for untrusted code. |
| 6 | Layer substitution or cache poisoning | SHA-256 recomputed on every read/write; digest path validation; atomic durable writes; quota + pins. | A SHA-256 collision (infeasible); malicious origin can serve unavailable layers. |
| 7 | Resource exhaustion by large messages or batches | 8 MiB gRPC cap; FIFO-bounded placement record table; bounded admission queue; bounded executor output; transfer `MaxBytes`. | Active lease/accepted-result maps grow with distinct sandbox IDs in an epoch (**risk-accepted**, see below). |
| 8 | Certificate expiry or bad rotation breaks availability | Reloader parses all three PEM files atomically; invalid bundle keeps old material and logs an error. | Expired active cert is not detected by `/readyz`; monitor `NotAfter` out-of-band. |
| 9 | Config/typo weakens security silently | Strict YAML decoding rejects unknown fields; validation rejects missing/mutually-exclusive listeners, unreadable cert paths, non-positive timeouts, bad log settings. | Config file permissions are operator-owned. |
| 10 | Secret leakage through logs | slog structured logs contain paths/addresses/uid only; no cert/key bytes, env values or lease payloads. | Error strings from `os` may include file paths (not contents). |
| 11 | Supply-chain compromise | Pinned Go toolchain and tools, `govulncheck` + `gosec` on the daemon surface, SBOM in CI, pinned container base images, distroless. | Base image digest is not pinned; image rebuilds may pull a newer tag. |
| 12 | Co-tenant CPU/memory side-channels (noisy neighbour) | Placement prices contention and eviction; executor cgroup v2 limits where available. | **Risk-accepted**: microarchitectural side channels and cache timing are out of scope. |
| 13 | Loss of controller state / restart storm | State is rebuilt from `ReportState`; epoch fences old results; idempotent placement cache is intentionally ephemeral. | Restart loses idempotency records; clients must retry with awareness of the new controller instance. |
| 14 | Tool or probe endpoint exposure | `/healthz` and `/readyz` return only readiness; documented to bind localhost/cluster network. | No authentication on the health port; restrict it at the network layer. |

## Explicit risk acceptances

1. **No per-caller authorization.** All authenticated callers are treated as
   one trusted control-plane identity. The epoch/lease checks fence stale or
   mismatched results regardless of caller, but an authenticated executor can
   grant or revoke leases for any sandbox ID. Accepted for single-tenant /
   trusted-fleet deployments; multi-tenant isolation must come from the
   transport credentials and executor boundary. Owner: control-plane
   maintainers. Revisit when multi-tenant authorization is scheduled.
2. **Executor is not a sandbox.** cgroups, RLIMITs, env whitelist and
   process-group kill limit resource use and accidental spread, not a
   determined attacker. Untrusted tenant code must run behind a container
   runtime or VM. Accepted by design and documented in `docs/SECURITY.md`.
3. **Ephemeral controller state.** Leases, epochs and idempotency records are
   not persisted. On restart executors re-report and the epoch advances. A
   client that retries across a restart may receive a fresh placement for the
   same request ID. Accepted because the controller is a control plane, not a
   system of record.
4. **Unbounded per-epoch lease/result maps.** Memory grows with distinct
   sandbox IDs that are reported or granted in one epoch. `max_placement_records`
   and message caps bound other structures. Operators bound concurrency and
   restart between large campaigns; see `docs/RUNBOOK.md` capacity planning.
5. **No audit log beyond application logs.** Structured logs record lifecycle
   events, not per-RPC audit records. Deployments needing attribution should
   ship logs to an append-only sink or front the daemon with an audited
   proxy.
6. **Health endpoint has no auth.** It exposes only `ok`/`ready`/`draining`
   and should be bound to localhost or the cluster network.

## Out of scope

Memory snapshotting, microVM isolation, page sharing, Kubernetes policy
enforcement, per-tenant placement quotas, hardware side-channel defence, and
the internal policy libraries' determinism guarantees (covered by their own
tests and invariants).
