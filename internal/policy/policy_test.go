package policy

import (
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"pgregory.net/rapid"
)

func lid(b byte) model.LayerID {
	var id model.LayerID
	id[31] = b
	return id
}

func free(cpu, mem int64) model.Resources { return model.Resources{MilliCPU: cpu, MemBytes: mem} }

func testCluster(hosts ...model.Host) *model.Cluster {
	return &model.Cluster{Hosts: hosts}
}

func TestLeastLoadedDecrementsFree(t *testing.T) {
	c := testCluster(
		model.Host{ID: 1, Free: free(1000, 1000)},
		model.Host{ID: 2, Free: free(2000, 1000)},
	)
	batch := []model.Sandbox{
		{ID: 1, Demand: free(900, 100)},
		{ID: 2, Demand: free(900, 100)},
		{ID: 3, Demand: free(900, 100)},
	}
	p := NewPolicy(1)
	out := make([]model.Assignment, len(batch))
	p.LeastLoaded(c, batch, out)
	// B starts with 2000: takes 900 -> 1100; takes another 900 -> 200; third must go to A.
	if out[0].Host != 2 || out[1].Host != 2 || out[2].Host != 1 {
		t.Fatalf("least-loaded assignments = %+v, want hosts [2 2 1]", out)
	}
	if c.Hosts[1].Free.MilliCPU != 2000 {
		t.Fatal("LeastLoaded mutated the view")
	}
}

func TestRandomRespectsFitAndIsPure(t *testing.T) {
	c := testCluster(
		model.Host{ID: 1, Free: free(100, 0)},
		model.Host{ID: 2, Free: free(100, 100)},
	)
	batch := []model.Sandbox{{ID: 1, Demand: free(100, 100)}}
	p := NewPolicy(42)
	a := make([]model.Assignment, len(batch))
	b := make([]model.Assignment, len(batch))
	p.Random(c, batch, a)
	p.Random(c, batch, b)
	if a[0] != b[0] {
		t.Fatal("Random is not pure/across-call deterministic")
	}
	if a[0].Host != 2 {
		t.Fatalf("Random picked unfit host %d", a[0].Host)
	}
}

func TestRandomNoFitUnassigned(t *testing.T) {
	c := testCluster(model.Host{ID: 1, Free: free(10, 10)})
	batch := []model.Sandbox{{ID: 1, Demand: free(100, 100)}}
	out := make([]model.Assignment, 1)
	NewPolicy(1).Random(c, batch, out)
	if out[0].Host != model.UnassignedHost {
		t.Fatalf("expected unassigned, got host %d", out[0].Host)
	}
}

func TestLocalityPrefersCachedHostAndFallsBack(t *testing.T) {
	c := testCluster(
		model.Host{ID: 1, Free: free(1000, 1000)},
		model.Host{ID: 2, Free: free(1000, 1000), Cached: map[model.LayerID]struct{}{lid(1): {}}},
	)
	p := NewPolicy(1)
	out := make([]model.Assignment, 1)
	p.Locality(c, []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(10, 10)}}, out)
	if out[0].Host != 2 {
		t.Fatalf("Locality picked host %d, want 2", out[0].Host)
	}
	// No host has the layer: round-robin fallback starts from host index 0.
	out2 := make([]model.Assignment, 1)
	p.Locality(c, []model.Sandbox{{ID: 2, Layers: []model.LayerID{lid(9)}, Demand: free(10, 10)}}, out2)
	if out2[0].Host != 1 {
		t.Fatalf("Locality fallback picked host %d, want 1", out2[0].Host)
	}
}

func TestRoundRobinSkipsUnfitHosts(t *testing.T) {
	c := testCluster(
		model.Host{ID: 1, Free: free(1000, 0)},
		model.Host{ID: 2, Free: free(1000, 1000)},
	)
	out := make([]model.Assignment, 2)
	NewPolicy(1).RoundRobin(c, []model.Sandbox{
		{ID: 1, Demand: free(10, 10)},
		{ID: 2, Demand: free(10, 10)},
	}, out)
	for _, a := range out {
		if a.Host != 2 {
			t.Fatalf("assigned to host %d, want only host 2 fits", a.Host)
		}
	}
}

func TestPoliciesPropertyNeverOvercommit(t *testing.T) {
	policies := []struct {
		name string
		fn   func(*Policy, *model.Cluster, []model.Sandbox, []model.Assignment) []model.Assignment
	}{
		{"leastloaded", (*Policy).LeastLoaded},
		{"random", (*Policy).Random},
		{"roundrobin", (*Policy).RoundRobin},
		{"locality", (*Policy).Locality},
	}
	rapid.Check(t, func(t *rapid.T) {
		nHosts := rapid.IntRange(1, 5).Draw(t, "hosts")
		hosts := make([]model.Host, nHosts)
		for i := range hosts {
			hosts[i] = model.Host{
				ID:         uint32(i + 1),
				Capacity:   free(rapid.Int64Range(100, 1000).Draw(t, "capCPU"), rapid.Int64Range(100, 5000).Draw(t, "capMem")),
				Free:       free(rapid.Int64Range(0, 1000).Draw(t, "freeCPU"), rapid.Int64Range(0, 5000).Draw(t, "freeMem")),
				Running:    rapid.IntRange(0, 3).Draw(t, "running"),
				Cached:     map[model.LayerID]struct{}{},
				CacheBytes: 1 << 20,
			}
			hosts[i].Capacity = hosts[i].Free
		}
		nSbx := rapid.IntRange(1, 8).Draw(t, "sbx")
		batch := make([]model.Sandbox, nSbx)
		for i := range batch {
			batch[i] = model.Sandbox{
				ID:     model.SandboxID(i + 1),
				Demand: free(rapid.Int64Range(0, 500).Draw(t, "dCPU"), rapid.Int64Range(0, 2000).Draw(t, "dMem")),
				Layers: []model.LayerID{lid(byte(rapid.IntRange(0, 3).Draw(t, "layer")))},
			}
		}
		view := &model.Cluster{Hosts: hosts}
		before := make([]model.Host, len(hosts))
		copy(before, hosts)
		for _, pol := range policies {
			p := NewPolicy(rapid.Int64().Draw(t, "seed"))
			out1 := make([]model.Assignment, len(batch))
			out2 := make([]model.Assignment, len(batch))
			pol.fn(p, view, batch, out1)
			pol.fn(p, view, batch, out2)
			used := make([]model.Resources, len(hosts))
			for i := range out1 {
				if out1[i] != out2[i] {
					t.Fatalf("%s not deterministic: %+v vs %+v", pol.name, out1[i], out2[i])
				}
				if out1[i].Host == model.UnassignedHost {
					continue
				}
				hi := -1
				for j := range hosts {
					if hosts[j].ID == out1[i].Host {
						hi = j
					}
				}
				if hi < 0 {
					t.Fatalf("%s assigned unknown host %d", pol.name, out1[i].Host)
				}
				used[hi].MilliCPU += batch[i].Demand.MilliCPU
				used[hi].MemBytes += batch[i].Demand.MemBytes
			}
			for hi := range hosts {
				if used[hi].MilliCPU > hosts[hi].Free.MilliCPU || used[hi].MemBytes > hosts[hi].Free.MemBytes {
					t.Fatalf("%s violated I1 on host %d: used %+v > free %+v", pol.name, hosts[hi].ID, used[hi], hosts[hi].Free)
				}
				if hosts[hi].Free != before[hi].Free {
					t.Fatalf("%s mutated view host %d", pol.name, hosts[hi].ID)
				}
			}
		}
	})
}
