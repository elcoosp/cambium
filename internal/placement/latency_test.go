//go:build !race

package placement

import (
	"sort"
	"testing"
	"time"

	"github.com/elcoosp/cambium/internal/model"
)

// TestPlaceLatencyOpenLoop is an open-loop latency harness: intended send times
// are scheduled ahead of time and latency is measured from the intended time,
// so a slow decision is never hidden by waiting for the previous one to finish
// (no coordinated omission). It checks the CB-P2-02 acceptance threshold:
// p99 of a 32-sibling x 100-host decision is under 1 ms.
func TestPlaceLatencyOpenLoop(t *testing.T) {
	if testing.Short() {
		t.Skip("open-loop latency harness skipped in -short")
	}
	const (
		decisions = 1000
		interval  = 2 * time.Millisecond
		threshold = time.Millisecond
	)
	view, batch := benchScenario(32, 100, 2, 2, 4, 4096)
	p := NewPlacer(1_000_000_000, map[string]int64{StageCompile: 1000})
	out := make([]model.Assignment, len(batch))
	p.Place(view, batch, out) // warm up scratch and intern table

	samples := make([]time.Duration, decisions)
	start := time.Now()
	for i := range samples {
		intended := start.Add(time.Duration(i) * interval)
		const spinWindow = 750 * time.Microsecond
		if d := time.Until(intended); d > spinWindow {
			time.Sleep(d - spinWindow)
		}
		for time.Now().Before(intended) {
		}
		p.Place(view, batch, out)
		samples[i] = time.Since(intended)
	}

	ps := percentiles(samples, 0.50, 0.99, 0.999)
	p50, p99, p999 := ps[0], ps[1], ps[2]
	var maxLatency time.Duration
	for _, d := range samples {
		if d > maxLatency {
			maxLatency = d
		}
	}
	t.Logf("open-loop Place 32 siblings x 100 hosts over %d decisions at %s interval", decisions, interval)
	t.Logf("latency from intended send time: p50=%s p99=%s p999=%s max=%s", p50, p99, p999, maxLatency)
	if p99 >= threshold {
		t.Fatalf("p99 placement decision latency = %s, want < %s", p99, threshold)
	}
}

// percentiles sorts samples once and returns the nearest-rank percentile for
// each requested fraction.
func percentiles(samples []time.Duration, ps ...float64) []time.Duration {
	ordered := append([]time.Duration(nil), samples...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	out := make([]time.Duration, len(ps))
	n := len(ordered)
	for i, p := range ps {
		rank := int(p * float64(n))
		if rank >= n {
			rank = n - 1
		}
		out[i] = ordered[rank]
	}
	return out
}
