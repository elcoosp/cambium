// Package sim implements a deterministic discrete-event simulator.
package sim

import (
	"container/heap"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
)

// EventType identifies the type of simulation event.
type EventType int

const (
	// EventPlace is a placement event.
	EventPlace EventType = iota
	// EventExecute is an execution start event.
	EventExecute
	// EventComplete is a task completion event.
	EventComplete
)

// String returns the canonical event type name used in logs.
func (t EventType) String() string {
	switch t {
	case EventPlace:
		return "place"
	case EventExecute:
		return "execute"
	case EventComplete:
		return "complete"
	default:
		return fmt.Sprintf("unknown(%d)", int(t))
	}
}

// Event is a discrete event in the simulation.
type Event struct {
	Type    EventType
	Time    int64 // virtual time when the event occurs
	Seq     uint64
	Sandbox uint64
	Host    uint32
}

// Handler processes an event and may schedule follow-up events through the clock.
type Handler interface {
	Handle(c *Clock, e Event) error
}

// HandlerFunc adapts a function to Handler.
type HandlerFunc func(c *Clock, e Event) error

// Handle calls the wrapped function.
func (f HandlerFunc) Handle(c *Clock, e Event) error { return f(c, e) }

type eventHeap []Event

func (h eventHeap) Len() int { return len(h) }
func (h eventHeap) Less(i, j int) bool {
	if h[i].Time != h[j].Time {
		return h[i].Time < h[j].Time
	}
	return h[i].Seq < h[j].Seq
}
func (h eventHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *eventHeap) Push(x any)   { *h = append(*h, x.(Event)) }
func (h *eventHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	*h = old[:n-1]
	return e
}

// LogEntry is one canonical NDJSON line of the event log.
type LogEntry struct {
	Seq     uint64 `json:"seq"`
	Time    int64  `json:"time"`
	Type    string `json:"type"`
	Sandbox uint64 `json:"sandbox"`
	Host    uint32 `json:"host"`
}

// Clock is a discrete-event simulator with a virtual clock and seeded RNG.
// Events are processed in (Time, Seq) order; Seq is assigned on scheduling, so
// ties at the same virtual time are deterministic.
type Clock struct {
	now     int64
	seq     uint64
	seed    int64
	rng     *rand.Rand
	events  eventHeap
	log     []LogEntry
	started bool
}

// NewClock creates a new simulator clock with the given seed.
func NewClock(seed int64) *Clock {
	return &Clock{
		seed: seed,
		rng:  rand.New(rand.NewSource(seed)), //nolint:gosec // deterministic simulation requires math/rand
	}
}

// Seed returns the seed the clock was created with.
func (c *Clock) Seed() int64 { return c.seed }

// Time returns the current virtual time.
func (c *Clock) Time() int64 { return c.now }

// Rand returns the clock's seeded random source. It is the only randomness the
// simulator uses.
func (c *Clock) Rand() *rand.Rand { return c.rng }

// Pending returns the number of queued events.
func (c *Clock) Pending() int { return len(c.events) }

// Sequence returns the number of events processed so far.
func (c *Clock) Sequence() int { return len(c.log) }

// ScheduleAt queues an event at the given virtual time. Times in the past are
// rejected.
func (c *Clock) ScheduleAt(at int64, e Event) error {
	if at < c.now {
		return fmt.Errorf("sim: event scheduled in the past: time %d < now %d", at, c.now)
	}
	c.seq++
	e.Time = at
	e.Seq = c.seq
	heap.Push(&c.events, e)
	return nil
}

// ScheduleAfter queues an event delay virtual nanoseconds from now.
func (c *Clock) ScheduleAfter(delay int64, e Event) error {
	if delay < 0 {
		return fmt.Errorf("sim: negative delay %d", delay)
	}
	return c.ScheduleAt(c.now+delay, e)
}

// Schedule queues an event at the current virtual time.
func (c *Clock) Schedule(e Event) {
	if err := c.ScheduleAt(c.now, e); err != nil {
		panic(err) // scheduling at now cannot fail
	}
}

// Run processes events in (Time, Seq) order until the queue is empty or the
// handler returns an error. The simulator never uses wall-clock time.
func (c *Clock) Run(h Handler) error {
	if c.started {
		return errors.New("sim: clock already ran")
	}
	c.started = true
	for len(c.events) > 0 {
		e := heap.Pop(&c.events).(Event)
		c.now = e.Time
		if h != nil {
			if err := h.Handle(c, e); err != nil {
				return err
			}
		}
		c.log = append(c.log, LogEntry{
			Seq:     e.Seq,
			Time:    e.Time,
			Type:    e.Type.String(),
			Sandbox: e.Sandbox,
			Host:    e.Host,
		})
	}
	return nil
}

// Log returns the canonical NDJSON event log, one object per processed event.
func (c *Clock) Log() []byte {
	out := make([]byte, 0, len(c.log)*64)
	for _, entry := range c.log {
		line, err := json.Marshal(entry)
		if err != nil {
			panic(err) // LogEntry always marshals
		}
		out = append(out, line...)
		out = append(out, '\n')
	}
	return out
}

// LogHash returns the SHA-256 of the canonical NDJSON event log.
func (c *Clock) LogHash() [32]byte {
	return sha256.Sum256(c.Log())
}

// Reset clears the log and queue and resets the clock to time zero with the
// same seed. Used to replay a run without allocating a new clock.
func (c *Clock) Reset() {
	c.now = 0
	c.seq = 0
	c.events = nil
	c.log = nil
	c.started = false
	c.rng = rand.New(rand.NewSource(c.seed)) //nolint:gosec // deterministic simulation
}
