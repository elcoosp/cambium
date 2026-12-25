package schedulerplugin_test

import (
	"fmt"
	"testing"

	"github.com/elcoosp/cambium/examples/k8s-scheduler-plugin"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func lid(b byte) model.LayerID {
	var id model.LayerID
	id[31] = b
	return id
}

func fixture() []schedulerplugin.Node {
	cached := map[model.LayerID]struct{}{lid(1): {}}
	return []schedulerplugin.Node{
		{
			Name: "node-a",
			Host: model.Host{
				ID:         1,
				Free:       model.Resources{MilliCPU: 4000, MemBytes: 2 << 30},
				Cached:     map[model.LayerID]struct{}{},
				CacheBytes: 64 << 20,
			},
		},
		{
			Name: "node-b",
			Host: model.Host{
				ID:         2,
				Free:       model.Resources{MilliCPU: 4000, MemBytes: 2 << 30},
				Cached:     cached,
				CacheBytes: 64 << 20,
			},
		},
		{
			Name: "node-c",
			Host: model.Host{
				ID:         3,
				Free:       model.Resources{MilliCPU: 100, MemBytes: 100},
				Cached:     map[model.LayerID]struct{}{},
				CacheBytes: 64 << 20,
			},
		},
	}
}

func layerCatalog() map[model.LayerID]model.Layer {
	return map[model.LayerID]model.Layer{
		lid(1): {ID: lid(1), Bytes: 4096},
		lid(2): {ID: lid(2), Bytes: 2048},
	}
}

func pods() []schedulerplugin.Pod {
	return []schedulerplugin.Pod{
		{
			Name: "pod-1",
			Sandbox: model.Sandbox{
				ID:     100,
				Layers: []model.LayerID{lid(1), lid(2)},
				Demand: model.Resources{MilliCPU: 500, MemBytes: 256 << 20},
			},
		},
		{
			Name: "pod-2",
			Sandbox: model.Sandbox{
				ID:     101,
				Layers: []model.LayerID{lid(1)},
				Demand: model.Resources{MilliCPU: 500, MemBytes: 256 << 20},
			},
		},
		{
			Name: "pod-huge",
			Sandbox: model.Sandbox{
				ID:     102,
				Layers: []model.LayerID{lid(1)},
				Demand: model.Resources{MilliCPU: 10_000, MemBytes: 256 << 20},
			},
		},
	}
}

func newPlugin() *schedulerplugin.Plugin {
	return schedulerplugin.New(1_000_000_000, map[string]int64{"compile": 1000}, layerCatalog())
}

func TestFilterScoreSchedule(t *testing.T) {
	p := newPlugin()
	nodes := fixture()
	ps := pods()

	got := p.Filter(ps[0], nodes)
	want := []string{"node-a", "node-b"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("Filter(pod-1) = %v, want %v", got, want)
	}
	if got := p.Filter(ps[2], nodes); len(got) != 0 {
		t.Fatalf("Filter(pod-huge) = %v, want none", got)
	}

	scores, err := p.Score(ps[0], nodes)
	if err != nil {
		t.Fatalf("Score: %v", err)
	}
	if len(scores) != 3 {
		t.Fatalf("len(scores) = %d, want 3", len(scores))
	}
	if scores[0].Node != "node-a" || scores[1].Node != "node-b" || scores[2].Node != "node-c" {
		t.Fatalf("scores not sorted by node name: %+v", scores)
	}
	if scores[0].Score != 33 || scores[1].Score != 100 || scores[2].Score != 0 {
		t.Fatalf("scores = %+v, want node-a=33 node-b=100 node-c=0", scores)
	}

	scheduled := p.Schedule(ps, nodes)
	if scheduled[0].Pod != "pod-1" || scheduled[0].Node != "node-b" {
		t.Fatalf("pod-1 scheduled on %q, want node-b", scheduled[0].Node)
	}
	if scheduled[0].Reason.TransferNs != 2048 {
		t.Fatalf("pod-1 transfer = %dns, want 2048ns (only the uncached delta)", scheduled[0].Reason.TransferNs)
	}
	if scheduled[1].Pod != "pod-2" || scheduled[1].Node != "node-b" || scheduled[1].Reason.TransferNs != 0 {
		t.Fatalf("pod-2 = %+v, want node-b with zero transfer (in-flight reuse)", scheduled[1])
	}
	if scheduled[2].Pod != "pod-huge" || scheduled[2].Node != "" {
		t.Fatalf("pod-huge = %+v, want unassigned", scheduled[2])
	}
}

func ExamplePlugin() {
	p := newPlugin()
	nodes := fixture()
	ps := pods()

	fmt.Println("Filter pod-1:", p.Filter(ps[0], nodes))
	fmt.Println("Filter pod-huge:", p.Filter(ps[2], nodes))

	scores, err := p.Score(ps[0], nodes)
	if err != nil {
		fmt.Println("score error:", err)
	}
	fmt.Println("Score pod-1:", scores)

	fmt.Println("Schedule:")
	for _, s := range p.Schedule(ps, nodes) {
		if s.Node == "" {
			fmt.Printf("%s -> unassigned\n", s.Pod)
			continue
		}
		fmt.Printf("%s -> %s transfer=%dns total=%dns\n", s.Pod, s.Node, s.Reason.TransferNs, s.Reason.Total())
	}
	// Output:
	// Filter pod-1: [node-a node-b]
	// Filter pod-huge: []
	// Score pod-1: [{node-a 33} {node-b 100} {node-c 0}]
	// Schedule:
	// pod-1 -> node-b transfer=2048ns total=2048ns
	// pod-2 -> node-b transfer=0ns total=1000ns
	// pod-huge -> unassigned
}
