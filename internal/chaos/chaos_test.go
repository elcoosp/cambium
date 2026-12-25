package chaos

import (
	"context"
	"errors"
	"testing"

	googoleak "go.uber.org/goleak"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func TestMain(m *testing.M) {
	googoleak.VerifyTestMain(m)
}

func TestFailureTypesPass(t *testing.T) {
	ctx := context.Background()
	for _, failure := range SupportedFailures() {
		for seed := int64(0); seed < 4; seed++ {
			res := Run(ctx, seed, failure)
			if !res.Passed {
				t.Fatalf("seed=%d failure=%s failed: %v", seed, failure, res.Err)
			}
			if res.Signature == "" {
				t.Fatalf("seed=%d failure=%s produced no signature", seed, failure)
			}
		}
	}
}

func TestSeedReproducible(t *testing.T) {
	ctx := context.Background()
	for _, failure := range SupportedFailures() {
		a := Run(ctx, 11, failure)
		b := Run(ctx, 11, failure)
		if !a.Passed || !b.Passed {
			t.Fatalf("failure=%s: a=%v b=%v", failure, a.Err, b.Err)
		}
		if a.Signature != b.Signature {
			t.Fatalf("failure=%s not reproducible: %q vs %q", failure, a.Signature, b.Signature)
		}
	}
}

func TestUnknownFailureSurfaces(t *testing.T) {
	res := Run(context.Background(), 1, FailureType("bogus"))
	if res.Passed {
		t.Fatal("unknown failure reported a pass")
	}
	if !errors.Is(res.Err, ErrUnknownFailure) {
		t.Fatalf("err = %v, want ErrUnknownFailure", res.Err)
	}
}

func TestInvariantViolationSurfaces(t *testing.T) {
	hosts := []model.Host{{ID: 0, Capacity: model.Resources{MilliCPU: 10, MemBytes: 10}}}
	running := []model.RunningSandbox{{Sandbox: model.Sandbox{ID: 1, Demand: model.Resources{MilliCPU: 20}}, Host: 0}}
	if err := validateInvariants(hosts, running, nil, 1); err == nil {
		t.Fatal("I1 violation was not detected")
	}
	id := LayerDigest([]byte("layer"))
	hosts = []model.Host{{ID: 0, Capacity: model.Resources{MilliCPU: 100}}}
	sb := model.Sandbox{ID: 1, Layers: []model.LayerID{id}}
	running = []model.RunningSandbox{{Sandbox: sb, Host: 0}}
	if err := validateInvariants(hosts, running, nil, 1); err == nil {
		t.Fatal("I2 violation was not detected")
	}
	sbResults := map[model.SandboxID][]model.AcceptedResult{1: {{Sandbox: 1, Epoch: 0}}}
	if err := validateInvariants(nil, nil, sbResults, 2); err == nil {
		t.Fatal("I3 stale epoch violation was not detected")
	}
}

func TestSeeded500(t *testing.T) {
	seeds := make([]int64, 125)
	for i := range seeds {
		seeds[i] = int64(i)
	}
	outcomes := RunAll(context.Background(), seeds)
	supported := SupportedFailures()
	if len(supported) != len(AllFailures) {
		t.Skipf("platform supports %d/%d failure types; skipping the 4x125 gate", len(supported), len(AllFailures))
	}
	passed := 0
	for _, res := range outcomes {
		if res.Passed {
			passed++
			continue
		}
		t.Errorf("seed=%d failure=%s: %v", res.Seed, res.Failure, res.Err)
	}
	t.Logf("chaos: %d/%d seeded runs passed (125 seeds x 4 failure types)", passed, len(outcomes))
	if len(outcomes) != 500 {
		t.Fatalf("ran %d outcomes, want 500", len(outcomes))
	}
	if passed != len(outcomes) {
		t.Fatalf("passed %d/%d", passed, len(outcomes))
	}
}
