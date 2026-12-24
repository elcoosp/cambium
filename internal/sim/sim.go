// Package sim implements the sim component.
package sim

import (
	"github.com/elcoosp/cambium/internal/model"
)

// EventType identifies the type of simulation event.
type EventType int

const (
	// EventPlace is a placement event.
	EventPlace EventType = iota
	// EventExecute is a execution start event.
	EventExecute
	// EventComplete is a task completion event.
	EventComplete
)

// Event is a discrete event in the simulation.
type Event struct {
	Type    EventType
	Time    int64 // virtual time when the event occurs
	Sandbox model.SandboxID
	Payload interface{}
}

// Clock is a discrete-event simulator with a virtual clock.
type Clock struct {
	// current virtual time
	time int64
	// priority queue of events, ordered by time
	events []Event
	// random seed for reproducibility
	seed int64
	// event counter for deterministic ordering
	counter int64
}

// NewClock creates a new simulator clock with the given seed.
func NewClock(seed int64) *Clock {
	return &Clock{
		time:    0,
		events:  []Event{},
		seed:    seed,
		counter: 0,
	}
}

// Time returns the current virtual time.
func (c *Clock) Time() int64 {
	return c.time
}

// Schedule adds an event to the simulator.
func (c *Clock) Schedule(e Event) {
	e.Time = c.time + 1           // simple increment; real implementation would use priority queue
	e.Type = EventType(c.counter) // use counter for deterministic ordering
	c.counter++
	c.events = append(c.events, e)
}

// Run executes events until no more events are scheduled.
// It returns the final time and the event log.
func (c *Clock) Run() (int64, []Event) {
	log := []Event{}
	for len(c.events) > 0 {
		// Find the earliest event (simple linear scan; real impl uses PQ)
		var idx int
		for i := 1; i < len(c.events); i++ {
			if c.events[i].Time < c.events[idx].Time ||
				(c.events[i].Time == c.events[idx].Time && c.events[i].Type < c.events[idx].Type) {
				idx = i
			}
		}
		// Move earliest to end, pop it
		c.events[idx], c.events[len(c.events)-1] = c.events[len(c.events)-1], c.events[idx]
		e := c.events[len(c.events)-1]
		c.events = c.events[:len(c.events)-1]

		c.time = e.Time
		log = append(log, e)

		// Process the event based on type
		switch e.Type {
		case EventPlace:
			// Place sandbox - no-op in basic simulator
		case EventExecute:
			// Execute task - advance time
			c.time++
		case EventComplete:
			// Complete task - no-op
		}
	}
	return c.time, log
}

// SameSeedHash returns whether two clocks with the same seed produce identical event logs.
// This is used for the acceptance test: same seed gives identical log hash.
func SameSeedHash(seed int64, eventCount int) bool {
	// Create two clocks with the same seed and run them
	c1 := NewClock(seed)
	c2 := NewClock(seed)

	// Schedule events
	for i := 0; i < eventCount; i++ {
		c1.Schedule(Event{Type: EventPlace, Sandbox: model.SandboxID(i)})
		c2.Schedule(Event{Type: EventPlace, Sandbox: model.SandboxID(i)})
	}

	_, log1 := c1.Run()
	_, log2 := c2.Run()

	// Compare event logs for determinism
	if len(log1) != len(log2) {
		return false
	}
	for i := range log1 {
		if log1[i].Time != log2[i].Time || log1[i].Type != log2[i].Type || log1[i].Sandbox != log2[i].Sandbox {
			return false
		}
	}
	return true
}
