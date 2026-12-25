package admission

import (
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"pgregory.net/rapid"
)

func testLID(b byte) model.LayerID {
	var id model.LayerID
	id[31] = b
	return id
}

func TestQueueQueuesThenAdmits(t *testing.T) {
	clock := int64(0)
	placer := placement.NewPlacer(1_000_000, map[string]int64{placement.StageCompile: 100})
	q := NewQueue(2, 10, func() int64 { return clock }, placer)
	view := &model.Cluster{
		Hosts: []model.Host{{
			ID: 1, Capacity: model.Resources{MilliCPU: 100, MemBytes: 1000},
			Free: model.Resources{MilliCPU: 100, MemBytes: 1000}, Cached: map[model.LayerID]struct{}{},
			CacheBytes: 1 << 20,
		}},
		Layers: map[model.LayerID]model.Layer{},
	}
	sb := func(id uint64, mem int64) model.Sandbox {
		return model.Sandbox{ID: model.SandboxID(id), Demand: model.Resources{MilliCPU: 10, MemBytes: mem}}
	}
	if r := q.Submit(sb(1, 600)); r.State != StateQueued {
		t.Fatalf("submit 1 = %s, want queued", r.State)
	}
	if r := q.Submit(sb(2, 600)); r.State != StateQueued {
		t.Fatalf("submit 2 = %s, want queued", r.State)
	}
	// Queue is full: the new submission is rejected, existing entries stay.
	if r := q.Submit(sb(3, 100)); r.State != StateRejected {
		t.Fatalf("submit 3 = %s, want rejected", r.State)
	}
	if q.Len() != 2 {
		t.Fatalf("len = %d, want 2", q.Len())
	}

	outcomes := q.Admit(view)
	if len(outcomes) != 2 {
		t.Fatalf("outcomes = %d, want 2", len(outcomes))
	}
	if outcomes[0].Sandbox != 1 || outcomes[0].State != StateAssigned || outcomes[0].Host != 1 {
		t.Fatalf("outcome 0 = %+v, want sandbox 1 assigned to host 1", outcomes[0])
	}
	// Sandbox 2 no longer fits because the working view reflects the first commit.
	if outcomes[1].Sandbox != 2 || outcomes[1].State != StateQueued {
		t.Fatalf("outcome 1 = %+v, want sandbox 2 still queued", outcomes[1])
	}
	if q.Len() != 1 {
		t.Fatalf("len = %d, want 1", q.Len())
	}

	// Expiry is driven by the injected clock.
	clock = 10
	outcomes = q.Admit(view)
	if len(outcomes) != 1 || outcomes[0].State != StateExpired || outcomes[0].Sandbox != 2 {
		t.Fatalf("outcomes = %+v, want sandbox 2 expired", outcomes)
	}
	if q.Len() != 0 {
		t.Fatalf("len = %d, want 0", q.Len())
	}
}

func TestQueueDeadlineOrder(t *testing.T) {
	clock := int64(0)
	placer := placement.NewPlacer(1_000_000, map[string]int64{placement.StageCompile: 100})
	q := NewQueue(4, 100, func() int64 { return clock }, placer)
	view := &model.Cluster{
		Hosts: []model.Host{{
			ID: 1, Capacity: model.Resources{MilliCPU: 100, MemBytes: 100},
			Free: model.Resources{MilliCPU: 100, MemBytes: 100}, Cached: map[model.LayerID]struct{}{}, CacheBytes: 1 << 20,
		}},
		Layers: map[model.LayerID]model.Layer{},
	}
	// Both fit individually but not together: the earliest deadline wins.
	clock = 0
	q.Submit(model.Sandbox{ID: 1, Demand: model.Resources{MilliCPU: 10, MemBytes: 80}})
	clock = 1
	q.Submit(model.Sandbox{ID: 2, Demand: model.Resources{MilliCPU: 10, MemBytes: 80}})
	q.items[0].deadline = 50
	q.items[1].deadline = 20
	q.items[0].seq, q.items[1].seq = q.items[1].seq, q.items[0].seq
	outcomes := q.Admit(view)
	if outcomes[0].Sandbox != 2 || outcomes[0].State != StateAssigned {
		t.Fatalf("first outcome = %+v, want sandbox 2 assigned (earlier deadline)", outcomes[0])
	}
	if outcomes[1].Sandbox != 1 || outcomes[1].State != StateQueued {
		t.Fatalf("second outcome = %+v, want sandbox 1 queued", outcomes[1])
	}
}

func TestQueueZeroCapacityRejects(t *testing.T) {
	q := NewQueue(0, 10, func() int64 { return 0 }, nil)
	if r := q.Submit(model.Sandbox{ID: 1}); r.State != StateRejected {
		t.Fatalf("submit = %+v, want rejected", r)
	}
}

func TestQueueNilViewKeepsEntriesUntilExpiry(t *testing.T) {
	clock := int64(5)
	q := NewQueue(2, 10, func() int64 { return clock }, placement.NewPlacer(1, nil))
	q.Submit(model.Sandbox{ID: 1})
	outcomes := q.Admit(nil)
	if len(outcomes) != 1 || outcomes[0].State != StateQueued {
		t.Fatalf("outcomes = %+v, want queued", outcomes)
	}
	clock = 15
	outcomes = q.Admit(nil)
	if len(outcomes) != 1 || outcomes[0].State != StateExpired {
		t.Fatalf("outcomes = %+v, want expired", outcomes)
	}
}

func TestQueueRapidInvariant1AndExpiry(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		nHosts := rapid.IntRange(0, 4).Draw(t, "hosts")
		hosts := make([]model.Host, nHosts)
		free := make([]model.Resources, nHosts)
		for i := range hosts {
			cpu := rapid.Int64Range(0, 500).Draw(t, "cpu")
			mem := rapid.Int64Range(0, 5000).Draw(t, "mem")
			if rapid.Bool().Draw(t, "zeroFitHost") {
				cpu, mem = 0, 0
			}
			free[i] = model.Resources{MilliCPU: cpu, MemBytes: mem}
			hosts[i] = model.Host{
				ID: uint32(i + 1), Capacity: free[i], Free: free[i],
				Cached: map[model.LayerID]struct{}{}, Pinned: map[model.LayerID]struct{}{}, CacheBytes: 1 << 20,
			}
		}
		nLayers := rapid.IntRange(0, 4).Draw(t, "layers")
		layers := make(map[model.LayerID]model.Layer, nLayers)
		for i := 0; i < nLayers; i++ {
			id := testLID(byte(i))
			layers[id] = model.Layer{ID: id, Bytes: rapid.Int64Range(1, 1000).Draw(t, "layerBytes")}
		}
		nSbx := rapid.IntRange(1, 12).Draw(t, "sandboxes")
		batch := make([]model.Sandbox, nSbx)
		for i := range batch {
			nl := rapid.IntRange(0, nLayers).Draw(t, "sbLayers")
			var ls []model.LayerID
			for j := 0; j < nl; j++ {
				ls = append(ls, testLID(byte(rapid.IntRange(0, nLayers-1).Draw(t, "layerPick"))))
			}
			batch[i] = model.Sandbox{
				ID:     model.SandboxID(i + 1),
				Layers: ls,
				Demand: model.Resources{
					MilliCPU: rapid.Int64Range(0, 400).Draw(t, "dCPU"),
					MemBytes: rapid.Int64Range(0, 4000).Draw(t, "dMem"),
				},
			}
		}

		clock := int64(0)
		ttl := rapid.Int64Range(0, 20).Draw(t, "ttl")
		capacity := rapid.IntRange(0, 8).Draw(t, "capacity")
		placer := placement.NewPlacer(1_000_000, map[string]int64{placement.StageCompile: 100})
		q := NewQueue(capacity, ttl, func() int64 { return clock }, placer)

		byID := make(map[model.SandboxID]model.Sandbox, nSbx)
		for _, sb := range batch {
			byID[sb.ID] = sb
		}
		deadlines := map[model.SandboxID]int64{}
		rejected := map[model.SandboxID]bool{}
		var queuedIDs []model.SandboxID
		for _, sb := range batch {
			r := q.Submit(sb)
			switch r.State {
			case StateQueued:
				if len(queuedIDs) >= capacity {
					t.Fatalf("queue accepted %d entries over capacity %d", len(queuedIDs)+1, capacity)
				}
				queuedIDs = append(queuedIDs, sb.ID)
				deadlines[sb.ID] = r.DeadlineNs
			case StateRejected:
				rejected[sb.ID] = true
			default:
				t.Fatalf("submit returned %s, want queued or rejected", r.State)
			}
			clock += rapid.Int64Range(0, 3).Draw(t, "gap")
		}
		if q.Len() > capacity {
			t.Fatalf("queue len %d exceeds capacity %d", q.Len(), capacity)
		}

		view := func() *model.Cluster {
			hs := make([]model.Host, nHosts)
			for i := range hosts {
				hs[i] = hosts[i]
				hs[i].Free = free[i]
			}
			return &model.Cluster{Hosts: hs, Layers: layers}
		}

		assigned := map[model.SandboxID]bool{}
		expired := map[model.SandboxID]bool{}
		rounds := rapid.IntRange(1, 4).Draw(t, "rounds")
		for r := 0; r < rounds; r++ {
			clock += rapid.Int64Range(0, 5).Draw(t, "advance")
			for _, o := range q.Admit(view()) {
				switch o.State {
				case StateExpired:
					if deadlines[o.Sandbox] > clock {
						t.Fatalf("sandbox %d expired before deadline %d at clock %d", o.Sandbox, deadlines[o.Sandbox], clock)
					}
					if assigned[o.Sandbox] {
						t.Fatalf("sandbox %d expired after assignment", o.Sandbox)
					}
					expired[o.Sandbox] = true
				case StateAssigned:
					if assigned[o.Sandbox] || expired[o.Sandbox] || rejected[o.Sandbox] {
						t.Fatalf("sandbox %d assigned in invalid state", o.Sandbox)
					}
					assigned[o.Sandbox] = true
					hi := -1
					for i := range hosts {
						if hosts[i].ID == o.Host {
							hi = i
							break
						}
					}
					if hi < 0 {
						t.Fatalf("assigned to unknown host %d", o.Host)
					}
					sb := byID[o.Sandbox]
					free[hi].MilliCPU -= sb.Demand.MilliCPU
					free[hi].MemBytes -= sb.Demand.MemBytes
					if free[hi].MilliCPU < 0 || free[hi].MemBytes < 0 {
						t.Fatalf("I1 violated on host %d: free=%+v", hosts[hi].ID, free[hi])
					}
				case StateQueued:
					if deadlines[o.Sandbox] <= clock {
						t.Fatalf("sandbox %d past deadline %d still queued at clock %d", o.Sandbox, deadlines[o.Sandbox], clock)
					}
				default:
					t.Fatalf("unexpected outcome state %q", o.State)
				}
			}
		}

		// Advance past every possible deadline (ttl <= 20, gaps bounded) and drain.
		clock += 1000
		for _, o := range q.Admit(view()) {
			if o.State != StateExpired {
				t.Fatalf("outcome after all deadlines = %+v, want expired", o)
			}
			expired[o.Sandbox] = true
		}
		if q.Len() != 0 {
			t.Fatalf("queue still holds %d entries after all deadlines", q.Len())
		}
		for _, id := range queuedIDs {
			if !assigned[id] && !expired[id] {
				t.Fatalf("sandbox %d neither assigned nor reported expired", id)
			}
		}
		for id := range rejected {
			if assigned[id] || expired[id] {
				t.Fatalf("rejected sandbox %d was admitted or expired", id)
			}
		}
	})
}
