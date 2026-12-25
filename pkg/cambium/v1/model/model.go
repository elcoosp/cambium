// Package model defines the core Cambium data types shared by placement,
// eviction, tracing and controllers: sandboxes, layers, hosts, clusters,
// placements and the invariant checkers I1, I2 and I3.
//
// All values are plain data. Policy code treats them as immutable; the
// placement hot path never mutates a view.
package model

// SandboxID identifies a sandbox instance.
type SandboxID uint64

// LayerID is a content-addressable layer identifier (SHA-256 digest).
type LayerID [32]byte

// Layer represents a content layer with its hash and byte size.
type Layer struct {
	ID    LayerID
	Bytes int64
}

// Resources represents CPU and memory capacity/limits.
type Resources struct {
	MilliCPU int64
	MemBytes int64
}

// Sandbox represents a sandbox with its layers and demand.
type Sandbox struct {
	ID, Parent SandboxID
	Layers     []LayerID // base first; immutable after fork
	Demand     Resources
}

// Host represents a compute host with resources and link bandwidth.
type Host struct {
	ID         uint32
	Capacity   Resources
	Free       Resources
	Running    int
	Cached     map[LayerID]struct{}
	Pinned     map[LayerID]struct{}
	LinkBytes  int64  // bytes per second
	CacheBytes uint64 // layer cache capacity in bytes
}

// Cluster is the collection of hosts and their layers.
type Cluster struct {
	Hosts  []Host
	Layers map[LayerID]Layer
}

// Reason breakdown for an assignment decision.
type Reason struct {
	TransferNs   int64
	ContentionNs int64
	EvictionNs   int64
}

// Total returns the total cost of the decision in nanoseconds.
func (r Reason) Total() int64 {
	return r.TransferNs + r.ContentionNs + r.EvictionNs
}

// UnassignedHost is the Host value of an Assignment that could not be admitted.
const UnassignedHost uint32 = ^uint32(0)

// Assignment assigns a sandbox to a host.
type Assignment struct {
	Sandbox SandboxID
	Host    uint32
	Reason  Reason
}

// Policy defines the placement interface. Place is pure: same input, same output.
type Policy interface {
	// Place assigns a sibling batch to hosts.
	Place(view *Cluster, batch []Sandbox, out []Assignment) []Assignment
}

// InternTable maps LayerIDs to dense uint32 indices for bitset operations.
// It retains its backing storage across Reset calls. It is not safe for
// concurrent use.
type InternTable struct {
	// idx maps LayerID -> dense index.
	idx map[LayerID]uint32
	// layers[index] -> LayerID.
	layers []LayerID
}

// NewInternTable creates an empty intern table.
func NewInternTable() *InternTable {
	return &InternTable{idx: make(map[LayerID]uint32)}
}

// Intern interns a LayerID, returning its dense index. If already interned,
// returns the existing index.
func (it *InternTable) Intern(id LayerID) uint32 {
	if i, ok := it.idx[id]; ok {
		return i
	}
	i := uint32(len(it.layers)) //nolint:gosec // intern tables stay far below 2^32 entries
	it.idx[id] = i
	it.layers = append(it.layers, id)
	return i
}

// Index returns the dense index of an already interned LayerID.
func (it *InternTable) Index(id LayerID) (uint32, bool) {
	i, ok := it.idx[id]
	return i, ok
}

// Lookup returns the LayerID for a given dense index.
func (it *InternTable) Lookup(i uint32) (LayerID, bool) {
	if uint64(i) >= uint64(len(it.layers)) {
		return LayerID{}, false
	}
	return it.layers[i], true
}

// Len returns the number of interned layers.
func (it *InternTable) Len() int {
	return len(it.layers)
}

// Reset clears the table while retaining its backing storage.
func (it *InternTable) Reset() {
	clear(it.idx)
	it.layers = it.layers[:0]
}

// RunningSandbox records a sandbox committed to a host.
type RunningSandbox struct {
	Sandbox Sandbox
	Host    uint32
}

// AcceptedResult is a sandbox result reported by an executor under an epoch.
type AcceptedResult struct {
	Sandbox SandboxID
	Epoch   uint64
}

// InvariantError describes a violated invariant.
type InvariantError struct {
	Invariant string
	Host      uint32
	Sandbox   SandboxID
	Detail    string
}

// Error returns the invariant name and, when present, the violation detail.
func (e *InvariantError) Error() string {
	if e.Detail != "" {
		return e.Invariant + ": " + e.Detail
	}
	return e.Invariant + " violated"
}

// ValidateInvariant1 checks that committed resources of running sandboxes never
// exceed any host's capacity (CPU and RAM).
func ValidateInvariant1(hosts []Host, running []RunningSandbox) error {
	committed := make(map[uint32]Resources, len(hosts))
	for _, rs := range running {
		c := committed[rs.Host]
		c.MilliCPU += rs.Sandbox.Demand.MilliCPU
		c.MemBytes += rs.Sandbox.Demand.MemBytes
		committed[rs.Host] = c
	}
	for _, h := range hosts {
		c := committed[h.ID]
		if h.Capacity.MilliCPU > 0 && c.MilliCPU > h.Capacity.MilliCPU {
			return &InvariantError{Invariant: "I1", Host: h.ID, Detail: "committed CPU exceeds capacity"}
		}
		if h.Capacity.MemBytes > 0 && c.MemBytes > h.Capacity.MemBytes {
			return &InvariantError{Invariant: "I1", Host: h.ID, Detail: "committed memory exceeds capacity"}
		}
	}
	return nil
}

// ValidateInvariant2 checks that a running sandbox has every layer resident and
// pinned on its host.
func ValidateInvariant2(host Host, sb Sandbox) error {
	for _, lid := range sb.Layers {
		if _, ok := host.Cached[lid]; !ok {
			return &InvariantError{Invariant: "I2", Host: host.ID, Sandbox: sb.ID, Detail: "layer not resident"}
		}
		if _, ok := host.Pinned[lid]; !ok {
			return &InvariantError{Invariant: "I2", Host: host.ID, Sandbox: sb.ID, Detail: "layer not pinned"}
		}
	}
	return nil
}

// ValidateInvariant3 checks that a sandbox has at most one accepted result and
// that it was produced under the current epoch.
func ValidateInvariant3(results map[SandboxID][]AcceptedResult, currentEpoch uint64) error {
	for sb, list := range results {
		if len(list) > 1 {
			return &InvariantError{Invariant: "I3", Sandbox: sb, Detail: "more than one accepted result"}
		}
		for _, r := range list {
			if r.Epoch != currentEpoch {
				return &InvariantError{Invariant: "I3", Sandbox: sb, Detail: "stale epoch result accepted"}
			}
		}
	}
	return nil
}
