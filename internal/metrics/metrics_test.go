package metrics

import (
	"testing"
)

func TestRateUsesInjectedClock(t *testing.T) {
	now := int64(0)
	m := NewMetrics(func() int64 { return now })
	m.RecordEvent()
	m.RecordEvent()
	if got := m.EventsPerSecond(); got != 0 {
		t.Fatalf("zero elapsed should give 0 rate, got %v", got)
	}
	now = 2_000_000_000 // 2 virtual seconds
	if got := m.EventsPerSecond(); got != 1 {
		t.Fatalf("rate = %v, want 1 event/s", got)
	}
	if m.Events() != 2 {
		t.Fatalf("Events = %d", m.Events())
	}
}

func TestSummarySorted(t *testing.T) {
	m := NewMetrics(func() int64 { return 0 })
	m.RecordStageTime("test", 5)
	m.RecordStageTime("compile", 10)
	m.RecordStageTime("git", 1)
	if got, want := m.Summary(), "events=0 stages={compile=10ns, git=1ns, test=5ns}"; got != want {
		t.Fatalf("Summary() = %q, want %q", got, want)
	}
	st := m.StageTimes()
	st["compile"] = 99
	if m.Summary() == "events=0 stages={compile=99ns, git=1ns, test=5ns}" {
		t.Fatal("StageTimes must return a copy")
	}
}
