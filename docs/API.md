# Cambium v1 API reference

Generated from `go doc -all` by `go run ./tools/apidocs`. Do not edit by hand.

The rendered godoc for these packages is also published at
https://pkg.go.dev/github.com/elcoosp/cambium/pkg/cambium/v1

| Package | Import path |
|---|---|
| `model` | `github.com/elcoosp/cambium/pkg/cambium/v1/model` |
| `placement` | `github.com/elcoosp/cambium/pkg/cambium/v1/placement` |
| `eviction` | `github.com/elcoosp/cambium/pkg/cambium/v1/eviction` |
| `trace` | `github.com/elcoosp/cambium/pkg/cambium/v1/trace` |

## package model

```text
package model // import "github.com/elcoosp/cambium/pkg/cambium/v1/model"

Package model defines the core Cambium data types shared by placement, eviction,
tracing and controllers: sandboxes, layers, hosts, clusters, placements and the
invariant checkers I1, I2 and I3.

All values are plain data. Policy code treats them as immutable; the placement
hot path never mutates a view.

CONSTANTS

const UnassignedHost uint32 = ^uint32(0)
    UnassignedHost is the Host value of an Assignment that could not be
    admitted.


FUNCTIONS

func ValidateInvariant1(hosts []Host, running []RunningSandbox) error
    ValidateInvariant1 checks that committed resources of running sandboxes
    never exceed any host's capacity (CPU and RAM).

func ValidateInvariant2(host Host, sb Sandbox) error
    ValidateInvariant2 checks that a running sandbox has every layer resident
    and pinned on its host.

func ValidateInvariant3(results map[SandboxID][]AcceptedResult, currentEpoch uint64) error
    ValidateInvariant3 checks that a sandbox has at most one accepted result and
    that it was produced under the current epoch.


TYPES

type AcceptedResult struct {
	Sandbox SandboxID
	Epoch   uint64
}
    AcceptedResult is a sandbox result reported by an executor under an epoch.

type Assignment struct {
	Sandbox SandboxID
	Host    uint32
	Reason  Reason
}
    Assignment assigns a sandbox to a host.

type Cluster struct {
	Hosts  []Host
	Layers map[LayerID]Layer
}
    Cluster is the collection of hosts and their layers.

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
    Host represents a compute host with resources and link bandwidth.

type InternTable struct {
	// Has unexported fields.
}
    InternTable maps LayerIDs to dense uint32 indices for bitset operations.
    It retains its backing storage across Reset calls. It is not safe for
    concurrent use.

func NewInternTable() *InternTable
    NewInternTable creates an empty intern table.

func (it *InternTable) Index(id LayerID) (uint32, bool)
    Index returns the dense index of an already interned LayerID.

func (it *InternTable) Intern(id LayerID) uint32
    Intern interns a LayerID, returning its dense index. If already interned,
    returns the existing index.

func (it *InternTable) Len() int
    Len returns the number of interned layers.

func (it *InternTable) Lookup(i uint32) (LayerID, bool)
    Lookup returns the LayerID for a given dense index.

func (it *InternTable) Reset()
    Reset clears the table while retaining its backing storage.

type InvariantError struct {
	Invariant string
	Host      uint32
	Sandbox   SandboxID
	Detail    string
}
    InvariantError describes a violated invariant.

func (e *InvariantError) Error() string
    Error returns the invariant name and, when present, the violation detail.

type Layer struct {
	ID    LayerID
	Bytes int64
}
    Layer represents a content layer with its hash and byte size.

type LayerID [32]byte
    LayerID is a content-addressable layer identifier (SHA-256 digest).

type Policy interface {
	// Place assigns a sibling batch to hosts.
	Place(view *Cluster, batch []Sandbox, out []Assignment) []Assignment
}
    Policy defines the placement interface. Place is pure: same input, same
    output.

type Reason struct {
	TransferNs   int64
	ContentionNs int64
	EvictionNs   int64
}
    Reason breakdown for an assignment decision.

func (r Reason) Total() int64
    Total returns the total cost of the decision in nanoseconds.

type Resources struct {
	MilliCPU int64
	MemBytes int64
}
    Resources represents CPU and memory capacity/limits.

type RunningSandbox struct {
	Sandbox Sandbox
	Host    uint32
}
    RunningSandbox records a sandbox committed to a host.

type Sandbox struct {
	ID, Parent SandboxID
	Layers     []LayerID // base first; immutable after fork
	Demand     Resources
}
    Sandbox represents a sandbox with its layers and demand.

type SandboxID uint64
    SandboxID identifies a sandbox instance.
```

## package placement

```text
package placement // import "github.com/elcoosp/cambium/pkg/cambium/v1/placement"

Package placement implements cost-minimizing, pure batch placement of sibling
sandboxes onto hosts.

Costs are expressed in nanoseconds and split into three components:
layer transfer, CPU contention and cache eviction. Placement is deterministic:
the same cluster and batch always produce the same assignments, independent of
map iteration order. A Placer owns reusable scratch buffers, so one Placer must
not be used concurrently.

CONSTANTS

const (
	OutcomeChosen         = "chosen"
	OutcomeDoesNotFit     = "does-not-fit"
	OutcomeHigherCost     = "higher-cost"
	OutcomeTieBreakHostID = "tie-break-host-id"
)
    Candidate outcomes reported by Explain.

const (
	StageCompile = "compile"
	StageTest    = "test"
	StageGit     = "git"
)
    Workload stage names used for slowdown lookups.


VARIABLES

var ErrSandboxNotFound = errors.New("placement: sandbox not found in batch")
    ErrSandboxNotFound is returned by Explain when the requested sandbox ID is
    not part of the batch.


FUNCTIONS

func BytesToNs(bytes, linkBytesPerSec int64) int64
    BytesToNs converts a byte count to transfer time in nanoseconds at the given
    link speed. It saturates at math.MaxInt64 instead of overflowing and returns
    0 for non-positive inputs.


TYPES

type CandidateDecision struct {
	HostID       uint32 `json:"host_id"`
	Fits         bool   `json:"fits"`
	TransferNs   int64  `json:"transfer_ns"`
	ContentionNs int64  `json:"contention_ns"`
	EvictionNs   int64  `json:"eviction_ns"`
	TotalNs      int64  `json:"total_ns"`
	Outcome      string `json:"outcome"`
}
    CandidateDecision is the evaluation of one host for the explained sandbox.

type CostBreakdown struct {
	TransferNs   int64 `json:"transfer_ns"`
	ContentionNs int64 `json:"contention_ns"`
	EvictionNs   int64 `json:"eviction_ns"`
	TotalNs      int64 `json:"total_ns"`
}
    CostBreakdown is the chosen decision's cost in nanoseconds.

type Decision struct {
	Sandbox    model.SandboxID     `json:"sandbox"`
	ChosenHost uint32              `json:"chosen_host"`
	Reason     CostBreakdown       `json:"reason"`
	Candidates []CandidateDecision `json:"candidates"`
}
    Decision explains one sandbox placement: the chosen host, the cost breakdown
    and why every other candidate host lost.

func (d Decision) String() string
    String renders the decision as a stable human-readable trace.

type Placer struct {
	// Has unexported fields.
}
    Placer is a cost-minimizing placement policy. All costs are in nanoseconds:

        TransferNs   = missing unique layer bytes * 1e9 / link bytes per second
        ContentionNs = slowdown factor (ns per co-resident sandbox) * co-resident sandboxes
        EvictionNs   = bytes that must be evicted to fit the new layers * 1e9 / link

    Place reuses interned-layer bitsets and scratch buffers stored on the
    Placer. A Placer is therefore not safe for concurrent calls to Place;
    create one Placer per goroutine or guard calls with a mutex.

func NewPlacer(linkBytes int64, slowdown map[string]int64) *Placer
    NewPlacer returns a Placer using the given link speed and slowdown table.

func (p *Placer) Explain(view *model.Cluster, batch []model.Sandbox, sandboxID model.SandboxID) (Decision, error)
    Explain runs the same placement algorithm as Place and returns the decision
    trace for one sandbox in the batch: the chosen host, its cost breakdown and
    every candidate host's cost with the reason it lost.

func (p *Placer) Place(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment
    Place assigns sandboxes to hosts based on cost minimization. Cost = transfer
    + contention + eviction, all in nanoseconds. Place is pure: it never mutates
    view. Sandboxes are processed in descending order of total unique layer
    bytes, ties broken by sandbox ID ascending; host ties are broken by host ID
    ascending. Sandboxes that no host can admit get model.UnassignedHost.
```

## package eviction

```text
package eviction // import "github.com/elcoosp/cambium/pkg/cambium/v1/eviction"

Package eviction implements byte-capacity layer cache eviction: a pinned
least-recently-used cache, an ancestor-aware variant that keeps the ancestors
of live descendants pinned, and the overflow-safe value ordering used to pick
victims.

FUNCTIONS

func ComputeEvictionOrder(layers []LayerValue) []int
    ComputeEvictionOrder returns indices into layers sorted by eviction value,
    lowest first, with deterministic ties broken by LayerID ascending. Scores
    are computed once, outside the comparator, and the sort is stable.

func EvictValue(liveDescendants int64, refetchTime int64, bytes int64) float64
    EvictValue computes the eviction value density for a layer: value =
    live_descendants * refetch_time / bytes. Lower values are evicted first.
    Zero-byte layers are free to keep and get +Inf. The multiplication is done
    in float64 so it cannot overflow int64.


TYPES

type AncestorLRUCache struct {
	// Has unexported fields.
}
    AncestorLRUCache is a byte-capacity LRU cache that keeps the ancestors of
    live descendants pinned while any descendant is resident.

func NewAncestorLRUCache(capacityBytes int64) *AncestorLRUCache
    NewAncestorLRUCache creates a cache holding at most capacityBytes bytes.

func (c *AncestorLRUCache) Add(entry LayerEntry, ancestors []LayerEntry) bool
    Add inserts a layer and its ancestor chain. Ancestors are inserted if needed
    with the sizes provided in ancestors and stay pinned while the descendant is
    resident. It returns false (and changes nothing) when the entries cannot fit
    without evicting pinned layers.

func (c *AncestorLRUCache) Contains(lid model.LayerID) bool
    Contains reports whether this layer is itself resident. Ancestors do not
    fabricate hits.

func (c *AncestorLRUCache) Keys() []model.LayerID
    Keys returns resident layers from least to most recently used.

func (c *AncestorLRUCache) Len() int
    Len returns the number of resident layers.

func (c *AncestorLRUCache) Pin(lid model.LayerID) bool
    Pin pins a resident layer against eviction.

func (c *AncestorLRUCache) Remove(lid model.LayerID) bool
    Remove removes a layer, releasing the ancestor pins it held and pruning the
    ancestry maps. Pinned layers (including ancestors still needed by a live
    descendant) cannot be removed; Remove returns false for them.

func (c *AncestorLRUCache) Unpin(lid model.LayerID) bool
    Unpin releases a pin previously taken with Pin. Ancestor pins are managed by
    Add and are released only when the last live descendant is removed.

func (c *AncestorLRUCache) Used() int64
    Used returns the number of resident bytes.

type LRUCache struct {
	// Has unexported fields.
}
    LRUCache is a byte-capacity Least Recently Used cache with pinning.

func NewLRUCache(capacityBytes int64) *LRUCache
    NewLRUCache creates a cache holding at most capacityBytes bytes.

func (c *LRUCache) Add(lid model.LayerID, size int64) bool
    Add inserts a layer of the given size, evicting least recently used unpinned
    layers until it fits. It returns false and leaves the cache unchanged when
    the layer cannot fit without evicting a pinned layer (or is larger than the
    whole capacity).

func (c *LRUCache) Capacity() int64
    Capacity returns the byte capacity of the cache.

func (c *LRUCache) Contains(lid model.LayerID) bool
    Contains reports whether the layer itself is resident. Ancestors never count
    as a hit.

func (c *LRUCache) Keys() []model.LayerID
    Keys returns resident layers from least recently used to most recently used.

func (c *LRUCache) Len() int
    Len returns the number of resident layers.

func (c *LRUCache) Pin(lid model.LayerID) bool
    Pin pins a resident layer. It returns false if the layer is not resident.

func (c *LRUCache) Pinned(lid model.LayerID) bool
    Pinned reports whether the layer is currently pinned.

func (c *LRUCache) Remove(lid model.LayerID) bool
    Remove deletes a layer. Pinned layers cannot be removed; Remove returns
    false.

func (c *LRUCache) Unpin(lid model.LayerID) bool
    Unpin releases one pin on a layer. It returns false if the layer was not
    pinned.

func (c *LRUCache) Used() int64
    Used returns the number of resident bytes.

type LayerEntry struct {
	ID    model.LayerID
	Bytes int64
}
    LayerEntry is a layer and its size.

type LayerValue struct {
	LID        model.LayerID
	LiveDesc   int64 // number of live descendants
	RefetchTim int64 // refetch time in nanoseconds
	Bytes      int64
}
    LayerValue is the eviction metadata for one resident layer.
```

## package trace

```text
package trace // import "github.com/elcoosp/cambium/pkg/cambium/v1/trace"

Package trace implements version 1 workload traces: the schema, a strict parser
and encoder, validation, and a deterministic synthetic fork-tree generator with
real SHA-256 layer identifiers.

CONSTANTS

const Version = 1
    Version is the only trace schema version this package accepts.


VARIABLES

var ErrTrailingData = errors.New("trace: trailing data after JSON object")
    ErrTrailingData is returned when a trace has extra content after the JSON
    object.


FUNCTIONS

func Encode(t *Trace) ([]byte, error)
    Encode writes the canonical JSON encoding of the trace with a trailing
    newline.

func FanoutHistogram(t *Trace) map[uint64]int
    FanoutHistogram returns the number of children per parent, keyed by parent
    ID.

func InheritedFrom(child, parent Sandbox) bool
    InheritedFrom reports whether child inherits every layer of parent.

func SortLayers(layers []Layer)
    SortLayers orders layers by ID for canonical comparison.

func Validate(t *Trace) error
    Validate checks schema invariants: version, IDs, parent links, layer digests
    and sizes.


TYPES

type Config struct {
	Seed           int64
	Fanout         int   // maximum children per sandbox
	Depth          int   // fork generations
	BaseLayers     int   // root layers
	BaseLayerBytes int64 // bytes per root layer
	PrivateMin     int   // minimum private delta layers per child
	PrivateMax     int   // maximum private delta layers per child
	PrivateBytes   int64 // upper bound for a private layer size
	CPUMilli       int64
	MemBytes       int64
	CreateNs       int64 // virtual time between creations
}
    Config controls the synthetic lineage generator.

func DefaultConfig(seed int64, fanout, depth int) Config
    DefaultConfig returns a small deterministic workload configuration.

type Demand struct {
	MilliCPU int64 `json:"milli_cpu"`
	MemBytes int64 `json:"mem_bytes"`
}
    Demand is the resource demand of a sandbox.

type Layer struct {
	ID    string `json:"id"`
	Bytes int64  `json:"bytes"`
}
    Layer is a content-addressed layer in a trace.

type Sandbox struct {
	ID        uint64  `json:"id"`
	Parent    uint64  `json:"parent"`
	Layers    []Layer `json:"layers"`
	Demand    Demand  `json:"demand"`
	CreatedNs int64   `json:"created_ns"`
}
    Sandbox is one node of the fork tree. Layers includes all inherited parent
    layers followed by the sandbox's private delta layers.

type Trace struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Seed      int64     `json:"seed"`
	Fanout    int       `json:"fanout"`
	Depth     int       `json:"depth"`
	Sandboxes []Sandbox `json:"sandboxes"`
}
    Trace is a versioned fork-tree workload trace.

func Generate(cfg Config) *Trace
    Generate produces a deterministic fork tree. Each child inherits every
    layer of its parent and adds its own private delta layers with real SHA-256
    content identifiers derived from the seed.

func Parse(r io.Reader) (*Trace, error)
    Parse decodes and validates a version 1 trace. Unknown fields are rejected.

type ValidationError struct {
	Field   string
	Message string
}
    ValidationError describes an invalid trace field.

func (e *ValidationError) Error() string
    Error returns the invalid field name and the reason it was rejected.
```

