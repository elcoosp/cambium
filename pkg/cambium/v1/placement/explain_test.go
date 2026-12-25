package placement

import (
	"errors"
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func TestExplainMatchesPlace(t *testing.T) {
	view, batch := benchScenario(8, 4, 4, 2, 2, 4096)
	p := NewPlacer(1_000_000, map[string]int64{StageCompile: 100_000})
	out := make([]model.Assignment, len(batch))
	p.Place(view, batch, out)
	for i, sb := range batch {
		d, err := p.Explain(view, batch, sb.ID)
		if err != nil {
			t.Fatalf("Explain(%d): %v", sb.ID, err)
		}
		if d.Sandbox != sb.ID {
			t.Fatalf("decision sandbox = %d, want %d", d.Sandbox, sb.ID)
		}
		if d.ChosenHost != out[i].Host {
			t.Fatalf("Explain host = %d, Place host = %d", d.ChosenHost, out[i].Host)
		}
		if d.Reason.TotalNs != out[i].Reason.Total() {
			t.Fatalf("Explain total = %d, Place total = %d", d.Reason.TotalNs, out[i].Reason.Total())
		}
		if len(d.Candidates) != len(view.Hosts) {
			t.Fatalf("candidates = %d, want %d", len(d.Candidates), len(view.Hosts))
		}
		chosen := 0
		for _, c := range d.Candidates {
			if c.Outcome == "" {
				t.Fatalf("candidate host %d has empty outcome", c.HostID)
			}
			if c.Fits && c.TotalNs != c.TransferNs+c.ContentionNs+c.EvictionNs {
				t.Fatalf("candidate total does not sum: %+v", c)
			}
			if c.Outcome == OutcomeChosen {
				chosen++
			}
		}
		if out[i].Host == model.UnassignedHost && chosen != 0 {
			t.Fatalf("unassigned sandbox has a chosen candidate")
		}
		if out[i].Host != model.UnassignedHost && chosen != 1 {
			t.Fatalf("chosen candidates = %d, want 1", chosen)
		}
	}
}

func TestExplainTieBreakTrace(t *testing.T) {
	c := cluster([]model.Host{
		{ID: 5, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
		{ID: 2, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
	}, layersOf(map[byte]int64{1: 1000}))
	batch := []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}}
	p := NewPlacer(1000, nil)
	d, err := p.Explain(c, batch, 1)
	if err != nil {
		t.Fatal(err)
	}
	if d.ChosenHost != 2 {
		t.Fatalf("chosen host = %d, want 2", d.ChosenHost)
	}
	var outcomes = map[uint32]string{}
	for _, cand := range d.Candidates {
		outcomes[cand.HostID] = cand.Outcome
	}
	if outcomes[2] != OutcomeChosen || outcomes[5] != OutcomeTieBreakHostID {
		t.Fatalf("outcomes = %v, want host 2 chosen and host 5 tie-broken", outcomes)
	}
}

func TestExplainNotFound(t *testing.T) {
	c := cluster([]model.Host{{ID: 1, Free: free(1000, 1000), CacheBytes: 1 << 30}}, nil)
	p := NewPlacer(1000, nil)
	_, err := p.Explain(c, []model.Sandbox{{ID: 7, Demand: free(1, 1)}}, 8)
	if !errors.Is(err, ErrSandboxNotFound) {
		t.Fatalf("err = %v, want ErrSandboxNotFound", err)
	}
}

func TestExplainDoesNotMutateView(t *testing.T) {
	c := cluster([]model.Host{
		{ID: 1, Free: free(1000, 1000), CacheBytes: 1 << 30, Cached: map[model.LayerID]struct{}{lid(1): {}}},
	}, layersOf(map[byte]int64{1: 1000}))
	p := NewPlacer(1000, nil)
	batch := []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}}
	if _, err := p.Explain(c, batch, 1); err != nil {
		t.Fatal(err)
	}
	if len(c.Hosts[0].Cached) != 1 {
		t.Fatalf("Explain mutated cached layers: %v", c.Hosts[0].Cached)
	}
}
