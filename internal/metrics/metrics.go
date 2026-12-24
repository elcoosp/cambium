// Package metrics implements deterministic simulation metrics.
package metrics

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Metrics collects deterministic metrics against an injected clock. The clock
// returns virtual nanoseconds; wall-clock time is never read.
type Metrics struct {
	now             func() int64
	startNs         int64
	eventsProcessed uint64
	stageTimes      map[string]int64
	mu              sync.Mutex
}

// NewMetrics creates a Metrics collector. now must be non-nil and monotonic
// within a run.
func NewMetrics(now func() int64) *Metrics {
	m := &Metrics{now: now, stageTimes: make(map[string]int64)}
	if now != nil {
		m.startNs = now()
	}
	return m
}

// RecordEvent records that one event was processed.
func (m *Metrics) RecordEvent() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eventsProcessed++
}

// RecordStageTime adds durationNs spent in a named stage.
func (m *Metrics) RecordStageTime(stage string, durationNs int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stageTimes[stage] += durationNs
}

// Events returns the number of recorded events.
func (m *Metrics) Events() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.eventsProcessed
}

// EventsPerSecond returns the event rate over the injected clock's elapsed
// time. It returns 0 when no time has elapsed.
func (m *Metrics) EventsPerSecond() float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.now == nil || m.eventsProcessed == 0 {
		return 0
	}
	elapsedNs := m.now() - m.startNs
	if elapsedNs <= 0 {
		return 0
	}
	return float64(m.eventsProcessed) * 1e9 / float64(elapsedNs)
}

// StageTimes returns a copy of the per-stage durations.
func (m *Metrics) StageTimes() map[string]int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]int64, len(m.stageTimes))
	for k, v := range m.stageTimes {
		out[k] = v
	}
	return out
}

// Summary returns a deterministic text summary with sorted stage names.
func (m *Metrics) Summary() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, 0, len(m.stageTimes))
	for k := range m.stageTimes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%dns", k, m.stageTimes[k]))
	}
	return fmt.Sprintf("events=%d stages={%s}", m.eventsProcessed, strings.Join(parts, ", "))
}
