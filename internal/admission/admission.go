// Package admission implements a bounded admission queue with deadlines for
// sandboxes that do not fit any host immediately.
package admission

import (
	"math"
	"sort"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

// State describes what happened to a sandbox in the admission queue.
type State string

// Queue states reported by Submit and Admit.
const (
	StateQueued   State = "queued"
	StateAssigned State = "assigned"
	StateExpired  State = "expired"
	StateRejected State = "rejected"
)

// SubmitResult is the result of Queue.Submit.
type SubmitResult struct {
	Sandbox    model.SandboxID `json:"sandbox"`
	State      State           `json:"state"`
	DeadlineNs int64           `json:"deadline_ns"`
}

// Outcome is the result of one admission attempt for a queued sandbox.
type Outcome struct {
	Sandbox    model.SandboxID `json:"sandbox"`
	State      State           `json:"state"`
	Host       uint32          `json:"host"`
	Reason     model.Reason    `json:"reason"`
	DeadlineNs int64           `json:"deadline_ns"`
}

type item struct {
	sandbox  model.Sandbox
	deadline int64
	seq      uint64
}

// Queue is a bounded, deterministic admission queue. Sandboxes wait in
// earliest-deadline-first order and are admitted one at a time against a
// working copy of the cluster view, so it never overcommits host resources.
//
// Overflow behaviour: when the queue is full, Submit rejects the new sandbox
// immediately (StateRejected) and keeps the existing entries. A capacity of
// zero or less rejects every submission.
//
// Expiry: an entry whose deadline is less than or equal to the injected clock
// at Admit time is removed and reported with StateExpired.
//
// Queue is not safe for concurrent use. It never reads wall-clock time: the
// only time source is the clock function passed to NewQueue.
type Queue struct {
	capacity int
	ttlNs    int64
	now      func() int64
	placer   *placement.Placer
	seq      uint64
	items    []item
}

// NewQueue creates a bounded admission queue. ttlNs is the relative deadline
// applied to submissions; now is the injected virtual clock in nanoseconds
// (nil is treated as a clock frozen at zero). A nil placer leaves entries
// queued until they expire.
func NewQueue(capacity int, ttlNs int64, now func() int64, placer *placement.Placer) *Queue {
	if now == nil {
		now = func() int64 { return 0 }
	}
	return &Queue{
		capacity: capacity,
		ttlNs:    ttlNs,
		now:      now,
		placer:   placer,
	}
}

// Len returns the number of entries currently waiting.
func (q *Queue) Len() int { return len(q.items) }

// Capacity returns the queue bound.
func (q *Queue) Capacity() int { return q.capacity }

// Submit enqueues sb with a deadline of now + ttlNs. It reports StateRejected
// when the queue is at capacity.
func (q *Queue) Submit(sb model.Sandbox) SubmitResult {
	now := q.now()
	deadline := addSat(now, q.ttlNs)
	if q.capacity <= 0 || len(q.items) >= q.capacity {
		return SubmitResult{Sandbox: sb.ID, State: StateRejected, DeadlineNs: deadline}
	}
	q.seq++
	q.items = append(q.items, item{sandbox: sb, deadline: deadline, seq: q.seq})
	return SubmitResult{Sandbox: sb.ID, State: StateQueued, DeadlineNs: deadline}
}

// Admit expires overdue entries and attempts to assign the rest in
// earliest-deadline-first order (ties by submission sequence). Each assignment
// updates a working copy of the view, so resources are never committed beyond
// each host's free capacity. Outcomes are returned in the same deterministic
// order; entries that still do not fit stay queued with StateQueued.
func (q *Queue) Admit(view *model.Cluster) []Outcome {
	if len(q.items) == 0 {
		return nil
	}
	now := q.now()
	sort.SliceStable(q.items, func(i, j int) bool {
		if q.items[i].deadline != q.items[j].deadline {
			return q.items[i].deadline < q.items[j].deadline
		}
		return q.items[i].seq < q.items[j].seq
	})

	var work *model.Cluster
	if view != nil && len(view.Hosts) > 0 && q.placer != nil {
		hosts := make([]model.Host, len(view.Hosts))
		for i := range view.Hosts {
			hosts[i] = view.Hosts[i]
			cached := make(map[model.LayerID]struct{}, len(view.Hosts[i].Cached)+4)
			for id := range view.Hosts[i].Cached {
				cached[id] = struct{}{}
			}
			hosts[i].Cached = cached
		}
		work = &model.Cluster{Hosts: hosts, Layers: view.Layers}
	}

	out := make([]Outcome, 0, len(q.items))
	remaining := q.items[:0]
	for i := range q.items {
		it := q.items[i]
		if it.deadline <= now {
			out = append(out, Outcome{
				Sandbox:    it.sandbox.ID,
				State:      StateExpired,
				Host:       model.UnassignedHost,
				DeadlineNs: it.deadline,
			})
			continue
		}
		if work == nil {
			remaining = append(remaining, it)
			out = append(out, Outcome{
				Sandbox:    it.sandbox.ID,
				State:      StateQueued,
				Host:       model.UnassignedHost,
				DeadlineNs: it.deadline,
			})
			continue
		}
		sb := [1]model.Sandbox{it.sandbox}
		var alloc [1]model.Assignment
		q.placer.Place(work, sb[:], alloc[:])
		if alloc[0].Host == model.UnassignedHost {
			remaining = append(remaining, it)
			out = append(out, Outcome{
				Sandbox:    it.sandbox.ID,
				State:      StateQueued,
				Host:       model.UnassignedHost,
				DeadlineNs: it.deadline,
			})
			continue
		}
		for hi := range work.Hosts {
			h := &work.Hosts[hi]
			if h.ID == alloc[0].Host {
				h.Free.MilliCPU -= it.sandbox.Demand.MilliCPU
				h.Free.MemBytes -= it.sandbox.Demand.MemBytes
				h.Running++
				for _, lid := range it.sandbox.Layers {
					h.Cached[lid] = struct{}{}
				}
				break
			}
		}
		out = append(out, Outcome{
			Sandbox:    it.sandbox.ID,
			State:      StateAssigned,
			Host:       alloc[0].Host,
			Reason:     alloc[0].Reason,
			DeadlineNs: it.deadline,
		})
	}
	for i := len(remaining); i < len(q.items); i++ {
		q.items[i] = item{}
	}
	q.items = remaining
	return out
}

func addSat(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}
