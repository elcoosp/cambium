package placement

import (
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func FuzzExplain(f *testing.F) {
	f.Add([]byte{3, 2, 1, 0, 4, 5, 6, 7})
	f.Add([]byte{0, 1, 2, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 4 {
			return
		}
		layers := make([]model.LayerID, 4)
		layerMap := make(map[model.LayerID]model.Layer, len(layers))
		for i := range layers {
			layers[i][31] = byte(i + 1)
			layerMap[layers[i]] = model.Layer{ID: layers[i], Bytes: int64(data[(i+1)%len(data)])%100 + 1}
		}
		nHosts := int(data[0]%4) + 1
		hosts := make([]model.Host, nHosts)
		for i := range hosts {
			b := data[(i+1)%len(data)]
			capRes := model.Resources{MilliCPU: int64(b)%100 + 1, MemBytes: int64(b)%1000 + 1}
			h := model.Host{
				ID: uint32(i), Capacity: capRes, Free: capRes,
				Cached: map[model.LayerID]struct{}{}, Pinned: map[model.LayerID]struct{}{},
				LinkBytes: int64(b)%100 + 1, CacheBytes: 1 << 20,
			}
			if b&1 == 0 {
				h.Cached[layers[i%len(layers)]] = struct{}{}
			}
			hosts[i] = h
		}
		sb := model.Sandbox{
			ID:     1,
			Layers: layers[:int(data[1])%len(layers)],
			Demand: model.Resources{MilliCPU: int64(data[2]) % 30, MemBytes: int64(data[3]) % 300},
		}
		view := &model.Cluster{Hosts: hosts, Layers: layerMap}
		batch := []model.Sandbox{sb}
		p := NewPlacer(1_000_000, map[string]int64{StageCompile: 100})
		decision, err := p.Explain(view, batch, sb.ID)
		if err != nil {
			t.Fatalf("explain: %v", err)
		}
		placed := p.Place(view, batch, make([]model.Assignment, len(batch)))
		if decision.ChosenHost != placed[0].Host {
			t.Fatalf("explain host %d != place host %d", decision.ChosenHost, placed[0].Host)
		}
		for i := 1; i < len(decision.Candidates); i++ {
			if decision.Candidates[i-1].HostID >= decision.Candidates[i].HostID {
				t.Fatal("candidates are not sorted by host id")
			}
		}
		if len(decision.Candidates) != len(hosts) {
			t.Fatalf("candidates = %d, want %d", len(decision.Candidates), len(hosts))
		}
	})
}
