package model_test

import (
	"errors"
	"fmt"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func ExampleSandboxID() {
	// Correct: IDs are opaque, so wrap them in the named type.
	var id model.SandboxID = 7
	fmt.Println(id, id > 0)

	// Incorrect: a zero ID is not a valid sandbox identifier in traces.
	var zero model.SandboxID
	fmt.Println(zero == 0)
	// Output:
	// 7 true
	// true
}

func ExampleLayerID() {
	var id model.LayerID
	id[0] = 0xab
	fmt.Printf("len=%d first=%02x\n", len(id), id[0])

	// Correct: compare whole identifiers, never print raw bytes as text.
	other := id
	fmt.Println(id == other)
	// Output:
	// len=32 first=ab
	// true
}

func ExampleLayer() {
	l := model.Layer{ID: model.LayerID{0x01}, Bytes: 4096}
	fmt.Println(l.Bytes > 0)

	// Incorrect: a zero-byte or negative layer is rejected by trace validation.
	bad := model.Layer{Bytes: 0}
	fmt.Println(bad.Bytes <= 0)
	// Output:
	// true
	// true
}

func ExampleResources() {
	free := model.Resources{MilliCPU: 4000, MemBytes: 8 << 30}
	demand := model.Resources{MilliCPU: 1000, MemBytes: 1 << 30}
	fmt.Println(free.MilliCPU >= demand.MilliCPU, free.MemBytes >= demand.MemBytes)

	// Incorrect: negative free resources mean the host cannot admit anything.
	overdrawn := model.Resources{MilliCPU: -1}
	fmt.Println(overdrawn.MilliCPU < 0)
	// Output:
	// true true
	// true
}

func ExampleSandbox() {
	sb := model.Sandbox{
		ID:     2,
		Parent: 1,
		Layers: []model.LayerID{{0x01}, {0x02}},
		Demand: model.Resources{MilliCPU: 500, MemBytes: 1 << 20},
	}
	fmt.Println(sb.ID, sb.Parent, len(sb.Layers))

	// Incorrect: mutating Layers after a fork breaks the immutability contract.
	sb.Layers = append(sb.Layers, model.LayerID{0x03})
	fmt.Println(len(sb.Layers))
	// Output:
	// 2 1 2
	// 3
}

func ExampleHost() {
	host := model.Host{
		ID:         1,
		Capacity:   model.Resources{MilliCPU: 8000, MemBytes: 16 << 30},
		Free:       model.Resources{MilliCPU: 8000, MemBytes: 16 << 30},
		Cached:     map[model.LayerID]struct{}{{0x01}: {}},
		CacheBytes: 64 << 20,
	}
	fmt.Println(host.ID, len(host.Cached), host.CacheBytes)

	// Incorrect: caching every layer on every host biases placement; use the
	// real residency set.
	host.Cached[model.LayerID{0x02}] = struct{}{}
	fmt.Println(len(host.Cached))
	// Output:
	// 1 1 67108864
	// 2
}

func ExampleCluster() {
	view := &model.Cluster{
		Hosts: []model.Host{
			{ID: 1, Free: model.Resources{MilliCPU: 1000, MemBytes: 1 << 20}},
			{ID: 2, Free: model.Resources{MilliCPU: 1000, MemBytes: 1 << 20}},
		},
		Layers: map[model.LayerID]model.Layer{{0x01}: {ID: model.LayerID{0x01}, Bytes: 100}},
	}
	fmt.Println(len(view.Hosts), len(view.Layers))

	// Incorrect: a nil Layers map is treated as empty metadata, so missing
	// layers transfer zero bytes instead of being priced.
	view.Layers = nil
	fmt.Println(view.Layers == nil)
	// Output:
	// 2 1
	// true
}

func ExampleReason() {
	r := model.Reason{TransferNs: 100, ContentionNs: 20, EvictionNs: 3}
	fmt.Println(r.Total())

	// Incorrect: adding raw numbers to a Reason without a constructor is fine
	// only when each component is already in nanoseconds.
	bad := model.Reason{TransferNs: -1}
	fmt.Println(bad.Total() < 0)
	// Output:
	// 123
	// true
}

func ExampleReason_Total() {
	r := model.Reason{TransferNs: 1_000, ContentionNs: 500, EvictionNs: 250}
	fmt.Println(r.Total())

	// Incorrect: Total saturates nothing, so a zero Reason yields zero.
	fmt.Println(model.Reason{}.Total())
	// Output:
	// 1750
	// 0
}

func ExampleUnassignedHost() {
	a := model.Assignment{Sandbox: 3, Host: model.UnassignedHost}
	fmt.Println(a.Host == model.UnassignedHost)

	// Correct: unassigned assignments carry no usable host ID.
	if a.Host != model.UnassignedHost {
		fmt.Println("assigned")
	}
	// Output:
	// true
}

func ExampleAssignment() {
	a := model.Assignment{Sandbox: 1, Host: 2, Reason: model.Reason{TransferNs: 5}}
	fmt.Println(a.Sandbox, a.Host, a.Reason.Total())

	// Incorrect: you cannot tell the host index from the host ID.
	fmt.Println(a.Host != model.UnassignedHost)
	// Output:
	// 1 2 5
	// true
}

// firstHostPolicy assigns every sandbox to the first host and ignores cost.
type firstHostPolicy struct{}

func (firstHostPolicy) Place(view *model.Cluster, batch []model.Sandbox, out []model.Assignment) []model.Assignment {
	if len(out) < len(batch) {
		out = make([]model.Assignment, len(batch))
	}
	for i, sb := range batch {
		out[i] = model.Assignment{Sandbox: sb.ID, Host: view.Hosts[0].ID}
	}
	return out
}

func ExamplePolicy() {
	var p model.Policy = firstHostPolicy{}
	view := &model.Cluster{Hosts: []model.Host{{ID: 9}}}
	batch := []model.Sandbox{{ID: 1}, {ID: 2}}
	out := p.Place(view, batch, nil)
	fmt.Println(out[0].Host, out[1].Host)

	// Incorrect: calling Place with no hosts panics only because this naive
	// implementation indexes Hosts[0]; library policies return UnassignedHost.
	var empty model.Policy = firstHostPolicy{}
	fmt.Println(len(empty.Place(&model.Cluster{}, nil, nil)))
	// Output:
	// 9 9
	// 0
}

func ExampleNewInternTable() {
	it := model.NewInternTable()
	fmt.Println(it.Len())

	// Correct: construct with NewInternTable rather than a zero value, which
	// has no map and cannot intern.
	fmt.Println(it != nil)
	// Output:
	// 0
	// true
}

func ExampleInternTable() {
	it := model.NewInternTable()
	a := model.LayerID{0x01}
	b := model.LayerID{0x02}
	fmt.Println(it.Intern(a), it.Intern(b), it.Intern(a))
	id, ok := it.Lookup(1)
	fmt.Println(id == b, ok)
	idx, ok := it.Index(a)
	fmt.Println(idx, ok)
	fmt.Println(it.Len())
	it.Reset()
	fmt.Println(it.Len())

	// Incorrect: looking up an index past Len reports false, not a zero ID.
	_, ok = it.Lookup(1)
	fmt.Println(ok)
	// Output:
	// 0 1 0
	// true true
	// 0 true
	// 2
	// 0
	// false
}

func ExampleInternTable_Intern() {
	it := model.NewInternTable()
	fmt.Println(it.Intern(model.LayerID{0x01}))

	// Correct: interning the same layer is idempotent.
	fmt.Println(it.Intern(model.LayerID{0x01}))

	// Incorrect: the dense index is only meaningful within this table.
	other := model.NewInternTable()
	fmt.Println(other.Intern(model.LayerID{0x02}))
	// Output:
	// 0
	// 0
	// 0
}

func ExampleInternTable_Index() {
	it := model.NewInternTable()
	it.Intern(model.LayerID{0x01})
	idx, ok := it.Index(model.LayerID{0x01})
	fmt.Println(idx, ok)

	// Incorrect: an unknown layer returns false rather than a sentinel index.
	_, ok = it.Index(model.LayerID{0xff})
	fmt.Println(ok)
	// Output:
	// 0 true
	// false
}

func ExampleInternTable_Lookup() {
	it := model.NewInternTable()
	id := model.LayerID{0x01}
	it.Intern(id)
	got, ok := it.Lookup(0)
	fmt.Println(got == id, ok)

	// Incorrect: negative or oversized indices report false.
	_, ok = it.Lookup(1)
	fmt.Println(ok)
	// Output:
	// true true
	// false
}

func ExampleInternTable_Len() {
	it := model.NewInternTable()
	it.Intern(model.LayerID{0x01})
	it.Intern(model.LayerID{0x02})
	fmt.Println(it.Len())

	// Incorrect: Len counts interned layers, not total Intern calls.
	it.Intern(model.LayerID{0x01})
	fmt.Println(it.Len())
	// Output:
	// 2
	// 2
}

func ExampleInternTable_Reset() {
	it := model.NewInternTable()
	it.Intern(model.LayerID{0x01})
	it.Reset()
	fmt.Println(it.Len())

	// Correct: after Reset, interning starts again at index 0.
	fmt.Println(it.Intern(model.LayerID{0x02}))
	// Output:
	// 0
	// 0
}

func ExampleRunningSandbox() {
	running := []model.RunningSandbox{{
		Sandbox: model.Sandbox{ID: 1, Demand: model.Resources{MilliCPU: 500, MemBytes: 512}},
		Host:    1,
	}}
	fmt.Println(running[0].Host, running[0].Sandbox.ID)

	// Incorrect: a running sandbox with a host ID not in the cluster is
	// silently ignored by ValidateInvariant1; keep host IDs consistent.
	running = append(running, model.RunningSandbox{Host: 99})
	fmt.Println(len(running))
	// Output:
	// 1 1
	// 2
}

func ExampleAcceptedResult() {
	results := map[model.SandboxID][]model.AcceptedResult{
		1: {{Sandbox: 1, Epoch: 7}},
	}
	fmt.Println(results[1][0].Epoch)

	// Incorrect: a result from an older epoch must not be accepted.
	results[1] = append(results[1], model.AcceptedResult{Sandbox: 1, Epoch: 6})
	fmt.Println(len(results[1]))
	// Output:
	// 7
	// 2
}

func ExampleInvariantError() {
	err := &model.InvariantError{Invariant: "I2", Detail: "layer not resident"}
	fmt.Println(err.Error())

	// Correct: branch on the invariant through errors.As, not string parsing.
	var ie *model.InvariantError
	fmt.Println(errors.As(err, &ie), ie.Invariant)
	// Output:
	// I2: layer not resident
	// true I2
}

func ExampleInvariantError_Error() {
	err := &model.InvariantError{Invariant: "I3"}
	fmt.Println(err.Error())

	// Correct: details are optional and only appended when set.
	err.Detail = "stale epoch result accepted"
	fmt.Println(err.Error())
	// Output:
	// I3 violated
	// I3: stale epoch result accepted
}

func ExampleValidateInvariant1() {
	hosts := []model.Host{{ID: 1, Capacity: model.Resources{MilliCPU: 1000, MemBytes: 1000}}}
	ok := []model.RunningSandbox{
		{Sandbox: model.Sandbox{ID: 1, Demand: model.Resources{MilliCPU: 500, MemBytes: 500}}, Host: 1},
	}
	fmt.Println(model.ValidateInvariant1(hosts, ok))

	// Incorrect: two sandboxes that together exceed capacity violate I1.
	over := append([]model.RunningSandbox{}, ok...)
	over = append(over, model.RunningSandbox{
		Sandbox: model.Sandbox{ID: 2, Demand: model.Resources{MilliCPU: 600, MemBytes: 100}},
		Host:    1,
	})
	err := model.ValidateInvariant1(hosts, over)
	fmt.Println(err)
	// Output:
	// <nil>
	// I1: committed CPU exceeds capacity
}

func ExampleValidateInvariant2() {
	lid := model.LayerID{0x01}
	sb := model.Sandbox{ID: 1, Layers: []model.LayerID{lid}}
	host := model.Host{
		ID:     1,
		Cached: map[model.LayerID]struct{}{lid: {}},
		Pinned: map[model.LayerID]struct{}{lid: {}},
	}
	fmt.Println(model.ValidateInvariant2(host, sb))

	// Incorrect: a resident but unpinned layer violates I2.
	delete(host.Pinned, lid)
	fmt.Println(model.ValidateInvariant2(host, sb))
	// Output:
	// <nil>
	// I2: layer not pinned
}

func ExampleValidateInvariant3() {
	results := map[model.SandboxID][]model.AcceptedResult{
		1: {{Sandbox: 1, Epoch: 5}},
	}
	fmt.Println(model.ValidateInvariant3(results, 5))

	// Incorrect: accepting a result from a stale epoch violates I3.
	fmt.Println(model.ValidateInvariant3(results, 6))
	// Output:
	// <nil>
	// I3: stale epoch result accepted
}
