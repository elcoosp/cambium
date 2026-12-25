# Cambium runbook

Operational guide for `cambiumd`, the Cambium control-plane daemon. The daemon
is stateless: it persists nothing except its logs. Controller state (leases,
epochs, idempotent placement records, accepted results) lives in memory and is
rebuilt by executors calling `ReportState` after a restart.

## Configuration

`cambiumd` reads a strict YAML file with `--config`; unknown fields, bad
durations, missing addresses and unreadable certificate files fail startup
with a non-zero exit. Explicit flags override file values. See
[`deploy/cambiumd.example.yaml`](../deploy/cambiumd.example.yaml) for the full
schema.

Key fields:

| Field | Default | Meaning |
|---|---|---|
| `transport.listen` | — | Mutual-TLS TCP address. Mutually exclusive with `transport.unix_socket`. |
| `transport.unix_socket` | — | Linux `SO_PEERCRED` Unix socket path. |
| `transport.allowed_uid` | process uid | Peer uid accepted on the Unix socket. |
| `transport.tls.cert` / `key` / `client_ca` | — | PEM files for the mTLS listener. Required with `transport.listen`. |
| `transport.tls.reload_interval` | `5s` | Poll period for certificate/key/client-CA rotation. Must be positive. |
| `lease_duration` | `30s` | Default lease TTL when a caller sends zero. |
| `drain_timeout` | `15s` | Grace period for in-flight RPCs on shutdown. |
| `log.level` | `info` | `debug`, `info`, `warn`, `error`. |
| `log.format` | `json` | `json` (production) or `text`. |
| `health.listen` | disabled | HTTP address for `/healthz` and `/readyz`. |
| `controller.id` | `1` | Controller identifier used by executors. |
| `controller.max_placement_records` | `1024` | Bound on the idempotent-placement cache. |

Unknown fields are rejected at startup, so a typo cannot silently disable a
control.

## Health and readiness

* **gRPC health** (`grpc.health.v1.Health`): status for both the empty service
  name and `cambium.v1.Cambium` is `SERVING` once the listener is up and
  `NOT_SERVING` as soon as shutdown starts.
* **HTTP** on `health.listen` when configured:
  * `GET /healthz` returns `200 {"status":"ok"}` while the process is alive.
  * `GET /readyz` returns `200 {"status":"ready"}` before shutdown and
    `503 {"status":"draining"}` while in-flight RPCs drain. The endpoint shuts
    down after drain completes.

Kubernetes probes use the HTTP endpoint:

```yaml
livenessProbe:
  httpGet: { path: /healthz, port: 9090 }
  periodSeconds: 10
readinessProbe:
  httpGet: { path: /readyz, port: 9090 }
  periodSeconds: 2
  failureThreshold: 1
```

`/readyz` returning 503 during drain matches normal Kubernetes termination:
readiness fails, endpoints remove the pod, `terminationGracePeriodSeconds`
covers `drain_timeout`, then the process exits.

## Graceful shutdown

1. `SIGTERM` (systemd, Kubernetes) or `SIGINT` cancels the serve context.
2. Readiness flips to `NOT_SERVING` / HTTP 503.
3. The listener stops accepting new connections/RPCs; in-flight RPCs are
   allowed to finish for up to `drain_timeout`.
4. After the timeout remaining RPCs are cancelled and the process exits 0
   (`SIGINT` twice still terminates immediately via the OS default handler
   after the first stop callback is consumed by `signal.NotifyContext`).
5. The health HTTP server and certificate watcher stop.

Clients should treat shutdown errors as retryable and reuse their placement
`request_id` so a retried `Place` is idempotent.

For systemd, keep `TimeoutStopSec` above `drain_timeout` (unit default: 30s
with a 15s drain). For Kubernetes, set
`terminationGracePeriodSeconds` above `drain_timeout` plus a small margin.

## systemd operation

```bash
sudo useradd --system --home /var/lib/cambium --shell /usr/sbin/nologin cambium
sudo install -d -o root -g cambium -m 0750 /etc/cambium /etc/cambium/tls
sudo install -o root -g root -m 0644 deploy/cambiumd.example.yaml /etc/cambium/cambiumd.yaml
sudo install -o root -g cambium -m 0640 server.crt server.key clients-ca.crt /etc/cambium/tls/
sudo install -o root -g root -m 0644 deploy/cambiumd.service /etc/systemd/system/cambiumd.service
sudo systemctl daemon-reload
sudo systemctl enable --now cambiumd
```

The unit runs as `cambium`, keeps the filesystem read-only except
`/var/lib/cambium` and `/run/cambium`, drops all capabilities, denies new
privileges, private `/tmp`, no home access, a system-call allow-list and a
closed device policy. If you need a privileged port, front the daemon with a
reverse proxy or a socket unit rather than adding `CAP_NET_BIND_SERVICE`.
`/etc/cambium/cambiumd.env` is optional (`EnvironmentFile=-`).

Useful commands:

```bash
systemctl status cambiumd
journalctl -u cambiumd -f
systemctl reload cambiumd   # not configured; rotation happens by polling files
systemctl restart cambiumd
```

Check the daemon's probe endpoint from the host:

```bash
curl -sf http://127.0.0.1:9090/healthz
curl -sf http://127.0.0.1:9090/readyz
```

## Container operation

The root `Dockerfile` builds a static (`CGO_ENABLED=0`) binary in a
`golang:1.27.5` stage and copies it into `gcr.io/distroless/static-debian12:nonroot`
(uid/gid 65532). There is no shell and no package manager in the final image.

```bash
docker build -t cambiumd:dev .
docker run --rm -p 7443:7443 -p 127.0.0.1:9090:9090 \
  -v /etc/cambium:/etc/cambium:ro \
  cambiumd:dev --config /etc/cambium/cambiumd.yaml
```

Mount `/etc/cambium/cambiumd.yaml` and the TLS directory read-only (rotation
only reads files, so a read-only mount works when the host replaces files).
Certificates and keys must be readable by uid 65532. Keep the root filesystem
read-only and drop capabilities:

```bash
docker run --read-only --cap-drop=ALL --security-opt=no-new-privileges \
  -v /etc/cambium:/etc/cambium:ro cambiumd:dev
```

The image exposes 7443 (mTLS) and 9090 (health). Do not publish the health
port beyond localhost or the cluster network without access control; it
reveals only readiness, but there is no reason to expose it broadly.

## Certificate rotation without restart

The server reloads `transport.tls.cert`, `transport.tls.key` and
`transport.tls.client_ca` every `reload_interval`. Every new TLS handshake uses
the latest successfully parsed bundle; existing connections keep working with
the material they negotiated. No listener restart, no dropped connections.

Safe procedure:

1. Have the new CA and server certificate ready. Prefer a CA bundle that
   contains both the old and new client CAs while clients migrate:
   `cat old-ca.pem new-ca.pem > clients-ca.crt.new`.
2. Write each new file in the same directory and rename atomically
   (`write temp`, `fsync`, `rename`) so the reloader never observes a partial
   PEM. Never edit a file in place.
3. The reloader parses all three files together. If one is invalid, the
   previous bundle stays active and an error is logged:
   `server TLS reload failed; keeping previous material`.
4. New connections verify against the new material immediately; verify with a
   client holding the new CA, then issue new client certificates. Existing
   clients continue over their open connections, and will need a new
   connection to pick up the new CA.
5. After all clients migrated, switch `client_ca` to the new CA only and let
   the reloader pick it up.

The reloader watches file contents, not timestamps, so a rewrite with the same
content is ignored and a permissions-only change needs no reload.

### Client-side rotation

Libraries use `controller.NewReloadableClientTLS` +
`controller.DialReloadableMutualTLS` (or call `Reload` and build a new
`ClientTLSConfig`). New connections load the latest client certificate and
server CA; a `Watch` method provides the same polling loop. The daemon itself
is the server; this support is for executors and tools embedded in Go
processes.

## Capacity planning

`cambiumd` is a control-plane process: CPU cost is placement math per batch,
memory is dominated by in-flight request buffers and controller maps.

* **Request memory**: one gRPC message is capped at 8 MiB
  (`controller.MaxMessageBytes`) for both receive and send. Concurrent calls
  each hold at most a decoded request and response. Size the container memory
  limit to `(expected concurrent Place calls × decoded batch size) + steady
  state`.
* **Idempotency cache**: `controller.max_placement_records` bounds stored
  placements. Each entry keeps one assignment slice. At 1024 records with
  1000-sandbox batches (~40 bytes per assignment) that is on the order of
  40 MB; lower the bound if clients send large batches, or lower batch sizes.
  Eviction is FIFO and evicted IDs perform a fresh placement on replay.
* **Leases and reports**: active leases, accepted results and reported
  running sandboxes grow with the number of distinct sandbox IDs in an epoch.
  They are cleared on lease expiry/revocation where applicable, on
  `StartEpoch`, and on restart. Plan for an upper bound on concurrently
  leased sandboxes and recycle the controller (restart and reconnect
  executors) between large test campaigns.
* **Connections**: one file descriptor per gRPC connection and per health
  connection. The systemd unit raises `LimitNOFILE` to 65536.
* **Go runtime**: set `GOMEMLIMIT` (for example `768MiB` in a 1 GiB
  container) to keep the heap near the container limit under bursty load.
* **Health endpoint**: cheap (atomic reads). Scrape it locally or via the
  cluster network, not from untrusted networks.

Tuning knobs:

| Knob | Guidance |
|---|---|
| `controller.max_placement_records` | Bound memory; 1024 is fine for small batches. Lower for high-fanout clients. |
| `lease_duration` | Upper bound on how long a dead executor can hold a sandbox before fencing. Shorter means faster recovery, more heartbeats/renewals. |
| `drain_timeout` | At least the longest expected unary RPC plus client retry slack; keep below `TimeoutStopSec` / `terminationGracePeriodSeconds`. |
| `transport.tls.reload_interval` | 5s is a good balance between rotation speed and file reads; 1s if rotations must be prompt. |
| `log.level` | `info` in production; `debug` only while diagnosing. Placement hot path does not log per request. |

## Failure modes

| Symptom | Cause and behaviour | Action |
|---|---|---|
| Process exits at startup with `config:` error | Missing/malformed config, unknown field, bad duration, unreadable cert file, both/neither listener. Exits 1 before binding. | Fix config; `systemctl status` shows the message. |
| `transport.tls` file unreadable during rotation | Old certificate/CA stays active; error logged. | Fix the file (write valid PEM); next poll retries automatically. |
| Certificates expire | TLS handshakes fail with certificate errors; listener stays up and `/readyz` stays 200 because the process is healthy. | Renew and replace files; watch `NotAfter` out-of-band. |
| `/readyz` returns 503 before shutdown | Not ready yet at startup or draining. Check whether the process just started or received SIGTERM. | Wait for readiness or inspect shutdown logs. |
| Startup fails with `listen: address already in use` | Another daemon or stale socket. | Stop the other process; for Unix sockets a stale socket file is removed before bind. |
| All RPCs fail with `Unavailable` during shutdown | Drain window ended and `srv.Stop()` cancelled in-flight calls. | Clients retry idempotently; set drain timeout to fit client deadlines. |
| Controller restarted and executors get `FailedPrecondition` | Epoch reset after restart; results from the previous epoch are fenced. | Executors call `ReportState` and place/renew fresh leases. |
| Idempotent replay returns a different placement after restart | The in-memory placement cache is intentionally not persisted. | Clients should treat restart as a new controller instance and reuse request IDs only within its lifetime. |
| Memory grows | Large batches × placement records, or many distinct sandbox IDs with active leases. | Lower bounds, restart the daemon between campaigns, set `GOMEMLIMIT`. |
| `drain timeout exceeded; cancelling in-flight RPCs` warning | A request outlived `drain_timeout`. | Check the client deadline; raise `drain_timeout` only if justified. |

## Logs

Structured logs go to stderr with `level`, `msg`, `time` and structured fields
(no certificate contents, key material, or lease payloads). Level is
configurable; `text` is convenient interactively. In systemd use
`journalctl -u cambiumd -o cat` or parse JSON with `jq`.

## Security

See [`docs/SECURITY.md`](SECURITY.md) for the checklist and
[`docs/THREAT_MODEL.md`](THREAT_MODEL.md) for the multi-tenant threat model.
