package sim

import (
	"encoding/hex"
	"errors"
	"fmt"
	"sort"

	"github.com/elcoosp/cambium/internal/metrics"
	"github.com/elcoosp/cambium/internal/policy"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

// Scenario is a trace plus a host cluster and link configuration.
type Scenario struct {
	Trace           *trace.Trace
	Hosts           []model.Host
	LinkBytesPerSec int64
	Slowdown        map[string]int64
}

// NewScenario builds a homogeneous cluster for the given trace.
func NewScenario(tr *trace.Trace, hostCount int, linkBytes, cacheBytes int64, slowdown map[string]int64) *Scenario {
	if hostCount < 1 {
		hostCount = 1
	}
	hosts := make([]model.Host, hostCount)
	for i := range hosts {
		capacity := model.Resources{MilliCPU: 64_000, MemBytes: 64 << 30}
		hosts[i] = model.Host{
			ID:         uint32(i + 1),
			Capacity:   capacity,
			Free:       capacity,
			Cached:     map[model.LayerID]struct{}{},
			Pinned:     map[model.LayerID]struct{}{},
			LinkBytes:  linkBytes,
			CacheBytes: uint64(cacheBytes), //nolint:gosec // non-negative CLI value
		}
	}
	return &Scenario{
		Trace:           tr,
		Hosts:           hosts,
		LinkBytesPerSec: linkBytes,
		Slowdown:        slowdown,
	}
}

// Result is the measured outcome of one policy on one scenario.
type Result struct {
	Policy       string  `json:"policy"`
	Seed         int64   `json:"seed"`
	Fanout       int     `json:"fanout"`
	Depth        int     `json:"depth"`
	Sandboxes    int     `json:"sandboxes"`
	Assigned     int     `json:"assigned"`
	Unassigned   int     `json:"unassigned"`
	TransferNs   int64   `json:"transfer_ns"`
	ContentionNs int64   `json:"contention_ns"`
	EvictionNs   int64   `json:"eviction_ns"`
	TotalNs      int64   `json:"total_ns"`
	Events       int     `json:"events"`
	EventsPerSec float64 `json:"events_per_second"`
	LogHash      string  `json:"log_hash"`
	LowerBoundNs int64   `json:"lower_bound_ns"`
}

// PolicyNames lists the policies run by RunAll.
func PolicyNames() []string {
	return []string{"leastloaded", "random", "roundrobin", "locality", "cambium"}
}

func placeFunc(name string, sc *Scenario) (func(*model.Cluster, []model.Sandbox, []model.Assignment) []model.Assignment, error) {
	p := policy.NewPolicy(sc.Trace.Seed)
	switch name {
	case "leastloaded":
		return p.LeastLoaded, nil
	case "random":
		return p.Random, nil
	case "roundrobin":
		return p.RoundRobin, nil
	case "locality":
		return p.Locality, nil
	case "cambium":
		placer := placement.NewPlacer(sc.LinkBytesPerSec, sc.Slowdown)
		return placer.Place, nil
	default:
		return nil, fmt.Errorf("sim: unknown policy %q", name)
	}
}

func layerID(hexID string) (model.LayerID, error) {
	var id model.LayerID
	b, err := hex.DecodeString(hexID)
	if err != nil || len(b) != len(id) {
		return id, fmt.Errorf("sim: invalid layer id %q", hexID)
	}
	copy(id[:], b)
	return id, nil
}

// BuildView converts a scenario into the pure placement view and sibling batch.
// The returned cluster never aliases the scenario host maps.
func BuildView(sc *Scenario) (*model.Cluster, []model.Sandbox, error) {
	layers := make(map[model.LayerID]model.Layer, len(sc.Trace.Sandboxes)*2+1)
	batch := make([]model.Sandbox, len(sc.Trace.Sandboxes))
	for i, ts := range sc.Trace.Sandboxes {
		ids := make([]model.LayerID, 0, len(ts.Layers))
		seen := make(map[model.LayerID]struct{}, len(ts.Layers))
		for _, l := range ts.Layers {
			id, err := layerID(l.ID)
			if err != nil {
				return nil, nil, err
			}
			if _, ok := layers[id]; !ok {
				layers[id] = model.Layer{ID: id, Bytes: l.Bytes}
			}
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				ids = append(ids, id)
			}
		}
		batch[i] = model.Sandbox{
			ID:     model.SandboxID(ts.ID),
			Parent: model.SandboxID(ts.Parent),
			Layers: ids,
			Demand: model.Resources{MilliCPU: ts.Demand.MilliCPU, MemBytes: ts.Demand.MemBytes},
		}
	}
	hosts := make([]model.Host, len(sc.Hosts))
	for i := range sc.Hosts {
		hosts[i] = sc.Hosts[i]
		cached := make(map[model.LayerID]struct{}, len(sc.Hosts[i].Cached))
		for k := range sc.Hosts[i].Cached {
			cached[k] = struct{}{}
		}
		if hosts[i].Cached == nil {
			hosts[i].Cached = map[model.LayerID]struct{}{}
		} else {
			hosts[i].Cached = cached
		}
	}
	return &model.Cluster{Hosts: hosts, Layers: layers}, batch, nil
}

// LowerBoundNs is the oracle transfer time of fetching every unique layer once
// at the scenario link speed. It ignores contention and eviction and is a valid
// optimistic floor for transfer cost.
func evaluate(sc *Scenario, view *model.Cluster, batch []model.Sandbox, out []model.Assignment, _ int) (transfer, contention, eviction int64) {
	link := sc.LinkBytesPerSec
	if link <= 0 {
		link = 1
	}
	var slowdown int64
	if sc.Slowdown != nil {
		slowdown = sc.Slowdown[placement.StageCompile]
	}
	type hostEval struct {
		assigned  int
		cached    int64
		inflight  map[model.LayerID]struct{}
		inflightB int64
		cap       int64
	}
	states := make(map[uint32]*hostEval, len(view.Hosts))
	for i := range view.Hosts {
		h := &view.Hosts[i]
		he := &hostEval{inflight: make(map[model.LayerID]struct{}), cap: int64(h.CacheBytes)} //nolint:gosec // bounded cache size
		for lid := range h.Cached {
			he.cached += view.Layers[lid].Bytes
		}
		states[h.ID] = he
	}
	for i, a := range out {
		if a.Host == model.UnassignedHost {
			continue
		}
		he := states[a.Host]
		if he == nil {
			continue
		}
		var missing int64
		pending := make([]model.LayerID, 0, len(batch[i].Layers))
		seen := make(map[model.LayerID]struct{}, len(batch[i].Layers))
		for _, lid := range batch[i].Layers {
			if _, dup := seen[lid]; dup {
				continue
			}
			seen[lid] = struct{}{}
			if _, ok := view.Hosts[findHost(view, a.Host)].Cached[lid]; ok {
				continue
			}
			if _, ok := he.inflight[lid]; ok {
				continue
			}
			missing += view.Layers[lid].Bytes
			pending = append(pending, lid)
		}
		transfer += placement.BytesToNs(missing, link)
		contention += slowdown * int64(he.assigned)
		need := he.cached + he.inflightB + missing - he.cap
		if he.cap > 0 && need > 0 {
			if need > he.cached {
				need = he.cached
			}
			eviction += placement.BytesToNs(need, link)
			he.cached -= need
		}
		if he.cap > 0 && he.cached+he.inflightB+missing > he.cap {
			// New layers that cannot fit are streamed without caching.
			he.cached -= he.cached + he.inflightB + missing - he.cap
			if he.cached < 0 {
				he.cached = 0
			}
		}
		for _, lid := range pending {
			he.inflight[lid] = struct{}{}
			he.inflightB += view.Layers[lid].Bytes
		}
		he.assigned++
	}
	return transfer, contention, eviction
}

func findHost(view *model.Cluster, hostID uint32) int {
	for i := range view.Hosts {
		if view.Hosts[i].ID == hostID {
			return i
		}
	}
	return 0
}

// LowerBoundNs returns the oracle transfer time for fetching every unique
// layer once at the scenario link speed.
func LowerBoundNs(sc *Scenario) int64 {
	seen := make(map[model.LayerID]struct{})
	var total int64
	for _, ts := range sc.Trace.Sandboxes {
		for _, l := range ts.Layers {
			id, err := layerID(l.ID)
			if err != nil {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			total += l.Bytes
		}
	}
	return placement.BytesToNs(total, sc.LinkBytesPerSec)
}

// RunPolicy places the trace batch with one policy and produces the measured
// result. The event log is produced by the deterministic simulator clock.
func RunPolicy(sc *Scenario, name string) (Result, error) {
	if sc == nil || sc.Trace == nil {
		return Result{}, errors.New("sim: nil scenario")
	}
	view, batch, err := BuildView(sc)
	if err != nil {
		return Result{}, err
	}
	place, err := placeFunc(name, sc)
	if err != nil {
		return Result{}, err
	}
	out := make([]model.Assignment, len(batch))
	out = place(view, batch, out)

	res := Result{
		Policy:       name,
		Seed:         sc.Trace.Seed,
		Fanout:       sc.Trace.Fanout,
		Depth:        sc.Trace.Depth,
		Sandboxes:    len(batch),
		LowerBoundNs: LowerBoundNs(sc),
	}
	// Evaluate every policy with the same cost model so results are comparable.
	transfer, contention, eviction := evaluate(sc, view, batch, out, res.Unassigned)
	for _, a := range out {
		if a.Host == model.UnassignedHost {
			res.Unassigned++
			continue
		}
		res.Assigned++
	}
	res.TransferNs = transfer
	res.ContentionNs = contention
	res.EvictionNs = eviction
	res.TotalNs = res.TransferNs + res.ContentionNs + res.EvictionNs

	clock := NewClock(sc.Trace.Seed)
	for i, ts := range sc.Trace.Sandboxes {
		if i >= len(out) {
			break
		}
		host := out[i].Host
		if host == model.UnassignedHost {
			continue
		}
		_ = clock.ScheduleAt(ts.CreatedNs, Event{Type: EventPlace, Sandbox: ts.ID, Host: host})
	}
	m := metrics.NewMetrics(func() int64 { return clock.Time() })
	err = clock.Run(HandlerFunc(func(c *Clock, e Event) error {
		m.RecordEvent()
		if e.Type == EventPlace {
			// Completion follows transfer time for assigned sandboxes.
			for i := range batch {
				if batch[i].ID == model.SandboxID(e.Sandbox) {
					delay := out[i].Reason.TransferNs
					if delay < 0 {
						delay = 0
					}
					return c.ScheduleAfter(delay, Event{Type: EventComplete, Sandbox: e.Sandbox, Host: e.Host})
				}
			}
		}
		return nil
	}))
	if err != nil {
		return Result{}, err
	}
	res.Events = clock.Sequence()
	hash := clock.LogHash()
	res.LogHash = hex.EncodeToString(hash[:])
	res.EventsPerSec = m.EventsPerSecond()
	return res, nil
}

// RunAll runs every baseline plus Cambium on the scenario, deterministically
// ordered by policy name.
func RunAll(sc *Scenario) ([]Result, error) {
	names := PolicyNames()
	sort.Strings(names)
	results := make([]Result, 0, len(names))
	for _, name := range names {
		r, err := RunPolicy(sc, name)
		if err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, nil
}
