package admission

import (
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

func FuzzAdmit(f *testing.F) {
	f.Add([]byte{2, 0, 10, 20, 1, 0, 15, 30, 1, 2})
	f.Add([]byte{0, 0})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		capacity := int(data[0] % 8)
		clock := int64(0)
		placer := placement.NewPlacer(1_000_000, map[string]int64{placement.StageCompile: 100})
		q := NewQueue(capacity, 5, func() int64 { return clock }, placer)
		view := &model.Cluster{
			Hosts: []model.Host{{
				ID: 1, Capacity: model.Resources{MilliCPU: 100, MemBytes: 1000},
				Free:   model.Resources{MilliCPU: 100, MemBytes: 1000},
				Cached: map[model.LayerID]struct{}{}, Pinned: map[model.LayerID]struct{}{},
				CacheBytes: 1 << 20,
			}},
			Layers: map[model.LayerID]model.Layer{},
		}
		sandboxes := map[model.SandboxID]model.Sandbox{}
		var running []model.RunningSandbox
		var nextID uint64 = 1
		for i := 1; i < len(data); i++ {
			switch data[i] % 3 {
			case 0:
				b := data[i]
				sb := model.Sandbox{
					ID:     model.SandboxID(nextID),
					Demand: model.Resources{MilliCPU: int64(b) % 50, MemBytes: int64(b) % 500},
				}
				nextID++
				sandboxes[sb.ID] = sb
				res := q.Submit(sb)
				if res.State != StateQueued && res.State != StateRejected {
					t.Fatalf("submit state = %s", res.State)
				}
			case 1:
				clock += int64(data[i] % 3)
				outcomes := q.Admit(view)
				for _, o := range outcomes {
					if o.State != StateAssigned {
						continue
					}
					sb, ok := sandboxes[o.Sandbox]
					if !ok {
						t.Fatalf("assigned unknown sandbox %d", o.Sandbox)
					}
					for hi := range view.Hosts {
						if view.Hosts[hi].ID == o.Host {
							view.Hosts[hi].Free.MilliCPU -= sb.Demand.MilliCPU
							view.Hosts[hi].Free.MemBytes -= sb.Demand.MemBytes
							view.Hosts[hi].Running++
						}
					}
					running = append(running, model.RunningSandbox{Sandbox: sb, Host: o.Host})
				}
				if err := model.ValidateInvariant1(view.Hosts, running); err != nil {
					t.Fatal(err)
				}
				if q.Len() > q.Capacity() {
					t.Fatalf("queue len %d exceeds capacity %d", q.Len(), q.Capacity())
				}
			}
		}
	})
}
