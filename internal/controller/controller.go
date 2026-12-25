// Package controller implements the Cambium control plane: batch placement,
// leases with monotonic-clock expiry, epochs that fence stale results,
// idempotent placement by request ID, and state rebuild from executor reports.
package controller

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/elcoosp/cambium/internal/clock"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

// Sentinel errors returned by Controller operations.
var (
	// ErrStaleEpoch is returned when a result does not belong to the current
	// epoch or an active lease's executor.
	ErrStaleEpoch = errors.New("controller: stale epoch result")
	// ErrLeaseNotFound is returned when no active lease exists for a sandbox.
	ErrLeaseNotFound = errors.New("controller: lease not found")
	// ErrLeaseExpired is returned when renewing an expired or unknown lease.
	ErrLeaseExpired = errors.New("controller: lease expired")
	// ErrAlreadyAccepted is returned when a sandbox already has an accepted result.
	ErrAlreadyAccepted = errors.New("controller: result already accepted")
	// ErrEmptyRequestID is returned when Place is called without a request ID.
	ErrEmptyRequestID = errors.New("controller: empty request id")
)

// DefaultMaxPlacementRecords bounds the idempotency table. When it overflows,
// the least-recently-inserted request ID is evicted; repeating an evicted ID
// performs a fresh placement.
const DefaultMaxPlacementRecords = 1024

// Options configures a Controller.
type Options struct {
	// ID uniquely identifies the controller.
	ID uint32
	// LeaseDuration is the default lease TTL when a caller passes zero.
	LeaseDuration time.Duration
	// Placer assigns sandboxes to hosts.
	Placer *placement.Placer
	// Clock is the injected time source. Nil uses clock.Real{}.
	Clock clock.Clock
	// MaxPlacementRecords bounds the idempotency table (0 uses the default).
	MaxPlacementRecords int
}

// Lease is an active grant of a sandbox to an executor under an epoch.
type Lease struct {
	SandboxID  model.SandboxID
	ExecutorID uint32
	Epoch      uint64
	ExpiresAt  time.Time
}

// ReportedSandbox is one running sandbox in an executor report.
type ReportedSandbox struct {
	SandboxID model.SandboxID
	Parent    model.SandboxID
	Host      uint32
	Demand    model.Resources
	ExpiresAt time.Time
}

// ExecutorReport is the state an executor reports after a controller restart.
type ExecutorReport struct {
	ExecutorID uint32
	Epoch      uint64
	Running    []ReportedSandbox
}

type executorState struct {
	epoch   uint64
	running map[model.SandboxID]model.RunningSandbox
}

// Controller manages sandbox placement, leases, epochs and accepted results.
// It is safe for concurrent use.
type Controller struct {
	id            uint32
	clock         clock.Clock
	leaseDuration time.Duration
	placer        *placement.Placer
	maxPlacements int

	mu             sync.Mutex
	epoch          uint64
	leases         map[model.SandboxID]Lease
	results        map[model.SandboxID]model.AcceptedResult
	placements     map[string][]model.Assignment
	placementOrder []string
	executors      map[uint32]executorState
}

// New creates a Controller from opts.
func New(opts Options) (*Controller, error) {
	if opts.LeaseDuration < 0 {
		return nil, errors.New("controller: negative lease duration")
	}
	if opts.MaxPlacementRecords < 0 {
		return nil, errors.New("controller: negative placement record bound")
	}
	clk := opts.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	maxRecords := opts.MaxPlacementRecords
	if maxRecords == 0 {
		maxRecords = DefaultMaxPlacementRecords
	}
	return &Controller{
		id:            opts.ID,
		clock:         clk,
		leaseDuration: opts.LeaseDuration,
		placer:        opts.Placer,
		maxPlacements: maxRecords,
		leases:        make(map[model.SandboxID]Lease),
		results:       make(map[model.SandboxID]model.AcceptedResult),
		placements:    make(map[string][]model.Assignment),
		executors:     make(map[uint32]executorState),
	}, nil
}

// ID returns the controller ID.
func (c *Controller) ID() uint32 { return c.id }

// StartEpoch advances the global epoch and fences every old lease, so results
// submitted under earlier epochs are rejected.
func (c *Controller) StartEpoch() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.leases = make(map[model.SandboxID]Lease)
	for id, st := range c.executors {
		st.running = make(map[model.SandboxID]model.RunningSandbox)
		c.executors[id] = st
	}
	return c.epoch
}

// Epoch returns the current epoch, expiring stale leases first.
func (c *Controller) Epoch() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	return c.epoch
}

// Place assigns a batch to hosts. Placements are idempotent by requestID: a
// repeated request returns the original assignments without recomputing.
func (c *Controller) Place(ctx context.Context, requestID string, view *model.Cluster, batch []model.Sandbox) ([]model.Assignment, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if requestID == "" {
		return nil, ErrEmptyRequestID
	}
	if view == nil {
		return nil, errors.New("controller: nil cluster")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cached, ok := c.placements[requestID]; ok {
		return append([]model.Assignment(nil), cached...), nil
	}
	if c.placer == nil {
		return nil, errors.New("controller: nil placer")
	}
	out := c.placer.Place(view, batch, make([]model.Assignment, len(batch)))
	if len(view.Hosts) == 0 {
		// Placer returns the preallocated slice untouched when there are no
		// hosts; fill it so unadmissible sandboxes get UnassignedHost.
		for i, sb := range batch {
			out[i] = model.Assignment{Sandbox: sb.ID, Host: model.UnassignedHost}
		}
	}
	if out == nil {
		out = []model.Assignment{}
	}
	c.placements[requestID] = append([]model.Assignment(nil), out...)
	c.placementOrder = append(c.placementOrder, requestID)
	if len(c.placementOrder) > c.maxPlacements {
		oldest := c.placementOrder[0]
		c.placementOrder = c.placementOrder[1:]
		delete(c.placements, oldest)
	}
	return out, nil
}

// GrantLease grants or renews a lease for a sandbox on an executor. A fresh
// lease gets the current epoch; replacing an active lease from a different
// executor or after expiry advances the epoch and fences older results.
func (c *Controller) GrantLease(sandboxID model.SandboxID, executorID uint32, ttl time.Duration) (Lease, error) {
	if ttl <= 0 {
		ttl = c.leaseDuration
	}
	if ttl <= 0 {
		return Lease{}, errors.New("controller: non-positive lease duration")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	if c.epoch == 0 {
		c.epoch = 1
	}
	if existing, ok := c.leases[sandboxID]; ok {
		if existing.ExecutorID == executorID {
			existing.ExpiresAt = c.clock.Now().Add(ttl)
			c.leases[sandboxID] = existing
			return existing, nil
		}
		c.epoch++
	}
	lease := Lease{
		SandboxID:  sandboxID,
		ExecutorID: executorID,
		Epoch:      c.epoch,
		ExpiresAt:  c.clock.Now().Add(ttl),
	}
	c.leases[sandboxID] = lease
	return lease, nil
}

// RenewLease extends an active lease held by executorID.
func (c *Controller) RenewLease(sandboxID model.SandboxID, executorID uint32, ttl time.Duration) (Lease, error) {
	if ttl <= 0 {
		ttl = c.leaseDuration
	}
	if ttl <= 0 {
		return Lease{}, errors.New("controller: non-positive lease duration")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	lease, ok := c.leases[sandboxID]
	if !ok || lease.ExecutorID != executorID {
		return Lease{}, fmt.Errorf("%w: sandbox %d", ErrLeaseExpired, sandboxID)
	}
	lease.ExpiresAt = c.clock.Now().Add(ttl)
	c.leases[sandboxID] = lease
	return lease, nil
}

// RevokeLease removes a lease and fences its epoch.
func (c *Controller) RevokeLease(sandboxID model.SandboxID, executorID uint32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	lease, ok := c.leases[sandboxID]
	if !ok || lease.ExecutorID != executorID {
		return fmt.Errorf("%w: sandbox %d", ErrLeaseNotFound, sandboxID)
	}
	delete(c.leases, sandboxID)
	c.epoch++
	c.removeRunningLocked(sandboxID)
	return nil
}

// SubmitResult accepts a result only when its epoch is current and matches an
// active lease held by executorID. Stale or unknown epochs return ErrStaleEpoch.
func (c *Controller) SubmitResult(sandboxID model.SandboxID, executorID uint32, epoch uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	lease, ok := c.leases[sandboxID]
	if !ok || lease.ExecutorID != executorID || lease.Epoch != epoch || epoch != c.epoch {
		return fmt.Errorf("%w: sandbox %d executor %d epoch %d (current %d)", ErrStaleEpoch, sandboxID, executorID, epoch, c.epoch)
	}
	if _, dup := c.results[sandboxID]; dup {
		return fmt.Errorf("%w: sandbox %d", ErrAlreadyAccepted, sandboxID)
	}
	c.results[sandboxID] = model.AcceptedResult{Sandbox: sandboxID, Epoch: epoch}
	return nil
}

// ReportState rebuilds controller state from an executor's live report. An
// executor with a newer epoch advances the controller epoch; reported
// sandboxes with unexpired leases are restored so a restarted controller can
// validate results again.
func (c *Controller) ReportState(report ExecutorReport) (epoch uint64, restored int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if report.Epoch > c.epoch {
		c.epoch = report.Epoch
	}
	if c.epoch == 0 {
		c.epoch = 1
	}
	now := c.clock.Now()
	st := executorState{epoch: report.Epoch, running: make(map[model.SandboxID]model.RunningSandbox)}
	for _, rs := range report.Running {
		if rs.SandboxID == 0 {
			return 0, 0, errors.New("controller: reported sandbox with zero id")
		}
		if rs.Demand.MilliCPU < 0 || rs.Demand.MemBytes < 0 {
			return 0, 0, fmt.Errorf("controller: reported sandbox %d has negative demand", rs.SandboxID)
		}
		if !rs.ExpiresAt.After(now) {
			continue
		}
		sb := model.Sandbox{ID: rs.SandboxID, Parent: rs.Parent, Demand: rs.Demand}
		st.running[rs.SandboxID] = model.RunningSandbox{Sandbox: sb, Host: rs.Host}
		leaseEpoch := report.Epoch
		if leaseEpoch == 0 {
			leaseEpoch = c.epoch
		}
		c.leases[rs.SandboxID] = Lease{
			SandboxID:  rs.SandboxID,
			ExecutorID: report.ExecutorID,
			Epoch:      leaseEpoch,
			ExpiresAt:  rs.ExpiresAt,
		}
		restored++
	}
	c.executors[report.ExecutorID] = st
	return c.epoch, restored, nil
}

// Leases returns active leases sorted by sandbox ID after expiring overdue ones.
func (c *Controller) Leases() []Lease {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	out := make([]Lease, 0, len(c.leases))
	for _, l := range c.leases {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SandboxID < out[j].SandboxID })
	return out
}

// Running returns the sandboxes reported running by executors, sorted by
// sandbox ID then host.
func (c *Controller) Running() []model.RunningSandbox {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	out := make([]model.RunningSandbox, 0)
	for _, st := range c.executors {
		for _, rs := range st.running {
			out = append(out, rs)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sandbox.ID != out[j].Sandbox.ID {
			return out[i].Sandbox.ID < out[j].Sandbox.ID
		}
		return out[i].Host < out[j].Host
	})
	return out
}

// AcceptedResults returns accepted results sorted by sandbox ID.
func (c *Controller) AcceptedResults() []model.AcceptedResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]model.AcceptedResult, 0, len(c.results))
	for _, r := range c.results {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sandbox < out[j].Sandbox })
	return out
}

// expireLocked drops overdue leases and advances the epoch when any expired,
// fencing results submitted under the expired lease.
func (c *Controller) expireLocked() {
	now := c.clock.Now()
	expired := false
	for sb, lease := range c.leases {
		if !now.Before(lease.ExpiresAt) {
			delete(c.leases, sb)
			c.removeRunningLocked(sb)
			expired = true
		}
	}
	if expired {
		c.epoch++
	}
}

func (c *Controller) removeRunningLocked(sandboxID model.SandboxID) {
	for id, st := range c.executors {
		delete(st.running, sandboxID)
		c.executors[id] = st
	}
}
