// Package placement implements the placement component.
package placement

import (
	"math"
	"math/bits"
	"sort"

	"github.com/elcoosp/cambium/internal/model"
)

// Placer is a cost-minimizing placement policy.
// All costs are in nanoseconds:
//
//	TransferNs   = missing unique layer bytes * 1e9 / link bytes per second
//	ContentionNs = slowdown factor (ns per co-resident sandbox) * co-resident sandboxes
//	EvictionNs   = bytes that must be evicted to fit the new layers * 1e9 / link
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

// BytesToNs converts a byte count to transfer time in nanoseconds at the given
// link speed. It saturates at math.MaxInt64 instead of overflowing and returns 0
// for non-positive inputs.
func BytesToNs(bytes, linkBytesPerSec int64) int64 {
	if bytes <= 0 || linkBytesPerSec <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(bytes), 1_000_000_000)
	if hi >= uint64(linkBytesPerSec) {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, uint64(linkBytesPerSec))
	if q > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(q)
}

type hostState struct {
	free      model.Resources
	running   int
	cached    map[model.LayerID]struct{}
	inflight  map[model.LayerID]struct{}
	cachedB   int64
	inflightB int64
	cacheCap  int64
}

// Place assigns sandboxes to hosts based on cost minimization.
// Cost = transfer + contention + eviction, all in nanoseconds.
// Place is pure: it never mutates view. Sandboxes are processed in descending
// order of total unique layer bytes, ties broken by sandbox ID ascending; host
// ties are broken by host ID ascending. Sandboxes that no host can admit get
// model.UnassignedHost.
func (p *Placer) Place(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	if len(out) < len(batch) {
		out = make([]model.Assignment, len(batch))
	}
	link := p.linkBytes
	if link <= 0 {
		link = 1
	}
	slowdown := int64(0)
	if p.slowdown != nil {
		if f := p.slowdown[StageCompile]; f > 0 {
			slowdown = f
		}
	}

	states := make([]hostState, len(view.Hosts))
	for i := range view.Hosts {
		h := &view.Hosts[i]
		st := &states[i]
		st.free = h.Free
		st.running = h.Running
		st.cached = h.Cached
		st.inflight = make(map[model.LayerID]struct{})
		st.cachedB = cachedBytes(h.Cached, view.Layers)
		st.cacheCap = math.MaxInt64
		if h.CacheBytes <= math.MaxInt64 {
			st.cacheCap = int64(h.CacheBytes) //nolint:gosec // bounded by the check above
		}
	}

	order := make([]int, len(batch))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		sa, sb := batch[order[a]], batch[order[b]]
		ba, bb := sandboxBytes(sa, view.Layers), sandboxBytes(sb, view.Layers)
		if ba != bb {
			return ba > bb
		}
		return sa.ID < sb.ID
	})

	for _, idx := range order {
		sb := batch[idx]
		best := -1
		bestHostID := uint32(math.MaxUint32)
		var bestReason model.Reason
		var bestPending []model.LayerID

		for hi := range view.Hosts {
			host := &view.Hosts[hi]
			st := &states[hi]
			if !fits(st.free, sb.Demand) {
				continue
			}

			missing := p.missingLayers(sb.Layers, st.cached, st.inflight, view.Layers)
			transfer := BytesToNs(missing.bytes-missing.inflightBytes, link)

			evictBytes := st.evictionBytes(missing.bytes - missing.inflightBytes)
			eviction := BytesToNs(evictBytes, link)

			contention := slowdown * int64(st.running)

			reason := model.Reason{
				TransferNs:   transfer,
				ContentionNs: contention,
				EvictionNs:   eviction,
			}
			if best < 0 || reason.Total() < bestReason.Total() ||
				(reason.Total() == bestReason.Total() && host.ID < bestHostID) {
				best = hi
				bestHostID = host.ID
				bestReason = reason
				bestPending = missing.layers
			}
		}

		if best < 0 {
			out[idx] = model.Assignment{Sandbox: sb.ID, Host: model.UnassignedHost}
			continue
		}

		st := &states[best]
		st.free.MilliCPU -= sb.Demand.MilliCPU
		st.free.MemBytes -= sb.Demand.MemBytes
		st.running++
		for _, lid := range bestPending {
			if _, ok := st.cached[lid]; ok {
				continue
			}
			if _, ok := st.inflight[lid]; ok {
				continue
			}
			st.inflight[lid] = struct{}{}
			st.inflightB += view.Layers[lid].Bytes
		}
		st.rebalance()

		out[idx] = model.Assignment{
			Sandbox: sb.ID,
			Host:    view.Hosts[best].ID,
			Reason:  bestReason,
		}
	}
	return out
}

// rebalance keeps cached + in-flight bytes within the host cache capacity by
// evicting the oldest cached bytes first.
func (st *hostState) rebalance() {
	if st.cacheCap <= 0 {
		return
	}
	over := st.cachedB + st.inflightB - st.cacheCap
	if over > 0 {
		if over > st.cachedB {
			over = st.cachedB
		}
		st.cachedB -= over
	}
}

func (st *hostState) evictionBytes(newCachedBytes int64) int64 {
	if st.cacheCap <= 0 {
		return 0
	}
	if newCachedBytes < 0 {
		newCachedBytes = 0
	}
	need := st.cachedB + newCachedBytes - st.cacheCap
	if need <= 0 {
		return 0
	}
	if need > st.cachedB {
		return st.cachedB
	}
	return need
}

func fits(free, demand model.Resources) bool {
	if free.MilliCPU < 0 || free.MemBytes < 0 {
		return false
	}
	return free.MilliCPU >= demand.MilliCPU && free.MemBytes >= demand.MemBytes
}

type missingInfo struct {
	layers        []model.LayerID
	bytes         int64
	inflightBytes int64
}

func (p *Placer) missingLayers(layers []model.LayerID, cached, inflight map[model.LayerID]struct{}, all map[model.LayerID]model.Layer) missingInfo {
	info := missingInfo{}
	_ = p
	seen := make(map[model.LayerID]struct{}, len(layers))
	for _, lid := range layers {
		if _, dup := seen[lid]; dup {
			continue
		}
		seen[lid] = struct{}{}
		if _, ok := cached[lid]; ok {
			continue
		}
		sz := all[lid].Bytes
		if _, ok := inflight[lid]; ok {
			info.bytes += sz
			info.inflightBytes += sz
			continue
		}
		info.layers = append(info.layers, lid)
		info.bytes += sz
	}
	return info
}

func sandboxBytes(sb model.Sandbox, layers map[model.LayerID]model.Layer) int64 {
	var total int64
	seen := make(map[model.LayerID]struct{}, len(sb.Layers))
	for _, lid := range sb.Layers {
		if _, dup := seen[lid]; dup {
			continue
		}
		seen[lid] = struct{}{}
		total += layers[lid].Bytes
	}
	return total
}

func cachedBytes(cached map[model.LayerID]struct{}, layers map[model.LayerID]model.Layer) int64 {
	var total int64
	for lid := range cached {
		total += layers[lid].Bytes
	}
	return total
}
