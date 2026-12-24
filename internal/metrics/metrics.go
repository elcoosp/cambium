// Package metrics implements the metrics component.
package metrics

import (
	"fmt"
	"runtime"
	"sync"
)

// Metrics collects runtime metrics for the simulation.
type Metrics struct {
	// Events processed
	eventsProcessed uint64
	// Time spent in various stages
	stageTimes map[string]int64
	// Resource usage
	mu sync.Mutex
}

// NewMetrics creates a new Metrics collector.
func NewMetrics() *Metrics {
	return &Metrics{
		stageTimes: make(map[string]int64),
	}
}

// RecordEvent records that an event was processed.
func (m *Metrics) RecordEvent() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eventsProcessed++
}

// RecordStageTime records the time spent in a stage.
func (m *Metrics) RecordStageTime(stage string, durationNs int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stageTimes[stage] += durationNs
}

// EventsPerSecond returns the rate of events processed per second.
func (m *Metrics) EventsPerSecond() float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Simplified: return events per assumed second
	if m.eventsProcessed == 0 {
		return 0
	}
	return float64(m.eventsProcessed)
}

// MemoryStats returns current memory statistics.
func (m *Metrics) MemoryStats() *runtime.MemStats {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return &ms
}

// Summary returns a text summary of the metrics.
func (m *Metrics) Summary() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Build a simple summary
	total := m.eventsProcessed
	lines := []string{
		fmt.Sprintf("Events processed: %d", total),
		"Stage times:",
	}
	for stage, duration := range m.stageTimes {
		lines = append(lines, fmt.Sprintf("  %s: %d ns", stage, duration))
	}
	return join(lines, "\n")
}

func join(ss []string, sep string) string {
	if len(ss) == 0 {
		return ""
	}
	result := ss[0]
	for _, s := range ss[1:] {
		result += sep + s
	}
	return result
}
