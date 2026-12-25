// Package schedulerplugin demonstrates wrapping Cambium's public placement API
// in a Kubernetes-style scheduler plugin with Filter, Score and Schedule
// stages.
//
// The wrapper converts pods into model.Sandbox values and nodes into
// model.Host values, then asks placement.Placer for a pure, deterministic
// decision. No scheduling policy is reimplemented here.
package schedulerplugin

import (
	"fmt"
	"sort"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

// Node is the scheduler's view of one candidate node.
type Node struct {
	Name string
	Host model.Host
}

// Pod is the scheduler's view of a pending pod.
type Pod struct {
	Name    string
	Sandbox model.Sandbox
}

// NodeScore is a plugin score for one node.
type NodeScore struct {
	Node  string
	Score int64
}

// Scheduled is the outcome for one pod. Node is empty when the pod could not
// be admitted.
type Scheduled struct {
	Pod    string
	Node   string
	Reason model.Reason
}

// Plugin adapts a placement.Placer to a scheduler-style Filter/Score/Schedule
// interface.
type Plugin struct {
	placer *placement.Placer
	layers map[model.LayerID]model.Layer
}

// New creates a plugin that prices placement with the given link speed,
// slowdown table and layer catalog.
func New(linkBytes int64, slowdown map[string]int64, layers map[model.LayerID]model.Layer) *Plugin {
	return &Plugin{placer: placement.NewPlacer(linkBytes, slowdown), layers: layers}
}

func (p *Plugin) cluster(nodes []Node) *model.Cluster {
	hosts := make([]model.Host, len(nodes))
	for i := range nodes {
		hosts[i] = nodes[i].Host
	}
	return &model.Cluster{Hosts: hosts, Layers: p.layers}
}

func (p *Plugin) names(nodes []Node) map[uint32]string {
	out := make(map[uint32]string, len(nodes))
	for _, n := range nodes {
		out[n.Host.ID] = n.Name
	}
	return out
}

// Filter returns the names of nodes that can admit the pod, preserving the
// input order. It uses the placement API as its feasibility gate: when no node
// can admit the pod, the placement result is model.UnassignedHost and Filter
// returns no nodes.
func (p *Plugin) Filter(pod Pod, nodes []Node) []string {
	feasible := make([]string, 0, len(nodes))
	assignment := p.placer.Place(
		p.cluster(nodes),
		[]model.Sandbox{pod.Sandbox},
		make([]model.Assignment, 1),
	)[0]
	if assignment.Host == model.UnassignedHost {
		return feasible
	}
	for _, n := range nodes {
		if n.Host.Free.MilliCPU >= pod.Sandbox.Demand.MilliCPU &&
			n.Host.Free.MemBytes >= pod.Sandbox.Demand.MemBytes {
			feasible = append(feasible, n.Name)
		}
	}
	return feasible
}

// Score ranks nodes for a single pod using the placement cost breakdown. The
// chosen host scores 100, an equal-cost host that lost the host-ID tie-break
// scores 99, other feasible hosts score proportionally to the chosen cost, and
// infeasible hosts score 0. Scores are returned sorted by node name.
func (p *Plugin) Score(pod Pod, nodes []Node) ([]NodeScore, error) {
	decision, err := p.placer.Explain(
		p.cluster(nodes),
		[]model.Sandbox{pod.Sandbox},
		pod.Sandbox.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("schedulerplugin: score pod %s: %w", pod.Name, err)
	}
	names := p.names(nodes)
	chosenTotal := decision.Reason.TotalNs
	scores := make([]NodeScore, 0, len(decision.Candidates))
	for _, c := range decision.Candidates {
		name, ok := names[c.HostID]
		if !ok {
			continue
		}
		var score int64
		if c.Fits {
			switch {
			case c.HostID == decision.ChosenHost:
				score = 100
			case c.TotalNs == chosenTotal:
				score = 99
			case c.TotalNs > 0:
				score = 100 * chosenTotal / c.TotalNs
			}
		}
		scores = append(scores, NodeScore{Node: name, Score: score})
	}
	sort.Slice(scores, func(i, j int) bool { return scores[i].Node < scores[j].Node })
	return scores, nil
}

// Schedule places a batch of pods using one placement call, which lets the
// placer share in-flight layer transfers and account for demand consumed by
// earlier pods in the same batch.
func (p *Plugin) Schedule(pods []Pod, nodes []Node) []Scheduled {
	batch := make([]model.Sandbox, len(pods))
	for i := range pods {
		batch[i] = pods[i].Sandbox
	}
	out := p.placer.Place(p.cluster(nodes), batch, make([]model.Assignment, len(batch)))
	names := p.names(nodes)
	scheduled := make([]Scheduled, len(pods))
	for i, a := range out {
		scheduled[i] = Scheduled{Pod: pods[i].Name, Reason: a.Reason}
		if a.Host != model.UnassignedHost {
			scheduled[i].Node = names[a.Host]
		}
	}
	return scheduled
}
