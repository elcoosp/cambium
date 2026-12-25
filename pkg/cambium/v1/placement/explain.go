package placement

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// ErrSandboxNotFound is returned by Explain when the requested sandbox ID is
// not part of the batch.
var ErrSandboxNotFound = errors.New("placement: sandbox not found in batch")

// Candidate outcomes reported by Explain.
const (
	OutcomeChosen         = "chosen"
	OutcomeDoesNotFit     = "does-not-fit"
	OutcomeHigherCost     = "higher-cost"
	OutcomeTieBreakHostID = "tie-break-host-id"
)

// CandidateDecision is the evaluation of one host for the explained sandbox.
type CandidateDecision struct {
	HostID       uint32 `json:"host_id"`
	Fits         bool   `json:"fits"`
	TransferNs   int64  `json:"transfer_ns"`
	ContentionNs int64  `json:"contention_ns"`
	EvictionNs   int64  `json:"eviction_ns"`
	TotalNs      int64  `json:"total_ns"`
	Outcome      string `json:"outcome"`
}

// CostBreakdown is the chosen decision's cost in nanoseconds.
type CostBreakdown struct {
	TransferNs   int64 `json:"transfer_ns"`
	ContentionNs int64 `json:"contention_ns"`
	EvictionNs   int64 `json:"eviction_ns"`
	TotalNs      int64 `json:"total_ns"`
}

// Decision explains one sandbox placement: the chosen host, the cost
// breakdown and why every other candidate host lost.
type Decision struct {
	Sandbox    model.SandboxID     `json:"sandbox"`
	ChosenHost uint32              `json:"chosen_host"`
	Reason     CostBreakdown       `json:"reason"`
	Candidates []CandidateDecision `json:"candidates"`
}

// String renders the decision as a stable human-readable trace.
func (d Decision) String() string {
	var b strings.Builder
	if d.ChosenHost == model.UnassignedHost {
		fmt.Fprintf(&b, "sandbox %d -> unassigned (no host fits)\n", d.Sandbox)
	} else {
		fmt.Fprintf(&b, "sandbox %d -> host %d\n", d.Sandbox, d.ChosenHost)
	}
	fmt.Fprintf(&b, "chosen reason: transfer=%dns contention=%dns eviction=%dns total=%dns\n",
		d.Reason.TransferNs, d.Reason.ContentionNs, d.Reason.EvictionNs, d.Reason.TotalNs)
	b.WriteString("candidates:\n")
	for _, c := range d.Candidates {
		if !c.Fits {
			fmt.Fprintf(&b, "  host %d %s\n", c.HostID, c.Outcome)
			continue
		}
		fmt.Fprintf(&b, "  host %d %s transfer=%dns contention=%dns eviction=%dns total=%dns\n",
			c.HostID, c.Outcome, c.TransferNs, c.ContentionNs, c.EvictionNs, c.TotalNs)
	}
	return b.String()
}

// explainCapture records the candidate evaluations of one sandbox while
// Place runs. It is nil unless Explain is in flight, so Place stays
// allocation-free in the normal path.
type explainCapture struct {
	sandboxID    model.SandboxID
	found        bool
	chosenHost   uint32
	chosenReason model.Reason
	candidates   []CandidateDecision
}

func (c *explainCapture) addNotFit(hostID uint32) {
	c.candidates = append(c.candidates, CandidateDecision{
		HostID:  hostID,
		Fits:    false,
		Outcome: OutcomeDoesNotFit,
	})
}

func (c *explainCapture) addEvaluated(hostID uint32, reason model.Reason, total int64) {
	c.candidates = append(c.candidates, CandidateDecision{
		HostID:       hostID,
		Fits:         true,
		TransferNs:   reason.TransferNs,
		ContentionNs: reason.ContentionNs,
		EvictionNs:   reason.EvictionNs,
		TotalNs:      total,
	})
}

func (c *explainCapture) finish(chosenHost uint32, chosenReason model.Reason) {
	c.found = true
	c.chosenHost = chosenHost
	c.chosenReason = chosenReason
	chosenTotal := chosenReason.Total()
	for i := range c.candidates {
		cand := &c.candidates[i]
		switch {
		case !cand.Fits:
			cand.Outcome = OutcomeDoesNotFit
		case cand.HostID == chosenHost:
			cand.Outcome = OutcomeChosen
		case cand.TotalNs == chosenTotal:
			cand.Outcome = OutcomeTieBreakHostID
		default:
			cand.Outcome = OutcomeHigherCost
		}
	}
	sort.SliceStable(c.candidates, func(i, j int) bool {
		return c.candidates[i].HostID < c.candidates[j].HostID
	})
}

// Explain runs the same placement algorithm as Place and returns the decision
// trace for one sandbox in the batch: the chosen host, its cost breakdown and
// every candidate host's cost with the reason it lost.
func (p *Placer) Explain(view *model.Cluster, batch []model.Sandbox, sandboxID model.SandboxID) (Decision, error) {
	capture := &explainCapture{sandboxID: sandboxID}
	out := make([]model.Assignment, len(batch))
	p.place(view, batch, out, capture)
	if !capture.found {
		return Decision{}, fmt.Errorf("%w: %d", ErrSandboxNotFound, sandboxID)
	}
	return Decision{
		Sandbox:    sandboxID,
		ChosenHost: capture.chosenHost,
		Reason: CostBreakdown{
			TransferNs:   capture.chosenReason.TransferNs,
			ContentionNs: capture.chosenReason.ContentionNs,
			EvictionNs:   capture.chosenReason.EvictionNs,
			TotalNs:      capture.chosenReason.Total(),
		},
		Candidates: capture.candidates,
	}, nil
}
