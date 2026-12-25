package placement

import (
	"testing"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func benchLayerID(i int) model.LayerID {
	var id model.LayerID
	id[0] = byte(i >> 24)
	id[1] = byte(i >> 16)
	id[2] = byte(i >> 8)
	id[3] = byte(i)
	return id
}

// benchScenario builds a deterministic cluster and sibling batch. Each sandbox
// shares baseLayers base layers and owns privLayers private delta layers.
func benchScenario(sandboxes, hosts, baseLayers, privLayers, cachedPerHost int, layerBytes int64) (*model.Cluster, []model.Sandbox) {
	layers := make(map[model.LayerID]model.Layer, baseLayers+sandboxes*privLayers)
	base := make([]model.LayerID, baseLayers)
	for i := range base {
		id := benchLayerID(i)
		base[i] = id
		layers[id] = model.Layer{ID: id, Bytes: layerBytes}
	}
	batch := make([]model.Sandbox, sandboxes)
	next := baseLayers
	for s := range batch {
		ids := make([]model.LayerID, 0, baseLayers+privLayers)
		ids = append(ids, base...)
		for p := 0; p < privLayers; p++ {
			id := benchLayerID(next)
			next++
			layers[id] = model.Layer{ID: id, Bytes: layerBytes}
			ids = append(ids, id)
		}
		batch[s] = model.Sandbox{
			ID:     model.SandboxID(s + 1),
			Layers: ids,
			Demand: model.Resources{MilliCPU: 100, MemBytes: 1 << 20},
		}
	}
	privTotal := sandboxes * privLayers
	hs := make([]model.Host, hosts)
	for h := range hs {
		cached := make(map[model.LayerID]struct{}, cachedPerHost+1)
		cached[base[h%baseLayers]] = struct{}{}
		for c := 0; c < cachedPerHost && privTotal > 0; c++ {
			cached[benchLayerID(baseLayers+((h*7+c*13)%privTotal))] = struct{}{}
		}
		hs[h] = model.Host{
			ID:         uint32(h + 1),
			Capacity:   model.Resources{MilliCPU: 64_000, MemBytes: 64 << 30},
			Free:       model.Resources{MilliCPU: 64_000, MemBytes: 64 << 30},
			Running:    h % 3,
			Cached:     cached,
			Pinned:     map[model.LayerID]struct{}{},
			LinkBytes:  1_000_000_000,
			CacheBytes: 64 << 20,
		}
	}
	return &model.Cluster{Hosts: hs, Layers: layers}, batch
}

func benchPlace(b *testing.B, sandboxes, hosts, baseLayers, privLayers, cachedPerHost int, layerBytes int64) {
	b.Helper()
	view, batch := benchScenario(sandboxes, hosts, baseLayers, privLayers, cachedPerHost, layerBytes)
	p := NewPlacer(1_000_000_000, map[string]int64{StageCompile: 1000})
	out := make([]model.Assignment, len(batch))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Place(view, batch, out)
	}
}

func BenchmarkPlace32x100(b *testing.B) {
	benchPlace(b, 32, 100, 16, 8, 8, 4096)
}

func BenchmarkPlaceSmall(b *testing.B) {
	benchPlace(b, 4, 4, 4, 2, 2, 4096)
}
