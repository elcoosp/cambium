// Package placement implements the placement component.
package placement

import (
	"sort"

	"github.com/elcoosp/cambium/internal/model"
)

// Placer is a cost-minimizing placement policy.
type Placer struct {
	linkBytes int64
	slowdown  map[string]int64
}

// Workload stage names used for slowdown lookups.
const (
	StageCompile = "compile"
	StageTest    = "test"
	StageGit     = "git"
)

// NewPlacer returns a Placer using the given link speed and slowdown table.
func NewPlacer(linkBytes int64, slowdown map[string]int64) *Placer {
	return &Placer{linkBytes: linkBytes, slowdown: slowdown}
}

// Place assigns sandboxes to hosts based on cost minimization.
// Cost = transfer + contention + eviction
// Sandboxes are processed largest-first by layer count, ties broken by ID.
func (p *Placer) Place(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}

	// Sort sandboxes by number of layers (largest first), ties by ID descending
	sandboxIndices := make([]int, len(batch))
	for i := range sandboxIndices {
		sandboxIndices[i] = i
	}
	sort.Slice(sandboxIndices, func(i, j int) bool {
		si, sj := batch[sandboxIndices[i]], batch[sandboxIndices[j]]
		if len(si.Layers) != len(sj.Layers) {
			return len(si.Layers) > len(sj.Layers)
		}
		return si.ID > sj.ID
	})

	// Track "in-flight" layers per host (layers assigned but not yet available)
	hostLayerCount := make(map[uint32]int)

	for _, idx := range sandboxIndices {
		sb := batch[idx]
		if idx >= len(out) {
			break
		}

		bestH := -1
		bestCost := int64(^uint64(0) >> 1) // very large int64 sentinel
		var bestTransfer, bestContention int64

		for hIdx, host := range view.Hosts {
			// Transfer: bytes missing on host / link speed
			missing := p.missingBytes(sb.Layers, host.Cached)
			// Avoid division by zero: default link speed to 1
			linkSpeed := p.linkBytes
			if linkSpeed == 0 {
				linkSpeed = 1
			}
			transfer := int64(float64(missing) / float64(linkSpeed))

			// Contention: slowdown * (running + already assigned + 1)
			// Contention: slowdown * (running + already assigned + 1)
			// Default to 1 if stage not in slowdown map to avoid zero contention
			slowdownFactor := p.slowdown[StageCompile]
			if slowdownFactor == 0 {
				slowdownFactor = 1 // default fallback
			}
			contention := slowdownFactor * int64(host.Running+hostLayerCount[host.ID]+1)

			// Eviction: refetch cost of layers that must be evicted
			eviction := p.evictionCost(sb.Layers, host.Cached)

			cost := transfer + contention + eviction

			if cost < bestCost {
				bestCost = cost
				bestH = hIdx
				bestTransfer = transfer
				bestContention = contention
			}
		}

		if bestH >= 0 {
			host := &view.Hosts[bestH]
			// Mark layers as "in flight" on this host
			hostLayerCount[host.ID] += len(sb.Layers)

			out[idx] = model.Assignment{
				Sandbox: sb.ID,
				Host:    host.ID,
				Reason: model.Reason{
					TransferNs:   bestTransfer,
					ContentionNs: bestContention,
					EvictionNs:   p.evictionCost(sb.Layers, host.Cached),
				},
			}
		}
	}

	return out
}

// missingBytes returns the number of bytes missing from host cache for the given sandbox layers.
func (p *Placer) missingBytes(sandboxLayers []model.LayerID, hostCached map[model.LayerID]struct{}) int64 {
	var total int64
	cached := make(map[model.LayerID]struct{}, len(hostCached))
	for lid := range hostCached {
		cached[lid] = struct{}{}
	}
	for _, lid := range sandboxLayers {
		if _, ok := cached[lid]; !ok {
			total += 32 // each LayerID is 32 bytes (SHA-256)
		}
	}
	return total
}

// evictionCost returns the eviction cost for layers that must be evicted from host cache.
func (p *Placer) evictionCost(sandboxLayers []model.LayerID, hostCached map[model.LayerID]struct{}) int64 {
	var total int64
	cached := make(map[model.LayerID]struct{}, len(hostCached))
	for lid := range hostCached {
		cached[lid] = struct{}{}
	}
	for _, sl := range sandboxLayers {
		if _, ok := cached[sl]; ok {
			linkSpeed := p.linkBytes
			if linkSpeed == 0 {
				linkSpeed = 1
			}
			total += 32 / linkSpeed
		}
	}
	return total
}
