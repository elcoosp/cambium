package calibrate

import (
	"context"
	"testing"
	"time"

	googoleak "go.uber.org/goleak"

	"github.com/elcoosp/cambium/internal/slowdown"
)

func TestMain(m *testing.M) { googoleak.VerifyTestMain(m) }

func TestOptionsForMode(t *testing.T) {
	smoke, err := OptionsForMode("smoke")
	if err != nil || smoke.Concurrency != 2 || smoke.IsolatedRuns != 1 || smoke.LoadedRuns != 2 {
		t.Fatalf("smoke options = %+v, %v", smoke, err)
	}
	full, err := OptionsForMode("full")
	if err != nil || full.Concurrency != 8 || full.IsolatedRuns != 3 || full.LoadedRuns != 8 {
		t.Fatalf("full options = %+v, %v", full, err)
	}
	if _, err := OptionsForMode("bogus"); err == nil {
		t.Fatal("unknown mode accepted")
	}
}

func TestMeasureSmokeMode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	opts, err := OptionsForMode("smoke")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Measure(ctx, opts)
	if err != nil {
		t.Fatalf("Measure: %v", err)
	}
	if len(res.Stages) != len(Stages) {
		t.Fatalf("got %d stages, want %d", len(res.Stages), len(Stages))
	}
	for i, stage := range Stages {
		if res.Stages[i].Stage != stage {
			t.Fatalf("stage %d = %q, want %q", i, res.Stages[i].Stage, stage)
		}
		st := res.Stages[i]
		if st.IsolatedMedianNs <= 0 || st.LoadedMedianNs <= 0 || st.Factor <= 0 {
			t.Fatalf("stage %s invalid summary: %+v", stage, st)
		}
		v, ok := res.Table[stage]
		if !ok || v < slowdown.FactorScale {
			t.Fatalf("table stage %s = %d, %v", stage, v, ok)
		}
	}
	wantSamples := len(Stages) * (opts.IsolatedRuns + opts.LoadedRuns)
	if len(res.Samples) != wantSamples {
		t.Fatalf("got %d samples, want %d", len(res.Samples), wantSamples)
	}
	for _, s := range res.Samples {
		if !s.Passed || s.DurationNs <= 0 {
			t.Fatalf("bad sample: %+v", s)
		}
	}
}
