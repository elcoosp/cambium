//go:build !race

package placement

import (
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// TestIntegrationPlacementSLO gates the overlayfs integration rate SLO: the
// median thread-CPU service time for one sandbox placement plus workspace fork,
// write and destroy must stay below 100 µs (10k placements/s). It is measured
// with the same calibrated thread-CPU clock as the placement latency harness so
// host scheduling stalls are not charged to the decision. When overlayfs is not
// available the test skips; the copy fallback is benchmarked separately and is
// not subject to the overlay rate gate.
func TestIntegrationPlacementSLO(t *testing.T) {
	if testing.Short() {
		t.Skip("integration placement SLO skipped in -short")
	}
	const (
		samples     = 100
		repeats     = 3
		sloPerPlace = 100 * time.Microsecond
	)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	h := newForkHarness(t, 32)
	if !h.overlay {
		t.Skip("overlayfs unavailable here; copy fallback is not subject to the overlay placement rate SLO")
	}
	p := NewPlacer(1_000_000_000, map[string]int64{StageCompile: 1000})
	out := make([]model.Assignment, len(h.batch))
	p.Place(h.view, h.batch, out)
	h.forkAndDestroy(t, "warmup")

	perPlacement := make([]time.Duration, samples)
	for i := range perPlacement {
		best := time.Duration(math.MaxInt64)
		for range repeats {
			sc := startServiceClock()
			assignments := p.Place(h.view, h.batch, out)
			for j, a := range assignments {
				if a.Host == model.UnassignedHost {
					continue
				}
				h.forkAndDestroy(t, h.names[j])
			}
			d := sc.since() / time.Duration(len(assignments))
			if d < best {
				best = d
			}
		}
		perPlacement[i] = best
	}
	ps := percentiles(perPlacement, 0.50, 0.99, 0.999)
	t.Logf("integration placement + %s fork over %d samples", map[bool]string{true: "overlayfs", false: "copy-fallback"}[h.overlay], samples)
	t.Logf("thread-CPU service time per placement: p50=%s p99=%s p999=%s (rate p50=%.0f placements/s)",
		ps[0], ps[1], ps[2], float64(time.Second)/float64(ps[0]))
	if ps[0] >= sloPerPlace {
		t.Fatalf("integration placement median service time = %s, want < %s (10k placements/s)", ps[0], sloPerPlace)
	}
}
