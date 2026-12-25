// Package policy implements the policy component.
package policy

import (
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// Policy implements a set of honest placement baselines.
// Every method is pure: it never mutates the view and the same input always
// produces the same output. Admission respects sandbox demand and decrements
// residual host capacity across the batch.
type Policy struct {
	seed uint64
}

// NewPolicy creates a new Policy with the given seed.
func NewPolicy(seed int64) *Policy {
	return &Policy{seed: uint64(seed)} //nolint:gosec // seed is only mixed as bits, wraparound is intended
}

// Place implements the model Policy interface using round-robin placement.
func (p *Policy) Place(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	return p.RoundRobin(view, batch, out)
}

type resid struct {
	free model.Resources
}

func newResiduals(view *model.Cluster) []resid {
	r := make([]resid, len(view.Hosts))
	for i := range view.Hosts {
		r[i] = resid{free: view.Hosts[i].Free}
	}
	return r
}

func fitsHost(free, demand model.Resources) bool {
	return free.MilliCPU >= demand.MilliCPU && free.MemBytes >= demand.MemBytes
}

func admit(res *resid, demand model.Resources) {
	res.free.MilliCPU -= demand.MilliCPU
	res.free.MemBytes -= demand.MemBytes
}

func ensureOut(out []model.Assignment, n int) []model.Assignment {
	if len(out) < n {
		return make([]model.Assignment, n)
	}
	return out
}

// LeastLoaded places each sandbox on the fitting host with the most free CPU
// (ties: most free memory, then lowest host ID) and decrements its free
// resources for the rest of the batch.
func (p *Policy) LeastLoaded(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	out = ensureOut(out, len(batch))
	res := newResiduals(view)
	for i, sb := range batch {
		best := -1
		for hi := range view.Hosts {
			if !fitsHost(res[hi].free, sb.Demand) {
				continue
			}
			if best < 0 {
				best = hi
				continue
			}
			bf, cf := res[best].free, res[hi].free
			better := cf.MilliCPU > bf.MilliCPU ||
				(cf.MilliCPU == bf.MilliCPU && cf.MemBytes > bf.MemBytes) ||
				(cf.MilliCPU == bf.MilliCPU && cf.MemBytes == bf.MemBytes && view.Hosts[hi].ID < view.Hosts[best].ID)
			if better {
				best = hi
			}
		}
		if best < 0 {
			out[i] = model.Assignment{Sandbox: sb.ID, Host: model.UnassignedHost}
			continue
		}
		admit(&res[best], sb.Demand)
		out[i] = model.Assignment{Sandbox: sb.ID, Host: view.Hosts[best].ID}
	}
	return out
}

// Random places each sandbox on a pseudo-random fitting host. The choice is
// derived deterministically from the policy seed, the sandbox ID and the batch
// position, so Place stays pure.
func (p *Policy) Random(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	out = ensureOut(out, len(batch))
	res := newResiduals(view)
	for i, sb := range batch {
		start := int(mix64(p.seed^uint64(sb.ID)^uint64(i)) % uint64(len(view.Hosts))) //nolint:gosec // result is < len(view.Hosts)
		picked := -1
		for off := 0; off < len(view.Hosts); off++ {
			hi := (start + off) % len(view.Hosts)
			if fitsHost(res[hi].free, sb.Demand) {
				picked = hi
				break
			}
		}
		if picked < 0 {
			out[i] = model.Assignment{Sandbox: sb.ID, Host: model.UnassignedHost}
			continue
		}
		admit(&res[picked], sb.Demand)
		out[i] = model.Assignment{Sandbox: sb.ID, Host: view.Hosts[picked].ID}
	}
	return out
}

// RoundRobin places sandboxes round-robin over fitting hosts.
func (p *Policy) RoundRobin(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	out = ensureOut(out, len(batch))
	res := newResiduals(view)
	cursor := 0
	for i, sb := range batch {
		picked := -1
		for off := 0; off < len(view.Hosts); off++ {
			hi := (cursor + off) % len(view.Hosts)
			if fitsHost(res[hi].free, sb.Demand) {
				picked = hi
				cursor = (hi + 1) % len(view.Hosts)
				break
			}
		}
		if picked < 0 {
			out[i] = model.Assignment{Sandbox: sb.ID, Host: model.UnassignedHost}
			continue
		}
		admit(&res[picked], sb.Demand)
		out[i] = model.Assignment{Sandbox: sb.ID, Host: view.Hosts[picked].ID}
	}
	return out
}

// Locality places each sandbox on the fitting host that already caches the most
// of its layers, breaking ties by lowest host ID. When no fitting host caches
// any layer it falls back to round-robin over fitting hosts.
func (p *Policy) Locality(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(batch) == 0 || len(view.Hosts) == 0 {
		return out
	}
	out = ensureOut(out, len(batch))
	res := newResiduals(view)
	cursor := 0
	for i, sb := range batch {
		best, bestCount := -1, 0
		for hi := range view.Hosts {
			if !fitsHost(res[hi].free, sb.Demand) {
				continue
			}
			counted := 0
			for _, lid := range sb.Layers {
				if _, ok := view.Hosts[hi].Cached[lid]; ok {
					counted++
				}
			}
			if counted > bestCount {
				bestCount = counted
				best = hi
			}
		}
		if best < 0 {
			for off := 0; off < len(view.Hosts); off++ {
				hi := (cursor + off) % len(view.Hosts)
				if fitsHost(res[hi].free, sb.Demand) {
					best = hi
					cursor = (hi + 1) % len(view.Hosts)
					break
				}
			}
		}
		if best < 0 {
			out[i] = model.Assignment{Sandbox: sb.ID, Host: model.UnassignedHost}
			continue
		}
		admit(&res[best], sb.Demand)
		out[i] = model.Assignment{Sandbox: sb.ID, Host: view.Hosts[best].ID}
	}
	return out
}

func mix64(x uint64) uint64 {
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	x *= 0xc4ceb9fe1a85ec53
	x ^= x >> 33
	return x
}
