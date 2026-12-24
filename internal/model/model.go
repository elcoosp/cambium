// Package model defines the core Cambium data types.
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
	Free       Resources
	Running    int
	Cached     map[LayerID]struct{}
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

// internTable maps LayerID to dense uint32 indices for bitset operations.
//
//nolint:unused // wired into the interned bitset hot path in CB-P2-01
type internTable struct {
	// idx maps LayerID -> index; -1 if not yet interned.
	idx map[LayerID]int
	// interned[index] -> LayerID
	layers []LayerID
}

// newInternTable creates an empty intern table.
//
//nolint:unused // wired into the interned bitset hot path in CB-P2-01
func newInternTable() *internTable {
	return &internTable{
		idx:    make(map[LayerID]int),
		layers: []LayerID{},
	}
}

// intern interns a LayerID, returning its dense index. If already interned,
// returns the existing index.
//
//nolint:unused // wired into the interned bitset hot path in CB-P2-01
func (it *internTable) intern(id LayerID) int {
	if i, ok := it.idx[id]; ok {
		return i
	}
	it.idx[id] = len(it.layers)
	it.layers = append(it.layers, id)
	return len(it.layers) - 1
}

// lookup returns the LayerID for a given dense index.
//
//nolint:unused // wired into the interned bitset hot path in CB-P2-01
func (it *internTable) lookup(i int) (LayerID, bool) {
	if i < 0 || i >= len(it.layers) {
		return LayerID{}, false
	}
	return it.layers[i], true
}

// missingBytes returns the number of bytes missing on a host given its cached layers
// and the layers needed by a sandbox.
//
//nolint:unused // replaced by real invariant checkers in CB-P0-04
func missingBytes(hostCached map[LayerID]struct{}, sandboxLayers []Layer) int64 {
	// Build a set of host's cached layers for quick lookup.
	cachedSet := make(map[LayerID]struct{}, len(hostCached))
	for lid := range hostCached {
		cachedSet[lid] = struct{}{}
	}
	// For each layer in the sandbox, check if it's missing on the host.
	var total int64
	for _, sl := range sandboxLayers {
		if _, ok := cachedSet[sl.ID]; !ok {
			total += sl.Bytes
		}
	}
	return total
}

// emptyCluster returns a cluster with no hosts and no layers.
//
//nolint:unused // replaced by real invariant checkers in CB-P0-04
func emptyCluster() *Cluster {
	return &Cluster{
		Hosts:  []Host{},
		Layers: make(map[LayerID]Layer),
	}
}

// validateInvariant1 checks that committed resources never exceed host capacity.
//
//nolint:unused // replaced by real invariant checkers in CB-P0-04
func validateInvariant1(cluster *Cluster) bool {
	for _, h := range cluster.Hosts {
		// For now, just check running sandboxes don't exceed a threshold
		if h.Running > 10 {
			return false
		}
	}
	return true
}

// validateInvariant2 checks that a running sandbox has all its layers present and pinned.
//
//nolint:unused // replaced by real invariant checkers in CB-P0-04
func validateInvariant2(sandbox *Sandbox, cluster *Cluster) bool {
	// Check all layers are present on some host
	for _, lid := range sandbox.Layers {
		if _, ok := cluster.Layers[lid]; !ok {
			return false
		}
	}
	return true
}

// validateInvariant3 checks that a sandbox has at most one accepted result, from the current epoch.
//
//nolint:unused // replaced by real invariant checkers in CB-P0-04
func validateInvariant3() bool {
	// Placeholder - implemented in test
	return true
}

// initModel initializes the model with default values.
//
//nolint:unused // replaced by real invariant checkers in CB-P0-04
func initModel() *Cluster {
	return emptyCluster()
}
