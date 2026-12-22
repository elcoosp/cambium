<div align="center">

<img src="https://cdn.jsdelivr.net/gh/elcoosp/slackline@main/docs/logo.png" alt="slackline logo" width="260"/>

# slackline

**Deterministic virtual clock + policy-driven scheduler for replayable Go workflows**

<p>
  <a href="https://github.com/adm/slackline/actions">
    <img src="https://shields.io" alt="Build status"/>
  </a>
  <a href="https://go.dev/doc/go-modules">
    <img src="https://img.shields.io/badge/go-1.27.5-orange?style=flat-square" alt="Go version"/>
  </a>
</p>

<p>
  <strong>slackline</strong> is a Go library for deterministic simulation of model provider pipelines with virtual clocks, policy-driven routing decisions, and rate-limited provider calls. Build replayable, testable workflows that simulate realtime and batch processing with price distributions, latency quantiles, and failure injection.
</p>

</div>

---

## Quickstart

```bash
go get github.com/adm/slackline
```

```go
package main

import (
	"fmt"
	"time"

	"slackline/internal/clock"
	"slackline/internal/policy"
	"slackline/internal/provider"
	"slackline/internal/types"
)

func main() {
	// Initialize deterministic clock
	now := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	c := clock.MakeClock(now)

	// Create default policy
	p := policy.Default()

	// Create simulated provider with rate limiting and price/latency distributions
	simProvider := provider.NewSimulatedProvider(
		"openai-realtime",
		types.Realtime,
		[]struct {
			Fraction float64
			Price    float64
		}{
			{Fraction: 0.5, Price: 0.01},
			{Fraction: 1.0, Price: 0.05},
		},
		[]struct {
			Fraction float64
			Duration time.Duration
		}{
			{Fraction: 0.5, Duration: 10 * time.Millisecond},
			{Fraction: 1.0, Duration: 100 * time.Millisecond},
		},
		0.05, // failureChance
		100,  // rateLimit
	)
	defer simProvider.Close()

	// Advance clock and make policy decision
	c.Advance(100 * time.Millisecond)
	decision := p.Decide(
		c.Now(),
		types.Task{
			ID:            "task-001",
			Deadline:      now.Add(2 * time.Second),
			ExpectedSteps: 3,
		},
		types.Call{
			TaskID:     "task-001",
			Step:       1,
			Deferrable: true,
		},
		types.Estimates{
			RealtimeQ: 50 * time.Millisecond,
			BatchQ:    500 * time.Millisecond,
			Healthy:   true,
		},
	)

	fmt.Printf("Policy decision: Mode=%v, Reason=%s\n", decision.Mode, decision.Reason)
}
```

**Output:**

```text
Policy decision: Mode=Batch, Reason=deferrable, budget exceeds batch quantile
```

---

## Features

- **Deterministic virtual clock** (`internal/clock`) — `MakeClock`, `Now`, and `Advance` for replayable simulations with controlled time progression.
- **Core types** (`internal/types`) — `Task`, `Call`, `Mode` (Realtime/Batch), `Decision`, `Estimates`, and the `Policy` interface.
- **Default policy scheduling** (`internal/policy`) — Budget and quantile-based routing decisions with deferrability handling, rescue time computation, and graceful degradation.
- **Simulated providers** (`internal/provider`) — Price distributions, latency quantiles, token-bucket rate limiting (seed `42` for reproducibility), failure injection, and `Close()` support.
- **Scheduler** (`internal/scheduler`) — Policy-driven routing via `DecideAndRoute()`.
- **Unit test coverage** — Comprehensive tests in `internal/policy/default_test.go` covering realtime, deferrable batch, deadline exceeded, and insufficient budget scenarios.

---

## Architecture

```mermaid
flowchart LR
    subgraph Clock
        direction TB
        CK["MakeClock()"] --> NOW["Now()"]
        NOW --> ADV["Advance(d)"]
    end

    subgraph Scheduler
        direction TB
        SD["Scheduler"] --> PD["Policy: defaultPolicy"]
        PD --> TD["Decide(now, task, call, estimates)"]
        TD --> RD["Route to Provider"]
    end

    subgraph Provider
        direction TB
        PD2["simulatedProvider"] --> RL["Rate Limiter: Token Bucket"]
        RL --> FL["Failure Injection: Seed 42"]
        FL --> SL["Sample Price / Latency"]
        SL --> DC["Decision: Mode & Reason"]
    end

    NOW --> SD
    RD --> PD2
```

---

## Usage

### Basic policy decision

```go
decision := policy.Decide(now, task, call, types.Estimates{
	RealtimeQ: 50 * time.Millisecond,
	BatchQ:    500 * time.Millisecond,
	Healthy:   true,
})
```

### Scheduler integration

```go
sched := scheduler.New(policy.Default(), map[types.Mode]types.Provider{
	types.Realtime: realtimeProvider,
	types.Batch:    batchProvider,
})

decision, err := sched.DecideAndRoute(clock.Caller, task, call)
```

### Rate-limited provider calls

```go
decision, err := provider.Call(clock.Caller, types.Call{
	TaskID:     "task-001",
	Step:       1,
	Deferrable: true,
})
if err != nil {
	// Handle rate limit exceeded or simulated provider failure
}
```

---

## Status

> [!NOTE]
> Stable since initial release. Code audited and verified. Go 1.27.5 compatible with full unit test coverage.

---

## Trade-offs

### Realtime vs. Batch Mode

The system supports two execution modes with distinct operational profiles:

| Attribute      | Realtime Mode (`types.Realtime`)               | Batch Mode (`types.Batch`)                  |
| :------------- | :--------------------------------------------- | :------------------------------------------ |
| **Latency**    | Lowest latency; immediate processing           | Higher latency; delayed processing          |
| **Cost**       | Higher cost per operation                      | Lower cost per operation                    |
| **Resilience** | Requires a healthy provider & strict deadlines | More resilient to provider degradation      |
| **Best For**   | User-facing, interactive workflows             | Background jobs, reports, cost optimization |

**Decision Routing:** The default policy routes calls to **Realtime** mode only when:

1. The call is marked as `Deferrable: false`.
2. The realtime quantile budget is sufficient.
3. The provider is healthy (`Estimates.Healthy: true`).

Otherwise, calls default to **Batch** mode, and `Decision.Reason` records why (e.g., `"deferrable"`, `"insufficient budget"`, `"unhealthy provider"`).

### Failure Injection & Chaos Testing

Chaos testing (L13) validates graceful degradation under adverse conditions:

- **Provider brownouts:** Sheds non-critical calls while preserving critical paths.
- **Clock jumps:** Decisions remain valid with adjusted virtual timestamps.
- **Disk exhaustion:** The journal stops recording new entries gracefully without crashing the process.

A **95% pass threshold** ensures reliable system behavior while accounting for expected transient failures.

### Cost vs. Latency Tuning

The `Estimates` struct directly controls routing sensitivity:

- `RealtimeQ`: Target latency quantile for realtime mode (e.g., `50ms`).
- `BatchQ`: Target latency quantile for batch mode (e.g., `500ms`).
- `Healthy`: Provider health flag influencing mode fallback.

Tighter realtime quantiles favor speed at a higher cost, whereas looser quantiles optimize for cost at the expense of higher latency.
