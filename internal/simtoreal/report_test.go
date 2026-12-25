package simtoreal

import (
	"context"
	"strings"
	"testing"
	"time"

	googoleak "go.uber.org/goleak"

	"github.com/elcoosp/cambium/internal/slowdown"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

func TestMain(m *testing.M) { googoleak.VerifyTestMain(m) }

func TestBuildTraceValidAndDistinctLayers(t *testing.T) {
	tr := BuildTrace(7, 4, 4096)
	if err := trace.Validate(tr); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(tr.Sandboxes) != 5 {
		t.Fatalf("got %d sandboxes, want 5", len(tr.Sandboxes))
	}
	seen := map[string]bool{}
	for _, sb := range tr.Sandboxes[1:] {
		if sb.Parent != 1 {
			t.Fatalf("leaf parent = %d, want 1", sb.Parent)
		}
		if len(sb.Layers) != 1 || sb.Layers[0].Bytes != 4096 {
			t.Fatalf("leaf layers = %+v", sb.Layers)
		}
		if seen[sb.Layers[0].ID] {
			t.Fatalf("duplicate layer id %s", sb.Layers[0].ID)
		}
		seen[sb.Layers[0].ID] = true
	}
}

func TestRenderMarkdown(t *testing.T) {
	rep := Report{
		Seed: 1, RepositoryBytes: 1000, LinkBytesPerSec: 5000, SlowdownNs: 200,
		Table: slowdown.FromFactors(map[string]float64{"test": 1.5}),
		Rows: []Row{{
			Branches: 4, Concurrency: 2, Reps: 3, IsolatedJobNs: 1_000_000,
			RealTotalMeanNs: 5_000_000, RealTotalCIHalfNs: 100_000,
			RealOverheadMeanNs: 1_000_000, RealOverheadCIHalfNs: 50_000,
			SimContentionNs: 600_000, SimTotalNs: 2_000_000,
			AbsErrorMeanNs: -400_000, AbsErrorCIHalfNs: 50_000,
			RelErrorPct: -40, RelErrorCIHalfPct: 5,
		}},
	}
	md := RenderMarkdown(rep, Metadata{Commit: "abc", GoVersion: "go1.27.5", Hardware: "hw", Cmd: "cmd", RawPath: "raw"})
	for _, want := range []string{
		"# Sim-to-real error report",
		"| N | Slots | Reps |",
		"| 4 | 2 | 3 |",
		"-40.0 ± 5.0",
		"## Divergence and limits",
		"do not include calibration uncertainty",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
}

func TestMeasureSmall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cfg := Config{
		Branches:    []int{2},
		Concurrency: 2,
		Reps:        1,
		Seed:        3,
		Table:       slowdown.FromFactors(map[string]float64{"compile": 1.5, "test": 1.5, "git": 1.2}),
	}
	rep, err := Measure(ctx, cfg)
	if err != nil {
		t.Fatalf("Measure: %v", err)
	}
	if len(rep.Rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rep.Rows))
	}
	r := rep.Rows[0]
	if r.Branches != 2 || r.IsolatedJobNs <= 0 || r.SimTotalNs <= 0 || r.RealTotalMeanNs <= 0 {
		t.Fatalf("invalid row: %+v", r)
	}
	if rep.RepositoryBytes <= 0 || rep.LinkBytesPerSec <= 0 {
		t.Fatalf("invalid report metadata: %+v", rep)
	}
}
