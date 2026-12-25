package placement_test

import (
	"errors"
	"fmt"
	"math"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

func exampleCluster() *model.Cluster {
	lid := model.LayerID{0x01}
	return &model.Cluster{
		Hosts: []model.Host{
			{ID: 1, Free: model.Resources{MilliCPU: 1000, MemBytes: 1 << 30}, CacheBytes: 1 << 30},
			{
				ID: 2, Free: model.Resources{MilliCPU: 1000, MemBytes: 1 << 30},
				Cached:     map[model.LayerID]struct{}{lid: {}},
				CacheBytes: 1 << 30,
			},
		},
		Layers: map[model.LayerID]model.Layer{lid: {ID: lid, Bytes: 1000}},
	}
}

func exampleBatch(lid model.LayerID) []model.Sandbox {
	return []model.Sandbox{{
		ID:     1,
		Layers: []model.LayerID{lid},
		Demand: model.Resources{MilliCPU: 100, MemBytes: 100},
	}}
}

func ExamplePlacer() {
	lid := model.LayerID{0x01}
	p := placement.NewPlacer(1000, map[string]int64{placement.StageCompile: 100})
	out := p.Place(exampleCluster(), exampleBatch(lid), make([]model.Assignment, 1))
	fmt.Printf("sandbox %d -> host %d, cost=%dns\n", out[0].Sandbox, out[0].Host, out[0].Reason.Total())

	// Incorrect: sharing one Placer across goroutines races on its scratch
	// buffers; create one per goroutine.
	fmt.Println(out[0].Host == model.UnassignedHost)
	// Output:
	// sandbox 1 -> host 2, cost=0ns
	// false
}

func ExampleNewPlacer() {
	lid := model.LayerID{0x01}
	out := placement.NewPlacer(1000, nil).Place(exampleCluster(), exampleBatch(lid), nil)
	fmt.Println(out[0].Host)

	// Incorrect: a non-positive link speed is clamped to 1 byte/s, so even a
	// one-byte layer costs a full second of transfer; validate linkBytes.
	p := placement.NewPlacer(-1, nil)
	view := &model.Cluster{
		Hosts:  []model.Host{{ID: 1, Free: model.Resources{MilliCPU: 1000, MemBytes: 1000}, CacheBytes: 1 << 30}},
		Layers: map[model.LayerID]model.Layer{lid: {ID: lid, Bytes: 1}},
	}
	out = p.Place(view, exampleBatch(lid), nil)
	fmt.Println(out[0].Reason.TransferNs)
	// Output:
	// 2
	// 1000000000
}

func ExamplePlacer_Place() {
	lid := model.LayerID{0x01}
	view := exampleCluster()
	p := placement.NewPlacer(1000, nil)
	batch := exampleBatch(lid)
	out := make([]model.Assignment, len(batch))
	p.Place(view, batch, out)
	fmt.Println(out[0].Host, out[0].Reason.TransferNs)

	// Incorrect: a sandbox no host can admit gets UnassignedHost, not an error.
	huge := []model.Sandbox{{ID: 9, Demand: model.Resources{MilliCPU: 10_000, MemBytes: 10_000}}}
	out = p.Place(view, huge, make([]model.Assignment, len(huge)))
	fmt.Println(out[0].Host == model.UnassignedHost)

	// Correct: the returned slice is used, since Place allocates when out is too short.
	fmt.Println(len(p.Place(view, batch, nil)))
	// Output:
	// 2 0
	// true
	// 1
}

func ExamplePlacer_Explain() {
	lid := model.LayerID{0x01}
	view := exampleCluster()
	batch := exampleBatch(lid)
	p := placement.NewPlacer(1000, nil)
	decision, err := p.Explain(view, batch, 1)
	if err != nil {
		fmt.Println("unexpected:", err)
	}
	fmt.Println(decision.ChosenHost, decision.Reason.TotalNs)
	fmt.Println(decision.Candidates[0].Outcome, decision.Candidates[1].Outcome)

	// Incorrect: explaining a sandbox that is not in the batch returns
	// ErrSandboxNotFound.
	_, err = p.Explain(view, batch, 999)
	fmt.Println(errors.Is(err, placement.ErrSandboxNotFound))
	// Output:
	// 2 0
	// higher-cost chosen
	// true
}

func ExampleDecision() {
	lid := model.LayerID{0x01}
	p := placement.NewPlacer(1000, nil)
	d, err := p.Explain(exampleCluster(), exampleBatch(lid), 1)
	if err != nil {
		fmt.Println("unexpected:", err)
	}
	fmt.Println(d.Sandbox, d.ChosenHost, len(d.Candidates))

	// Incorrect: ChosenHost is UnassignedHost when no host fits.
	view := &model.Cluster{Hosts: []model.Host{{ID: 1, Free: model.Resources{}, CacheBytes: 1 << 30}}}
	d, _ = p.Explain(view, exampleBatch(lid), 1)
	fmt.Println(d.ChosenHost == model.UnassignedHost)
	// Output:
	// 1 2 2
	// true
}

func ExampleDecision_String() {
	lid := model.LayerID{0x01}
	p := placement.NewPlacer(1000, nil)
	d, err := p.Explain(exampleCluster(), exampleBatch(lid), 1)
	if err != nil {
		fmt.Println("unexpected:", err)
	}
	fmt.Print(d)

	// Incorrect: the trace lists candidates sorted by host ID, not by cost, so
	// do not assume the first candidate is the chosen one.
	fmt.Println(d.Candidates[0].HostID, d.Candidates[0].Outcome)
	// Output:
	// sandbox 1 -> host 2
	// chosen reason: transfer=0ns contention=0ns eviction=0ns total=0ns
	// candidates:
	//   host 1 higher-cost transfer=1000000000ns contention=0ns eviction=0ns total=1000000000ns
	//   host 2 chosen transfer=0ns contention=0ns eviction=0ns total=0ns
	// 1 higher-cost
}

func ExampleCandidateDecision() {
	c := placement.CandidateDecision{
		HostID:       1,
		Fits:         true,
		TransferNs:   10,
		ContentionNs: 2,
		EvictionNs:   1,
		TotalNs:      13,
		Outcome:      placement.OutcomeHigherCost,
	}
	fmt.Println(c.HostID, c.Outcome, c.TotalNs)

	// Incorrect: a host that does not fit carries zero costs, not a full breakdown.
	noFit := placement.CandidateDecision{HostID: 2, Outcome: placement.OutcomeDoesNotFit}
	fmt.Println(noFit.Fits, noFit.TotalNs)
	// Output:
	// 1 higher-cost 13
	// false 0
}

func ExampleCostBreakdown() {
	cb := placement.CostBreakdown{TransferNs: 100, ContentionNs: 20, EvictionNs: 5, TotalNs: 125}
	fmt.Println(cb.TotalNs)

	// Incorrect: TotalNs is precomputed; changing a component does not update it.
	cb.TransferNs = 1000
	fmt.Println(cb.TotalNs)
	// Output:
	// 125
	// 125
}

func ExampleBytesToNs() {
	fmt.Println(placement.BytesToNs(1000, 1000))
	fmt.Println(placement.BytesToNs(500, 1000))

	// Correct: overflow saturates at math.MaxInt64 instead of wrapping.
	fmt.Println(placement.BytesToNs(math.MaxInt64, 1) == math.MaxInt64)

	// Incorrect: non-positive inputs are not an error; they return zero.
	fmt.Println(placement.BytesToNs(-1, 1000), placement.BytesToNs(1000, 0))
	// Output:
	// 1000000000
	// 500000000
	// true
	// 0 0
}

func ExampleErrSandboxNotFound() {
	lid := model.LayerID{0x01}
	_, err := placement.NewPlacer(1000, nil).Explain(exampleCluster(), exampleBatch(lid), 42)
	fmt.Println(errors.Is(err, placement.ErrSandboxNotFound))
	fmt.Println(err)

	// Correct: use errors.Is rather than comparing error strings.
	fmt.Println(err != nil)
	// Output:
	// true
	// placement: sandbox not found in batch: 42
	// true
}

func ExampleStageCompile() {
	fmt.Println(placement.StageCompile, placement.StageTest, placement.StageGit)

	// Incorrect: the slowdown map must use these stage names; an unknown key
	// is ignored and contributes zero contention cost.
	fmt.Println(placement.NewPlacer(1, map[string]int64{"unknown": 100}).Place(
		&model.Cluster{Hosts: []model.Host{{ID: 1, Free: model.Resources{MilliCPU: 1, MemBytes: 1}, Running: 5, CacheBytes: 1}}},
		[]model.Sandbox{{ID: 1, Demand: model.Resources{MilliCPU: 1, MemBytes: 1}}},
		nil,
	)[0].Reason.ContentionNs)
	// Output:
	// compile test git
	// 0
}

func ExampleOutcomeChosen() {
	c := placement.CandidateDecision{Outcome: placement.OutcomeChosen}
	fmt.Println(c.Outcome)

	// Correct: exactly one candidate has OutcomeChosen when a host is chosen.
	fmt.Println(placement.OutcomeChosen)
	// Output:
	// chosen
	// chosen
}

func ExampleOutcomeDoesNotFit() {
	fmt.Println(placement.OutcomeDoesNotFit)

	// Incorrect: OutcomeDoesNotFit candidates are never the chosen host.
	c := placement.CandidateDecision{Fits: false, Outcome: placement.OutcomeDoesNotFit}
	fmt.Println(c.Fits)
	// Output:
	// does-not-fit
	// false
}

func ExampleOutcomeHigherCost() {
	fmt.Println(placement.OutcomeHigherCost)

	// Correct: a feasible candidate that lost on cost carries this outcome.
	c := placement.CandidateDecision{Fits: true, TotalNs: 10, Outcome: placement.OutcomeHigherCost}
	fmt.Println(c.TotalNs > 0)
	// Output:
	// higher-cost
	// true
}

func ExampleOutcomeTieBreakHostID() {
	fmt.Println(placement.OutcomeTieBreakHostID)

	// Correct: equal-cost hosts break ties by host ID ascending; the larger ID loses.
	c := placement.CandidateDecision{Fits: true, HostID: 5, TotalNs: 0, Outcome: placement.OutcomeTieBreakHostID}
	fmt.Println(c.HostID)
	// Output:
	// tie-break-host-id
	// 5
}
