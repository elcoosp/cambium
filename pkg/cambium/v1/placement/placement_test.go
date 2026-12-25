package placement

import (
	"math"
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"pgregory.net/rapid"
)

func lid(b byte) model.LayerID {
	var id model.LayerID
	id[31] = b
	return id
}

func layersOf(sizes map[byte]int64) map[model.LayerID]model.Layer {
	out := make(map[model.LayerID]model.Layer, len(sizes))
	for b, sz := range sizes {
		out[lid(b)] = model.Layer{ID: lid(b), Bytes: sz}
	}
	return out
}

func cluster(hosts []model.Host, layers map[model.LayerID]model.Layer) *model.Cluster {
	if layers == nil {
		layers = map[model.LayerID]model.Layer{}
	}
	return &model.Cluster{Hosts: hosts, Layers: layers}
}

func free(cpu, mem int64) model.Resources { return model.Resources{MilliCPU: cpu, MemBytes: mem} }

func TestPlaceGoldenScenarios(t *testing.T) {
	const link = int64(1000)

	cases := []struct {
		name     string
		cluster  *model.Cluster
		batch    []model.Sandbox
		slowdown map[string]int64
		want     []model.Assignment
	}{
		{
			name: "S01 real layer bytes converted to nanoseconds",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 2000})),
			batch: []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}},
			want: []model.Assignment{{
				Sandbox: 1, Host: 1,
				Reason: model.Reason{TransferNs: 2_000_000_000},
			}},
		},
		{
			name: "S02 cached layer is free",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), Cached: map[model.LayerID]struct{}{lid(1): {}}, CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000})),
			batch: []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}},
			want:  []model.Assignment{{Sandbox: 1, Host: 1}},
		},
		{
			name: "S03 only missing layers are transferred",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), Cached: map[model.LayerID]struct{}{lid(1): {}}, CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000, 2: 500})),
			batch: []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1), lid(2)}, Demand: free(100, 100)}},
			want: []model.Assignment{{
				Sandbox: 1, Host: 1,
				Reason: model.Reason{TransferNs: 500_000_000},
			}},
		},
		{
			name: "S04 picks the host holding layers",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
				{ID: 2, Free: free(1000, 1<<30), Cached: map[model.LayerID]struct{}{lid(1): {}}, CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000})),
			batch: []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}},
			want:  []model.Assignment{{Sandbox: 1, Host: 2}},
		},
		{
			name: "S05 contention in sandbox units avoids busy host",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), Running: 2, CacheBytes: 1 << 30},
				{ID: 2, Free: free(1000, 1<<30), Running: 0, CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000})),
			batch:    []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}},
			slowdown: map[string]int64{StageCompile: 100},
			want: []model.Assignment{{
				Sandbox: 1, Host: 2,
				Reason: model.Reason{TransferNs: 1_000_000_000},
			}},
		},
		{
			name: "S06 contention vs transfer tradeoff",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), Running: 5, Cached: map[model.LayerID]struct{}{lid(1): {}}, CacheBytes: 1 << 30},
				{ID: 2, Free: free(1000, 1<<30), Running: 0, CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000})),
			batch:    []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}},
			slowdown: map[string]int64{StageCompile: 100},
			// host1: transfer 0 + contention 100*5 = 500; host2: transfer 1e9.
			want: []model.Assignment{{
				Sandbox: 1, Host: 1,
				Reason: model.Reason{ContentionNs: 500},
			}},
		},
		{
			name: "S07 eviction priced against cache capacity",
			cluster: cluster([]model.Host{
				{
					ID: 1, Free: free(1000, 1<<30), CacheBytes: 1000,
					Cached: map[model.LayerID]struct{}{lid(1): {}},
				},
			}, layersOf(map[byte]int64{1: 1000, 2: 400})),
			batch: []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(2)}, Demand: free(100, 100)}},
			// missing 400 -> transfer 400*1e9/1000 = 4e8; cache needs 400 bytes
			// evicted -> eviction 4e8.
			want: []model.Assignment{{
				Sandbox: 1, Host: 1,
				Reason: model.Reason{TransferNs: 400_000_000, EvictionNs: 400_000_000},
			}},
		},
		{
			name: "S08 host without free memory cannot admit",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 100), CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000})),
			batch: []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 200)}},
			want:  []model.Assignment{{Sandbox: 1, Host: model.UnassignedHost}},
		},
		{
			name: "S09 batch demand cannot overcommit memory",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1000), CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{})),
			batch: []model.Sandbox{
				{ID: 1, Demand: free(100, 400)},
				{ID: 2, Demand: free(100, 400)},
				{ID: 3, Demand: free(100, 400)},
			},
			want: []model.Assignment{
				{Sandbox: 1, Host: 1},
				{Sandbox: 2, Host: 1},
				{Sandbox: 3, Host: model.UnassignedHost},
			},
		},
		{
			name: "S10 in-flight layer paid once per host",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000})),
			batch: []model.Sandbox{
				{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)},
				{ID: 2, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)},
			},
			// ID 1 sorted first: pays 1e9. ID 2 reuses the in-flight layer: 0.
			want: []model.Assignment{
				{Sandbox: 1, Host: 1, Reason: model.Reason{TransferNs: 1_000_000_000}},
				{Sandbox: 2, Host: 1},
			},
		},
		{
			name: "S11 host tie breaks by host ID ascending",
			cluster: cluster([]model.Host{
				{ID: 5, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
				{ID: 2, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000})),
			batch: []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}},
			want: []model.Assignment{{
				Sandbox: 1, Host: 2,
				Reason: model.Reason{TransferNs: 1_000_000_000},
			}},
		},
		{
			name: "S12 sandbox tie breaks by sandbox ID ascending",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1000})),
			batch: []model.Sandbox{
				{ID: 7, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)},
				{ID: 3, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)},
			},
			// ID 3 is processed first and pays the transfer; output stays batch-indexed.
			want: []model.Assignment{
				{Sandbox: 7, Host: 1},
				{Sandbox: 3, Host: 1, Reason: model.Reason{TransferNs: 1_000_000_000}},
			},
		},
		{
			name: "S13 ordering is by missing bytes not layer count",
			cluster: cluster([]model.Host{
				{ID: 1, Free: free(1000, 1<<30), CacheBytes: 1 << 30},
			}, layersOf(map[byte]int64{1: 1, 2: 1, 3: 1000})),
			batch: []model.Sandbox{
				{ID: 1, Layers: []model.LayerID{lid(1), lid(2)}, Demand: free(100, 100)},
				{ID: 2, Layers: []model.LayerID{lid(1), lid(3)}, Demand: free(100, 100)},
			},
			// Sandbox 2 has more bytes (1001 > 2) so it goes first: 1001 bytes
			// transferred. Sandbox 1 then only needs layer 2 (layer 1 in flight).
			want: []model.Assignment{
				{Sandbox: 1, Host: 1, Reason: model.Reason{TransferNs: 1_000_000}},
				{Sandbox: 2, Host: 1, Reason: model.Reason{TransferNs: 1_001_000_000}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPlacer(link, tc.slowdown)
			out := make([]model.Assignment, len(tc.batch))
			got := p.Place(tc.cluster, tc.batch, out)
			if len(got) != len(tc.want) {
				t.Fatalf("len(out) = %d, want %d", len(got), len(tc.want))
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("assignment[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
			for _, a := range got {
				if a.Host != model.UnassignedHost && a.Reason.Total() != a.Reason.TransferNs+a.Reason.ContentionNs+a.Reason.EvictionNs {
					t.Errorf("reason breakdown does not sum: %+v", a.Reason)
				}
			}
		})
	}
}

func TestBytesToNs(t *testing.T) {
	cases := []struct {
		bytes, link, want int64
	}{
		{0, 1000, 0},
		{1000, 1000, 1_000_000_000},
		{500, 1000, 500_000_000},
		{1, 1, 1_000_000_000},
		{1000, 0, 0},
		{math.MaxInt64, 1, math.MaxInt64},
		{1 << 62, 1 << 40, 4_194_304_000_000_000},
	}
	for _, tc := range cases {
		if got := BytesToNs(tc.bytes, tc.link); got != tc.want {
			t.Errorf("BytesToNs(%d, %d) = %d, want %d", tc.bytes, tc.link, got, tc.want)
		}
	}
}

func TestPlaceDoesNotMutateView(t *testing.T) {
	c := cluster([]model.Host{
		{ID: 1, Free: free(1000, 1000), CacheBytes: 1 << 30},
		{ID: 2, Free: free(1000, 1000), CacheBytes: 1 << 30},
	}, layersOf(map[byte]int64{1: 1000}))
	before := c.Hosts[0].Free
	p := NewPlacer(1000, nil)
	out := make([]model.Assignment, 1)
	p.Place(c, []model.Sandbox{{ID: 1, Layers: []model.LayerID{lid(1)}, Demand: free(100, 100)}}, out)
	if c.Hosts[0].Free != before || c.Hosts[1].Free != before {
		t.Fatal("Place mutated the host view")
	}
}

func TestPlaceProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		nHosts := rapid.IntRange(1, 4).Draw(t, "hosts")
		nLayers := rapid.IntRange(1, 6).Draw(t, "layers")
		layerSizes := make([]int64, nLayers)
		layers := map[model.LayerID]model.Layer{}
		for i := 0; i < nLayers; i++ {
			sz := rapid.Int64Range(1, 10_000).Draw(t, "layerSize")
			layerSizes[i] = sz
			layers[lid(byte(i))] = model.Layer{ID: lid(byte(i)), Bytes: sz}
		}
		hosts := make([]model.Host, nHosts)
		initialFree := make([]model.Resources, nHosts)
		for i := range hosts {
			f := free(rapid.Int64Range(100, 1000).Draw(t, "cpu"), rapid.Int64Range(100, 10_000).Draw(t, "mem"))
			initialFree[i] = f
			cached := map[model.LayerID]struct{}{}
			if rapid.Bool().Draw(t, "hasCache") {
				cached[lid(byte(rapid.IntRange(0, nLayers-1).Draw(t, "cachedIdx")))] = struct{}{}
			}
			hosts[i] = model.Host{
				ID:         uint32(i + 1),
				Free:       f,
				Running:    rapid.IntRange(0, 3).Draw(t, "running"),
				Cached:     cached,
				CacheBytes: uint64(rapid.Int64Range(0, 20_000).Draw(t, "cacheBytes")),
			}
		}
		nSbx := rapid.IntRange(1, 8).Draw(t, "sandboxes")
		batch := make([]model.Sandbox, nSbx)
		for i := range batch {
			nl := rapid.IntRange(0, nLayers).Draw(t, "sbLayers")
			sbLayers := make([]model.LayerID, 0, nl)
			for j := 0; j < nl; j++ {
				sbLayers = append(sbLayers, lid(byte(rapid.IntRange(0, nLayers-1).Draw(t, "layerPick"))))
			}
			batch[i] = model.Sandbox{
				ID:     model.SandboxID(i + 1),
				Layers: sbLayers,
				Demand: free(rapid.Int64Range(0, 600).Draw(t, "dCpu"), rapid.Int64Range(0, 6000).Draw(t, "dMem")),
			}
		}
		c := &model.Cluster{Hosts: hosts, Layers: layers}
		p := NewPlacer(rapid.Int64Range(1, 1_000_000).Draw(t, "link"), map[string]int64{StageCompile: 100})

		out1 := make([]model.Assignment, len(batch))
		out2 := make([]model.Assignment, len(batch))
		p.Place(c, batch, out1)
		p.Place(c, batch, out2)

		for i := range out1 {
			if out1[i] != out2[i] {
				t.Fatalf("Place not deterministic: %+v vs %+v", out1[i], out2[i])
			}
			if out1[i].Sandbox != batch[i].ID {
				t.Fatalf("assignment %d has sandbox %d, want %d", i, out1[i].Sandbox, batch[i].ID)
			}
			r := out1[i].Reason
			if r.TransferNs < 0 || r.ContentionNs < 0 || r.EvictionNs < 0 {
				t.Fatalf("negative cost component: %+v", r)
			}
			if r.Total() != r.TransferNs+r.ContentionNs+r.EvictionNs {
				t.Fatalf("cost breakdown does not sum: %+v", r)
			}
		}

		used := make([]model.Resources, nHosts)
		admitted := make([]int, nHosts)
		for i, a := range out1 {
			if a.Host == model.UnassignedHost {
				continue
			}
			hi := -1
			for j := range hosts {
				if hosts[j].ID == a.Host {
					hi = j
				}
			}
			if hi < 0 {
				t.Fatalf("assigned to unknown host %d", a.Host)
			}
			used[hi].MilliCPU += batch[i].Demand.MilliCPU
			used[hi].MemBytes += batch[i].Demand.MemBytes
			admitted[hi]++
		}
		for hi := range hosts {
			if used[hi].MilliCPU > initialFree[hi].MilliCPU || used[hi].MemBytes > initialFree[hi].MemBytes {
				t.Fatalf("I1 violated on host %d: used %+v > capacity %+v", hosts[hi].ID, used[hi], initialFree[hi])
			}
			if admitted[hi] > 0 {
				for _, a := range out1 {
					if a.Host != hosts[hi].ID {
						continue
					}
					if a.Reason.ContentionNs%100 != 0 {
						t.Fatalf("contention %d is not a multiple of the slowdown unit", a.Reason.ContentionNs)
					}
					if bound := int64(100) * int64(hosts[hi].Running+admitted[hi]-1); a.Reason.ContentionNs > bound {
						t.Fatalf("contention %d exceeds bound %d", a.Reason.ContentionNs, bound)
					}
				}
			}
		}
	})
}

func TestPlaceZeroAllocs(t *testing.T) {
	view, batch := benchScenario(32, 100, 16, 8, 8, 4096)
	p := NewPlacer(1_000_000_000, map[string]int64{StageCompile: 1000})
	out := make([]model.Assignment, len(batch))
	p.Place(view, batch, out)
	allocs := testing.AllocsPerRun(20, func() {
		p.Place(view, batch, out)
	})
	if allocs != 0 {
		t.Fatalf("Place allocs/run after warm-up = %v, want 0", allocs)
	}
}

func TestPlaceWithNoHostsMarksUnassigned(t *testing.T) {
	p := NewPlacer(1000, nil)
	batch := []model.Sandbox{{ID: 11}, {ID: 12}}
	out := make([]model.Assignment, len(batch))
	got := p.Place(&model.Cluster{}, batch, out)
	for i, sb := range batch {
		if got[i].Sandbox != sb.ID || got[i].Host != model.UnassignedHost {
			t.Fatalf("assignment %d = %+v, want unassigned for sandbox %d", i, got[i], sb.ID)
		}
	}
}
