// Package placement implements cost-minimizing, pure batch placement of
// sibling sandboxes onto hosts.
//
// Costs are expressed in nanoseconds and split into three components: layer
// transfer, CPU contention and cache eviction. Placement is deterministic:
// the same cluster and batch always produce the same assignments, independent
// of map iteration order. A [Placer] owns reusable scratch buffers, so one
// Placer must not be used concurrently.
package placement

import (
	"math"
	"math/bits"
	"sort"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// Placer is a cost-minimizing placement policy.
// All costs are in nanoseconds:
//
//	TransferNs   = missing unique layer bytes * 1e9 / link bytes per second
//	ContentionNs = slowdown factor (ns per co-resident sandbox) * co-resident sandboxes
//	EvictionNs   = bytes that must be evicted to fit the new layers * 1e9 / link
//
// Place reuses interned-layer bitsets and scratch buffers stored on the Placer.
// A Placer is therefore not safe for concurrent calls to Place; create one
// Placer per goroutine or guard calls with a mutex.
type Placer struct {
	linkBytes int64
	slowdown  map[string]int64

	intern     *model.InternTable
	layerBytes []int64
	scratch    scratch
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

// hostState is the mutable per-host state for one Place call.
type hostState struct {
	free      model.Resources
	running   int
	cachedB   int64
	inflightB int64
	cacheCap  int64
}

// scratch holds the reusable buffers owned by a Placer.
type scratch struct {
	states       []hostState
	cachedBits   []uint64
	inflightBits []uint64
	batchBits    []uint64
	work         []uint64
	bestPending  []uint64
	order        []int
	orderBytes   []int64
	sorter       sandboxSorter
}

// sandboxSorter orders batch indices by unique layer bytes descending, then
// sandbox ID ascending. It implements sort.Interface on a preallocated value so
// Place does not allocate a closure.
type sandboxSorter struct {
	order []int
	bytes []int64
	batch []model.Sandbox
}

func (s *sandboxSorter) Len() int { return len(s.order) }

func (s *sandboxSorter) Less(i, j int) bool {
	a, b := s.order[i], s.order[j]
	if s.bytes[a] != s.bytes[b] {
		return s.bytes[a] > s.bytes[b]
	}
	return s.batch[a].ID < s.batch[b].ID
}

func (s *sandboxSorter) Swap(i, j int) { s.order[i], s.order[j] = s.order[j], s.order[i] }

func ensure[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

// internLayer interns id and records its byte size the first time it is seen.
// It returns the dense index.
func (p *Placer) internLayer(it *model.InternTable, layers map[model.LayerID]model.Layer, id model.LayerID) uint32 {
	before := it.Len()
	i := it.Intern(id)
	if it.Len() != before {
		p.layerBytes = append(p.layerBytes, layers[id].Bytes)
	}
	return i
}

// Place assigns sandboxes to hosts based on cost minimization.
// Cost = transfer + contention + eviction, all in nanoseconds.
// Place is pure: it never mutates view. Sandboxes are processed in descending
// order of total unique layer bytes, ties broken by sandbox ID ascending; host
// ties are broken by host ID ascending. Sandboxes that no host can admit get
// model.UnassignedHost.
func (p *Placer) Place(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	return p.place(view, batch, out, nil)
}

func (p *Placer) place(view *model.Cluster, batch []model.Sandbox, out []model.Assignment, capture *explainCapture) []model.Assignment {
	if len(batch) == 0 {
		return out
	}
	if len(out) < len(batch) {
		out = make([]model.Assignment, len(batch))
	}
	if len(view.Hosts) == 0 {
		for i, sb := range batch {
			out[i] = model.Assignment{Sandbox: sb.ID, Host: model.UnassignedHost}
		}
		return out
	}
	link := p.linkBytes
	if link <= 0 {
		link = 1
	}
	var slowdown int64
	if p.slowdown != nil {
		if f := p.slowdown[StageCompile]; f > 0 {
			slowdown = f
		}
	}

	if p.intern == nil {
		p.intern = model.NewInternTable()
	}
	intern := p.intern
	intern.Reset()
	p.layerBytes = p.layerBytes[:0]

	hosts := view.Hosts
	for hi := range hosts {
		for id := range hosts[hi].Cached {
			p.internLayer(intern, view.Layers, id)
		}
	}
	for bi := range batch {
		for _, id := range batch[bi].Layers {
			p.internLayer(intern, view.Layers, id)
		}
	}
	words := (intern.Len() + 63) / 64

	sc := &p.scratch
	cachedBits := ensure(sc.cachedBits, len(hosts)*words)
	sc.cachedBits = cachedBits
	inflightBits := ensure(sc.inflightBits, len(hosts)*words)
	sc.inflightBits = inflightBits
	for i := range cachedBits {
		cachedBits[i] = 0
	}
	for i := range inflightBits {
		inflightBits[i] = 0
	}

	states := ensure(sc.states, len(hosts))
	sc.states = states
	for hi := range hosts {
		h := &hosts[hi]
		st := &states[hi]
		*st = hostState{free: h.Free, running: h.Running, cacheCap: math.MaxInt64}
		if h.CacheBytes <= math.MaxInt64 {
			st.cacheCap = int64(h.CacheBytes)
		}
		base := hi * words
		for id := range h.Cached {
			idx, _ := intern.Index(id)
			cachedBits[base+int(idx>>6)] |= uint64(1) << (idx & 63)
			st.cachedB += p.layerBytes[idx]
		}
	}

	batchBits := ensure(sc.batchBits, len(batch)*words)
	sc.batchBits = batchBits
	orderBytes := ensure(sc.orderBytes, len(batch))
	sc.orderBytes = orderBytes
	order := ensure(sc.order, len(batch))
	sc.order = order
	for bi := range batch {
		base := bi * words
		for w := 0; w < words; w++ {
			batchBits[base+w] = 0
		}
		var total int64
		for _, id := range batch[bi].Layers {
			idx, _ := intern.Index(id)
			w := base + int(idx>>6)
			mask := uint64(1) << (idx & 63)
			if batchBits[w]&mask == 0 {
				batchBits[w] |= mask
				total += p.layerBytes[idx]
			}
		}
		orderBytes[bi] = total
		order[bi] = bi
	}
	sc.sorter = sandboxSorter{order: order, bytes: orderBytes, batch: batch}
	sort.Sort(&sc.sorter)

	work := ensure(sc.work, words)
	sc.work = work
	bestPending := ensure(sc.bestPending, words)
	sc.bestPending = bestPending

	for _, idx := range order {
		sb := batch[idx]
		sbBits := batchBits[idx*words : idx*words+words]
		best := -1
		bestHostID := uint32(math.MaxUint32)
		bestTotal := int64(math.MaxInt64)
		var bestReason model.Reason
		var bestPendingBytes int64
		recording := capture != nil && sb.ID == capture.sandboxID

		for hi := range hosts {
			host := &hosts[hi]
			st := &states[hi]
			if !fits(st.free, sb.Demand) {
				if recording {
					capture.addNotFit(host.ID)
				}
				continue
			}
			cb := cachedBits[hi*words : hi*words+words]
			ib := inflightBits[hi*words : hi*words+words]
			for w := 0; w < words; w++ {
				work[w] = sbBits[w] &^ cb[w] &^ ib[w]
			}
			pendingBytes := sumBits(work, p.layerBytes)
			transfer := BytesToNs(pendingBytes, link)
			eviction := BytesToNs(st.evictionBytes(pendingBytes), link)
			contention := slowdown * int64(st.running)
			reason := model.Reason{
				TransferNs:   transfer,
				ContentionNs: contention,
				EvictionNs:   eviction,
			}
			total := reason.Total()
			if recording {
				capture.addEvaluated(host.ID, reason, total)
			}
			if best < 0 || total < bestTotal || (total == bestTotal && host.ID < bestHostID) {
				copy(bestPending, work)
				bestPendingBytes = pendingBytes
				best = hi
				bestHostID = host.ID
				bestTotal = total
				bestReason = reason
			}
		}
		if recording {
			chosenHost := model.UnassignedHost
			var chosenReason model.Reason
			if best >= 0 {
				chosenHost = hosts[best].ID
				chosenReason = bestReason
			}
			capture.finish(chosenHost, chosenReason)
		}

		if best < 0 {
			out[idx] = model.Assignment{Sandbox: sb.ID, Host: model.UnassignedHost}
			continue
		}

		st := &states[best]
		st.free.MilliCPU -= sb.Demand.MilliCPU
		st.free.MemBytes -= sb.Demand.MemBytes
		st.running++
		base := best * words
		for w := 0; w < words; w++ {
			inflightBits[base+w] |= bestPending[w]
		}
		st.inflightB += bestPendingBytes
		st.rebalance()

		out[idx] = model.Assignment{
			Sandbox: sb.ID,
			Host:    hosts[best].ID,
			Reason:  bestReason,
		}
	}
	return out
}

// sumBits returns the sum of sizes for every set bit in words. Order is fixed
// (low index to high), but int64 addition is commutative so the result never
// depends on intern index assignment.
func sumBits(words []uint64, sizes []int64) int64 {
	var total int64
	for wi, w := range words {
		base := wi * 64
		for w != 0 {
			tz := bits.TrailingZeros64(w)
			total += sizes[base+tz]
			w &= w - 1
		}
	}
	return total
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
