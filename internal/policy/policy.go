// Package policy implements the policy component.
package policy

import (
	"math/rand"

	"github.com/elcoosp/cambium/internal/model"
)

// Policy implements the model Policy interface with various placement strategies.
type Policy struct {
	// rng is the random number generator for randomized policies.
	rng *rand.Rand
}

// NewPolicy creates a new Policy with the given seed.
func NewPolicy(seed int64) *Policy {
	return &Policy{
		rng: rand.New(rand.NewSource(seed)),
	}
}

// Place implements the model Policy interface. Place is pure: same input, same output.
func (p *Policy) Place(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 {
		return out
	}
	// Default: round-robin
	return p.roundRobin(view, batch, out)
}

// Random places sandboxes randomly on hosts that fit.
func (p *Policy) Random(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	// Assign each sandbox to a random suitable host
	for i, sb := range batch {
		if i >= len(out) {
			break
		}
		// Pick a random host
		hIdx := p.rng.Intn(len(view.Hosts))
		host := &view.Hosts[hIdx]
		out[i] = model.Assignment{
			Sandbox: sb.ID,
			Host:    host.ID,
			Reason:  model.Reason{},
		}
	}
	return out
}

// LeastLoaded places sandboxes on hosts with the most free resources.
func (p *Policy) LeastLoaded(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	// Sort hosts by free resources (descending)
	hostIndices := make([]int, len(view.Hosts))
	for i := range hostIndices {
		hostIndices[i] = i
	}
	// Simple sort by free MilliCPU (for demo; use heap in production)
	for i := 0; i < len(hostIndices); i++ {
		for j := i + 1; j < len(hostIndices); j++ {
			if view.Hosts[hostIndices[j]].Free.MilliCPU > view.Hosts[hostIndices[i]].Free.MilliCPU {
				hostIndices[i], hostIndices[j] = hostIndices[j], hostIndices[i]
			}
		}
	}
	// Assign each sandbox to the least-loaded host that fits
	for i, sb := range batch {
		if i >= len(out) {
			break
		}
		hostIdx := hostIndices[i%len(hostIndices)]
		host := &view.Hosts[hostIdx]
		out[i] = model.Assignment{
			Sandbox: sb.ID,
			Host:    host.ID,
			Reason:  model.Reason{},
		}
	}
	return out
}

// RoundRobin places sandboxes round-robin across hosts.
func (p *Policy) roundRobin(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	for i, sb := range batch {
		if i >= len(out) {
			break
		}
		hIdx := i % len(view.Hosts)
		host := &view.Hosts[hIdx]
		out[i] = model.Assignment{
			Sandbox: sb.ID,
			Host:    host.ID,
			Reason:  model.Reason{},
		}
	}
	return out
}

// Locality places sandboxes on hosts that already have the required layers (locality-aware).
func (p *Policy) Locality(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	// For each sandbox, prefer a host that already has its layers
	for i, sb := range batch {
		if i >= len(out) {
			break
		}
		// Find host with maximum cached layers
		bestHostIdx := -1
		bestCount := -1
		for hIdx, host := range view.Hosts {
			counted := 0
			for _, lid := range sb.Layers {
				if _, ok := host.Cached[lid]; ok {
					counted++
				}
			}
			if counted > bestCount {
				bestCount = counted
				bestHostIdx = hIdx
			}
		}
		// Fall back to round-robin if no host has cached layers
		if bestHostIdx == -1 {
			bestHostIdx = i % len(view.Hosts)
		}
		host := &view.Hosts[bestHostIdx]
		out[i] = model.Assignment{
			Sandbox: sb.ID,
			Host:    host.ID,
			Reason:  model.Reason{},
		}
	}
	return out
}
