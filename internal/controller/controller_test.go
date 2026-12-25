package controller

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	googoleak "go.uber.org/goleak"

	"github.com/elcoosp/cambium/internal/clock"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

func TestMain(m *testing.M) {
	googoleak.VerifyTestMain(m)
}

func testPlacer() *placement.Placer {
	return placement.NewPlacer(1<<30, map[string]int64{placement.StageCompile: 1})
}

func testController(t *testing.T, clk clock.Clock, maxRecords int) *Controller {
	t.Helper()
	c, err := New(Options{
		ID:                  1,
		LeaseDuration:       10 * time.Second,
		Placer:              testPlacer(),
		Clock:               clk,
		MaxPlacementRecords: maxRecords,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestStaleEpochResultRejected(t *testing.T) {
	clk := clock.NewFake(time.Unix(1000, 0))
	c := testController(t, clk, 0)

	old, err := c.GrantLease(8, 2, 0)
	if err != nil {
		t.Fatalf("GrantLease: %v", err)
	}
	if old.Epoch == 0 {
		t.Fatal("GrantLease returned epoch 0")
	}
	c.StartEpoch()
	if err := c.SubmitResult(8, 2, old.Epoch); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("SubmitResult with old epoch = %v, want ErrStaleEpoch", err)
	}
	fresh, err := c.GrantLease(8, 2, 0)
	if err != nil {
		t.Fatalf("GrantLease after epoch bump: %v", err)
	}
	if fresh.Epoch <= old.Epoch {
		t.Fatalf("fresh epoch %d <= old epoch %d", fresh.Epoch, old.Epoch)
	}
	if err := c.SubmitResult(8, 2, fresh.Epoch); err != nil {
		t.Fatalf("SubmitResult with fresh epoch: %v", err)
	}
	if err := c.SubmitResult(8, 2, fresh.Epoch); !errors.Is(err, ErrAlreadyAccepted) {
		t.Fatalf("duplicate SubmitResult = %v, want ErrAlreadyAccepted", err)
	}
	// Wrong executor is fenced too.
	if err := c.SubmitResult(8, 3, fresh.Epoch); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("wrong-executor SubmitResult = %v, want ErrStaleEpoch", err)
	}
}

func TestLeaseExpiryFencesOldEpoch(t *testing.T) {
	start := time.Unix(2000, 0)
	clk := clock.NewFake(start)
	c := testController(t, clk, 0)

	lease, err := c.GrantLease(9, 1, 5*time.Second)
	if err != nil {
		t.Fatalf("GrantLease: %v", err)
	}
	clk.Advance(5 * time.Second)
	if err := c.SubmitResult(9, 1, lease.Epoch); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("SubmitResult after lease expiry = %v, want ErrStaleEpoch", err)
	}
	if leases := c.Leases(); len(leases) != 0 {
		t.Fatalf("Leases after expiry = %+v, want none", leases)
	}
	next, err := c.GrantLease(9, 1, 0)
	if err != nil {
		t.Fatalf("GrantLease after expiry: %v", err)
	}
	if next.Epoch <= lease.Epoch {
		t.Fatalf("post-expiry epoch %d <= expired epoch %d", next.Epoch, lease.Epoch)
	}
	if _, err := c.RenewLease(9, 2, 0); !errors.Is(err, ErrLeaseExpired) {
		t.Fatalf("RenewLease by wrong executor = %v, want ErrLeaseExpired", err)
	}
	if err := c.RevokeLease(9, 1); err != nil {
		t.Fatalf("RevokeLease: %v", err)
	}
	if err := c.SubmitResult(9, 1, next.Epoch); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("SubmitResult after revoke = %v, want ErrStaleEpoch", err)
	}
}

func TestIdempotentPlacementByRequestID(t *testing.T) {
	clk := clock.NewFake(time.Unix(3000, 0))
	c := testController(t, clk, 0)
	var layer model.LayerID
	layer[0] = 1
	view := &model.Cluster{
		Hosts: []model.Host{{
			ID:         1,
			Capacity:   model.Resources{MilliCPU: 4000, MemBytes: 1 << 30},
			Free:       model.Resources{MilliCPU: 4000, MemBytes: 1 << 30},
			Cached:     map[model.LayerID]struct{}{},
			Pinned:     map[model.LayerID]struct{}{},
			LinkBytes:  1 << 30,
			CacheBytes: 1 << 30,
		}},
		Layers: map[model.LayerID]model.Layer{layer: {ID: layer, Bytes: 1024}},
	}
	batch := []model.Sandbox{{
		ID:     5,
		Layers: []model.LayerID{layer},
		Demand: model.Resources{MilliCPU: 1000, MemBytes: 1 << 20},
	}}
	out1, err := c.Place(context.Background(), "req-1", view, batch)
	if err != nil {
		t.Fatalf("Place: %v", err)
	}
	if len(out1) != 1 || out1[0].Host != 1 {
		t.Fatalf("Place = %+v, want sandbox on host 1", out1)
	}
	// Same request ID returns the stored answer without recomputing, even if
	// the supplied batch would produce a different shape.
	out2, err := c.Place(context.Background(), "req-1", view, nil)
	if err != nil {
		t.Fatalf("second Place: %v", err)
	}
	if !reflect.DeepEqual(out1, out2) {
		t.Fatalf("idempotent Place = %+v, want %+v", out2, out1)
	}
	if _, err := c.Place(context.Background(), "", view, batch); !errors.Is(err, ErrEmptyRequestID) {
		t.Fatalf("Place without request ID = %v, want ErrEmptyRequestID", err)
	}
}

func TestPlacementRecordBoundEvictsOldest(t *testing.T) {
	clk := clock.NewFake(time.Unix(3500, 0))
	c := testController(t, clk, 1)
	view := &model.Cluster{Hosts: []model.Host{{
		ID:        1,
		Free:      model.Resources{MilliCPU: 4000, MemBytes: 1 << 30},
		Cached:    map[model.LayerID]struct{}{},
		Pinned:    map[model.LayerID]struct{}{},
		LinkBytes: 1 << 30,
	}}}
	one := []model.Sandbox{{ID: 1, Demand: model.Resources{MilliCPU: 1000, MemBytes: 1}}}
	two := []model.Sandbox{
		{ID: 1, Demand: model.Resources{MilliCPU: 1000, MemBytes: 1}},
		{ID: 2, Demand: model.Resources{MilliCPU: 1000, MemBytes: 1}},
	}
	if _, err := c.Place(context.Background(), "a", view, one); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Place(context.Background(), "b", view, one); err != nil {
		t.Fatal(err)
	}
	// "a" was evicted by the bounded table, so it recomputes for this batch.
	out, err := c.Place(context.Background(), "a", view, two)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 {
		t.Fatalf("len(assignments) = %d, want 2 after idempotency record eviction", len(out))
	}
}

func TestControllerRestartRebuildsFromExecutorReports(t *testing.T) {
	start := time.Unix(4000, 0)
	clk := clock.NewFake(start)
	report := ExecutorReport{
		ExecutorID: 2,
		Epoch:      4,
		Running: []ReportedSandbox{{
			SandboxID: 11,
			Parent:    3,
			Host:      2,
			Demand:    model.Resources{MilliCPU: 1000, MemBytes: 1 << 20},
			ExpiresAt: start.Add(10 * time.Second),
		}},
	}

	first := testController(t, clk, 0)
	epoch, restored, err := first.ReportState(report)
	if err != nil {
		t.Fatalf("first ReportState: %v", err)
	}
	if epoch != 4 || restored != 1 {
		t.Fatalf("ReportState = (epoch %d, restored %d), want (4, 1)", epoch, restored)
	}
	leasesBefore := first.Leases()
	runningBefore := first.Running()
	if len(leasesBefore) != 1 || leasesBefore[0].SandboxID != 11 || leasesBefore[0].ExecutorID != 2 || leasesBefore[0].Epoch != 4 {
		t.Fatalf("rebuilt leases = %+v", leasesBefore)
	}
	if len(runningBefore) != 1 || runningBefore[0].Sandbox.ID != 11 || runningBefore[0].Host != 2 {
		t.Fatalf("rebuilt running = %+v", runningBefore)
	}

	// Simulated restart: a brand-new controller has no in-memory state and
	// rebuilds it from the executor's report.
	restarted := testController(t, clk, 0)
	epoch2, restored2, err := restarted.ReportState(report)
	if err != nil {
		t.Fatalf("restarted ReportState: %v", err)
	}
	if epoch2 != 4 || restored2 != 1 {
		t.Fatalf("restarted ReportState = (epoch %d, restored %d)", epoch2, restored2)
	}
	if got := restarted.Leases(); !reflect.DeepEqual(got, leasesBefore) {
		t.Fatalf("restarted leases = %+v, want %+v", got, leasesBefore)
	}
	if got := restarted.Running(); !reflect.DeepEqual(got, runningBefore) {
		t.Fatalf("restarted running = %+v, want %+v", got, runningBefore)
	}
	if err := restarted.SubmitResult(11, 2, 4); err != nil {
		t.Fatalf("SubmitResult after rebuild: %v", err)
	}
	if err := restarted.SubmitResult(11, 2, 3); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("stale result after rebuild = %v, want ErrStaleEpoch", err)
	}

	// Expired reported sandboxes are not restored.
	expiredReport := ExecutorReport{
		ExecutorID: 3,
		Epoch:      4,
		Running: []ReportedSandbox{{
			SandboxID: 12,
			Host:      3,
			ExpiresAt: start.Add(-time.Second),
		}},
	}
	if _, restored, err := restarted.ReportState(expiredReport); err != nil || restored != 0 {
		t.Fatalf("expired ReportState = restored %d, err %v", restored, err)
	}
}
