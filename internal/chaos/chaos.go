// Package chaos injects real failures into Cambium components and checks that
// invariants I1-I3 hold afterwards. Failures are seeded: the same (seed,
// failure type) pair replays the same target selection, parameters and outcome
// signature.
package chaos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"github.com/elcoosp/cambium/internal/clock"
	"github.com/elcoosp/cambium/internal/controller"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

// FailureType is the kind of failure injected into a run.
type FailureType string

// Injectable failure types.
const (
	// FailureKill sends SIGKILL to a real executor process group.
	FailureKill FailureType = "kill"
	// FailureSIGSTOP freezes a real executor process group until its lease expires.
	FailureSIGSTOP FailureType = "sigstop"
	// FailurePartition blocks traffic through a real TCP proxy.
	FailurePartition FailureType = "partition"
	// FailureDiskFull exhausts a real layer store quota.
	FailureDiskFull FailureType = "disk-full"
)

// AllFailures lists every failure type in deterministic order.
var AllFailures = []FailureType{FailureKill, FailureSIGSTOP, FailurePartition, FailureDiskFull}

// ErrUnknownFailure is returned for a failure type that is not injectable.
var ErrUnknownFailure = errors.New("chaos: unknown failure type")

// Valid reports whether f is an injectable failure type.
func (f FailureType) Valid() bool {
	for _, known := range AllFailures {
		if f == known {
			return true
		}
	}
	return false
}

func failureIndex(f FailureType) int64 {
	for i, known := range AllFailures {
		if f == known {
			return int64(i)
		}
	}
	return -1
}

// Result is the outcome of one seeded chaos run.
type Result struct {
	Seed      int64
	Failure   FailureType
	Passed    bool
	Err       error
	Signature string
}

// Error returns a printable failure description, or "" when the run passed.
func (r Result) Error() string {
	if r.Err == nil {
		return ""
	}
	return r.Err.Error()
}

type scenario struct {
	seed    int64
	failure FailureType
	rng     *rand.Rand
	root    string

	hosts   []model.Host
	running []model.RunningSandbox
	ctrl    *controller.Controller
	clk     *clock.Fake
	epoch   uint64
	target  model.SandboxID
}

func seedFor(seed int64, failure FailureType) int64 {
	// Mix the failure type into the RNG seed so (seed, type) fully determines
	// the run while different failure types do not share draws.
	return seed*1_000_003 + (failureIndex(failure)+1)*7919
}

func newScenario(seed int64, failure FailureType) (*scenario, error) {
	if !failure.Valid() {
		return nil, fmt.Errorf("%w: %q", ErrUnknownFailure, failure)
	}
	root, err := os.MkdirTemp("", "cambium-chaos-")
	if err != nil {
		return nil, fmt.Errorf("chaos: temp root: %w", err)
	}
	tr := trace.Generate(trace.DefaultConfig(seed, 2, 2))
	layers := make(map[model.LayerID]model.Layer, len(tr.Sandboxes)*2)
	batch := make([]model.Sandbox, 0, 4)
	for _, tsb := range tr.Sandboxes {
		if len(batch) == 4 {
			break
		}
		sb := model.Sandbox{
			ID:     model.SandboxID(tsb.ID),
			Parent: model.SandboxID(tsb.Parent),
			Demand: model.Resources{MilliCPU: tsb.Demand.MilliCPU, MemBytes: tsb.Demand.MemBytes},
		}
		for _, l := range tsb.Layers {
			raw, derr := hex.DecodeString(l.ID)
			if derr != nil || len(raw) != len(model.LayerID{}) {
				_ = os.RemoveAll(root)
				return nil, fmt.Errorf("chaos: bad generated layer id %q", l.ID)
			}
			var id model.LayerID
			copy(id[:], raw)
			sb.Layers = append(sb.Layers, id)
			layers[id] = model.Layer{ID: id, Bytes: l.Bytes}
		}
		batch = append(batch, sb)
	}
	if len(batch) < 2 {
		_ = os.RemoveAll(root)
		return nil, errors.New("chaos: generated trace too small")
	}

	s := &scenario{
		seed:    seed,
		failure: failure,
		rng:     rand.New(rand.NewSource(seedFor(seed, failure))), //nolint:gosec // seeded chaos determinism
		root:    root,
		clk:     clock.NewFake(time.Unix(1_700_000_000, 0)),
	}
	s.hosts = make([]model.Host, 3)
	for i := range s.hosts {
		h := model.Host{
			ID:         uint32(i),
			Capacity:   model.Resources{MilliCPU: 1000, MemBytes: 16 << 20},
			Free:       model.Resources{MilliCPU: 1000, MemBytes: 16 << 20},
			Cached:     map[model.LayerID]struct{}{},
			Pinned:     map[model.LayerID]struct{}{},
			LinkBytes:  1 << 30,
			CacheBytes: 1 << 30,
		}
		for id := range layers {
			if s.rng.Intn(2) == 0 {
				h.Cached[id] = struct{}{}
			}
		}
		s.hosts[i] = h
	}
	placer := placement.NewPlacer(1<<30, map[string]int64{placement.StageCompile: 150})
	ctrl, err := controller.New(controller.Options{
		ID:            1,
		LeaseDuration: 30 * time.Second,
		Placer:        placer,
		Clock:         s.clk,
	})
	if err != nil {
		_ = os.RemoveAll(root)
		return nil, fmt.Errorf("chaos: controller: %w", err)
	}
	s.ctrl = ctrl

	view := &model.Cluster{Hosts: s.hosts, Layers: layers}
	assignments := placer.Place(view, batch, make([]model.Assignment, len(batch)))
	for i, a := range assignments {
		if a.Host == model.UnassignedHost {
			_ = os.RemoveAll(root)
			return nil, fmt.Errorf("chaos: sandbox %d unassigned", batch[i].ID)
		}
		h, ok := s.host(a.Host)
		if !ok {
			_ = os.RemoveAll(root)
			return nil, fmt.Errorf("chaos: placer chose unknown host %d", a.Host)
		}
		s.commitLocked(h, batch[i])
	}
	if len(s.running) < 2 {
		_ = os.RemoveAll(root)
		return nil, errors.New("chaos: fewer than two running sandboxes")
	}
	report := controller.ExecutorReport{ExecutorID: 1}
	for _, rs := range s.running {
		report.Running = append(report.Running, controller.ReportedSandbox{
			SandboxID: rs.Sandbox.ID,
			Parent:    rs.Sandbox.Parent,
			Host:      rs.Host,
			Demand:    rs.Sandbox.Demand,
			ExpiresAt: s.clk.Now().Add(30 * time.Second),
		})
	}
	epoch, _, err := s.ctrl.ReportState(report)
	if err != nil {
		_ = os.RemoveAll(root)
		return nil, fmt.Errorf("chaos: report state: %w", err)
	}
	s.epoch = epoch
	s.target = s.running[s.rng.Intn(len(s.running))].Sandbox.ID
	return s, nil
}

func (s *scenario) cleanup() {
	if s.root != "" {
		_ = os.RemoveAll(s.root)
	}
}

func (s *scenario) host(id uint32) (*model.Host, bool) {
	for i := range s.hosts {
		if s.hosts[i].ID == id {
			return &s.hosts[i], true
		}
	}
	return nil, false
}

func (s *scenario) commitLocked(h *model.Host, sb model.Sandbox) {
	h.Free.MilliCPU -= sb.Demand.MilliCPU
	h.Free.MemBytes -= sb.Demand.MemBytes
	h.Running++
	for _, id := range sb.Layers {
		h.Cached[id] = struct{}{}
		h.Pinned[id] = struct{}{}
	}
	s.running = append(s.running, model.RunningSandbox{Sandbox: sb, Host: h.ID})
}

func (s *scenario) removeRunning(id model.SandboxID) {
	out := s.running[:0]
	for _, rs := range s.running {
		if rs.Sandbox.ID == id {
			if h, ok := s.host(rs.Host); ok {
				h.Free.MilliCPU += rs.Sandbox.Demand.MilliCPU
				h.Free.MemBytes += rs.Sandbox.Demand.MemBytes
				h.Running--
			}
			continue
		}
		out = append(out, rs)
	}
	s.running = out
}

// checkInvariants validates I1 (host capacity), I2 (layers resident and pinned)
// and I3 (at most one accepted result per sandbox, under the current epoch).
func (s *scenario) checkInvariants() error {
	results := make(map[model.SandboxID][]model.AcceptedResult)
	for _, r := range s.ctrl.AcceptedResults() {
		results[r.Sandbox] = append(results[r.Sandbox], r)
	}
	if err := validateInvariants(s.hosts, s.running, results, s.ctrl.Epoch()); err != nil {
		return fmt.Errorf("chaos: %w", err)
	}
	return nil
}

func validateInvariants(hosts []model.Host, running []model.RunningSandbox, results map[model.SandboxID][]model.AcceptedResult, epoch uint64) error {
	if err := model.ValidateInvariant1(hosts, running); err != nil {
		return err
	}
	byID := make(map[uint32]model.Host, len(hosts))
	for _, h := range hosts {
		byID[h.ID] = h
	}
	for _, rs := range running {
		h, ok := byID[rs.Host]
		if !ok {
			return fmt.Errorf("running sandbox %d on unknown host %d", rs.Sandbox.ID, rs.Host)
		}
		if err := model.ValidateInvariant2(h, rs.Sandbox); err != nil {
			return err
		}
	}
	return model.ValidateInvariant3(results, epoch)
}

// fence advances the controller epoch, proves a stale-epoch result is rejected,
// then re-leases the surviving sandboxes and accepts one result each under the
// new epoch.
func (s *scenario) fence(staleEpoch uint64) error {
	s.epoch = s.ctrl.StartEpoch()
	if err := s.ctrl.SubmitResult(s.target, 1, staleEpoch); !errors.Is(err, controller.ErrStaleEpoch) {
		return fmt.Errorf("chaos: stale result under epoch %d was not rejected: %v", staleEpoch, err)
	}
	var first model.SandboxID
	for _, rs := range s.running {
		lease, err := s.ctrl.GrantLease(rs.Sandbox.ID, 1, 30*time.Second)
		if err != nil {
			return fmt.Errorf("chaos: re-lease %d: %w", rs.Sandbox.ID, err)
		}
		if lease.Epoch != s.epoch {
			return fmt.Errorf("chaos: lease epoch %d, want %d", lease.Epoch, s.epoch)
		}
		if err := s.ctrl.SubmitResult(rs.Sandbox.ID, 1, lease.Epoch); err != nil {
			return fmt.Errorf("chaos: accept result %d: %w", rs.Sandbox.ID, err)
		}
		if first == 0 {
			first = rs.Sandbox.ID
		}
	}
	if first != 0 {
		if err := s.ctrl.SubmitResult(first, 1, s.epoch); !errors.Is(err, controller.ErrAlreadyAccepted) {
			return fmt.Errorf("chaos: duplicate result for %d not rejected: %v", first, err)
		}
	}
	return nil
}

// Run injects one seeded failure and checks I1-I3. It never fabricates a pass:
// any failed check or injected-error mismatch returns Passed=false with Err set.
func Run(ctx context.Context, seed int64, failure FailureType) Result {
	res := Result{Seed: seed, Failure: failure}
	if err := ctx.Err(); err != nil {
		res.Err = err
		return res
	}
	s, err := newScenario(seed, failure)
	if err != nil {
		res.Err = err
		return res
	}
	defer s.cleanup()
	if err := s.checkInvariants(); err != nil {
		res.Err = fmt.Errorf("before failure: %w", err)
		return res
	}
	var sig string
	switch failure {
	case FailureKill:
		sig, err = s.injectKill(ctx)
	case FailureSIGSTOP:
		sig, err = s.injectSIGSTOP(ctx)
	case FailurePartition:
		sig, err = s.injectPartition(ctx)
	case FailureDiskFull:
		sig, err = s.injectDiskFull(ctx)
	default:
		err = fmt.Errorf("%w: %q", ErrUnknownFailure, failure)
	}
	if err != nil {
		res.Err = err
		return res
	}
	if err := s.checkInvariants(); err != nil {
		res.Err = fmt.Errorf("after failure: %w", err)
		return res
	}
	res.Signature = sig
	res.Passed = true
	return res
}

// RunAll injects every failure type for every seed and returns the outcomes in
// deterministic (seed, failure) order. The total number of runs is
// len(seeds) * len(AllFailures).
func RunAll(ctx context.Context, seeds []int64) []Result {
	out := make([]Result, 0, len(seeds)*len(AllFailures))
	for _, seed := range seeds {
		for _, failure := range AllFailures {
			out = append(out, Run(ctx, seed, failure))
		}
	}
	return out
}

// Reproduce reruns a single (seed, failure) pair.
func Reproduce(ctx context.Context, seed int64, failure FailureType) Result {
	return Run(ctx, seed, failure)
}

// LayerDigest returns the model.LayerID for data.
func LayerDigest(data []byte) model.LayerID {
	return model.LayerID(sha256.Sum256(data))
}

// Root returns the scenario temp root; used by failure implementations.
func (s *scenario) subdir(name string) string {
	return filepath.Join(s.root, name)
}

// SupportedFailures returns the failure types this platform can inject.
func SupportedFailures() []FailureType {
	if SignalsSupported() {
		return AllFailures
	}
	out := make([]FailureType, 0, len(AllFailures))
	for _, f := range AllFailures {
		if f == FailureKill || f == FailureSIGSTOP {
			continue
		}
		out = append(out, f)
	}
	return out
}
