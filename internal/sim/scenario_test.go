package sim

import (
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

func TestRunAllPoliciesDeterministic(t *testing.T) {
	tr := trace.Generate(trace.DefaultConfig(9, 3, 3))
	sc := NewScenario(tr, 4, 100_000_000, 64<<20, map[string]int64{placement.StageCompile: 1_000_000})
	a, err := RunAll(sc)
	if err != nil {
		t.Fatal(err)
	}
	b, err := RunAll(sc)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != len(PolicyNames()) {
		t.Fatalf("got %d results, want %d", len(a), len(PolicyNames()))
	}
	seen := map[string]bool{}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("result %d not deterministic: %+v vs %+v", i, a[i], b[i])
		}
		if seen[a[i].Policy] {
			t.Fatalf("duplicate policy %q", a[i].Policy)
		}
		seen[a[i].Policy] = true
		if a[i].Assigned+a[i].Unassigned != a[i].Sandboxes {
			t.Fatalf("policy %s: assigned+unassigned != sandboxes", a[i].Policy)
		}
		if a[i].Events == 0 || a[i].LogHash == "" {
			t.Fatalf("policy %s: empty sim log", a[i].Policy)
		}
		if a[i].TotalNs != a[i].TransferNs+a[i].ContentionNs+a[i].EvictionNs {
			t.Fatalf("policy %s: total mismatch", a[i].Policy)
		}
	}
	if a[0].LowerBoundNs <= 0 {
		t.Fatal("lower bound must be positive")
	}
}

func TestRunPolicyUnknown(t *testing.T) {
	tr := trace.Generate(trace.DefaultConfig(1, 2, 1))
	sc := NewScenario(tr, 2, 1000, 1<<20, nil)
	if _, err := RunPolicy(sc, "nope"); err == nil {
		t.Fatal("unknown policy must error")
	}
}
