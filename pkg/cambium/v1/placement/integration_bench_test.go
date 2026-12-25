package placement

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elcoosp/cambium/internal/workspace"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// forkHarness couples a deterministic placement scenario with real sandbox
// workspace forks so the integration benchmark exercises both the decision and
// the filesystem handoff.
type forkHarness struct {
	manager *workspace.Manager
	parent  *workspace.Workspace
	ctx     context.Context
	view    *model.Cluster
	batch   []model.Sandbox
	names   []string
	overlay bool
}

func newForkHarness(tb testing.TB, sandboxes int) *forkHarness {
	tb.Helper()
	ctx := context.Background()
	m, err := workspace.NewManager(tb.TempDir())
	if err != nil {
		tb.Fatalf("workspace.NewManager: %v", err)
	}
	parent, err := m.Create(ctx, "parent")
	if err != nil {
		tb.Fatalf("workspace.Create: %v", err)
	}
	tb.Cleanup(func() { _ = parent.Destroy(ctx) })
	payload := strings.Repeat("cambium-integration-layer\n", 160)
	for i := 0; i < 16; i++ {
		name := fmt.Sprintf("layer-%02d.bin", i)
		if err := os.WriteFile(filepath.Join(parent.Path(), name), []byte(payload), 0o600); err != nil {
			tb.Fatalf("seed parent workspace: %v", err)
		}
	}
	probe, err := m.Fork(ctx, parent, "probe")
	if err != nil {
		tb.Fatalf("workspace.Fork probe: %v", err)
	}
	overlay := probe.Overlay()
	if err := probe.Destroy(ctx); err != nil {
		tb.Fatalf("workspace.Destroy probe: %v", err)
	}
	names := make([]string, sandboxes)
	for i := range names {
		names[i] = fmt.Sprintf("child-%d", i)
	}
	view, batch := benchScenario(sandboxes, 100, 4, 2, 4, 4096)
	return &forkHarness{
		manager: m,
		parent:  parent,
		ctx:     ctx,
		view:    view,
		batch:   batch,
		names:   names,
		overlay: overlay,
	}
}

func (h *forkHarness) forkAndDestroy(tb testing.TB, name string) {
	tb.Helper()
	ws, err := h.manager.Fork(h.ctx, h.parent, name)
	if err != nil {
		tb.Fatalf("workspace.Fork %q: %v", name, err)
	}
	if ws.Overlay() != h.overlay {
		tb.Fatalf("workspace backend changed for %q: probe overlay=%v, fork overlay=%v", name, h.overlay, ws.Overlay())
	}
	if err := os.WriteFile(filepath.Join(ws.Path(), "sentinel.txt"), []byte("sandbox"), 0o600); err != nil {
		tb.Fatalf("write child sentinel: %v", err)
	}
	if err := ws.Destroy(h.ctx); err != nil {
		tb.Fatalf("workspace.Destroy %q: %v", name, err)
	}
}

// BenchmarkIntegrationPlacement measures end-to-end sandbox placements per
// second: a 32-sibling decision followed by a real workspace fork, write and
// destroy for every assigned sandbox. The reported overlay metric is 1 when
// the workspace backend is overlayfs and 0 for the copy fallback. Set
// CAMBIUM_REQUIRE_OVERLAY=1 to fail unless overlayfs is actually in use.
func BenchmarkIntegrationPlacement(b *testing.B) {
	h := newForkHarness(b, 32)
	if want := os.Getenv("CAMBIUM_REQUIRE_OVERLAY"); want == "1" && !h.overlay {
		b.Fatalf("CAMBIUM_REQUIRE_OVERLAY=1 but overlayfs is unavailable; workspace used the copy fallback")
	}
	backend := "copy-fallback"
	if h.overlay {
		backend = "overlayfs"
	}
	b.Logf("workspace backend: %s", backend)
	p := NewPlacer(1_000_000_000, map[string]int64{StageCompile: 1000})
	out := make([]model.Assignment, len(h.batch))
	p.Place(h.view, h.batch, out)
	h.forkAndDestroy(b, "warmup")

	overlayMetric := 0.0
	if h.overlay {
		overlayMetric = 1.0
	}
	b.ReportAllocs()
	b.ResetTimer()
	placements := 0
	for i := 0; i < b.N; i++ {
		assignments := p.Place(h.view, h.batch, out)
		for j, a := range assignments {
			if a.Host == model.UnassignedHost {
				continue
			}
			h.forkAndDestroy(b, h.names[j])
			placements++
		}
	}
	elapsed := b.Elapsed().Seconds()
	b.StopTimer()
	b.ReportMetric(float64(placements)/elapsed, "placements/s")
	b.ReportMetric(overlayMetric, "overlay")
}
