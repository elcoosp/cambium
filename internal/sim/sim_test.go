package sim

import (
	"testing"

	googoleak "go.uber.org/goleak"
)

func TestMain(m *testing.M) { googoleak.VerifyTestMain(m) }

func TestProcessOrderByTimeThenSeq(t *testing.T) {
	c := NewClock(1)
	_ = c.ScheduleAt(20, Event{Type: EventComplete, Sandbox: 3})
	_ = c.ScheduleAt(10, Event{Type: EventExecute, Sandbox: 1})
	_ = c.ScheduleAt(10, Event{Type: EventPlace, Sandbox: 2})
	var got []uint64
	err := c.Run(HandlerFunc(func(c *Clock, e Event) error {
		got = append(got, e.Sandbox)
		if c.Time() != e.Time {
			t.Errorf("clock time %d != event time %d", c.Time(), e.Time)
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := []uint64{1, 2, 3}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

func TestEventTypesPreserved(t *testing.T) {
	c := NewClock(1)
	_ = c.ScheduleAt(5, Event{Type: EventExecute, Sandbox: 1})
	_ = c.ScheduleAt(10, Event{Type: EventComplete, Sandbox: 1})
	var types []EventType
	_ = c.Run(HandlerFunc(func(_ *Clock, e Event) error {
		types = append(types, e.Type)
		return nil
	}))
	if len(types) != 2 || types[0] != EventExecute || types[1] != EventComplete {
		t.Fatalf("types = %v", types)
	}
	if got := c.Log(); string(got) == "" {
		t.Fatal("empty log")
	}
}

func TestSameSeedSameLogHash1000Runs(t *testing.T) {
	var first [32]byte
	for i := 0; i < 1000; i++ {
		c := NewClock(42)
		for s := uint64(1); s <= 20; s++ {
			_ = c.ScheduleAt(int64(c.Rand().Intn(1000)), Event{Type: EventPlace, Sandbox: s, Host: uint32(c.Rand().Intn(4))})
		}
		err := c.Run(HandlerFunc(func(c *Clock, e Event) error {
			if e.Type == EventPlace {
				_ = c.ScheduleAfter(int64(c.Rand().Intn(10)+1), Event{Type: EventExecute, Sandbox: e.Sandbox, Host: e.Host})
			}
			return nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		h := c.LogHash()
		if i == 0 {
			first = h
			continue
		}
		if h != first {
			t.Fatalf("run %d hash %x != first %x", i, h, first)
		}
	}
}

func TestDifferentSeedDifferentLog(t *testing.T) {
	run := func(seed int64) [32]byte {
		c := NewClock(seed)
		for s := uint64(1); s <= 10; s++ {
			_ = c.ScheduleAt(int64(c.Rand().Intn(100)), Event{Type: EventPlace, Sandbox: s, Host: uint32(c.Rand().Intn(4))})
		}
		_ = c.Run(nil)
		return c.LogHash()
	}
	if run(1) == run(2) {
		t.Fatal("different seeds produced identical logs")
	}
}

func TestScheduleInPastAndDoubleRun(t *testing.T) {
	c := NewClock(1)
	_ = c.ScheduleAt(10, Event{Type: EventPlace, Sandbox: 1})
	_ = c.Run(nil)
	if err := c.ScheduleAt(5, Event{Type: EventPlace, Sandbox: 2}); err == nil {
		t.Fatal("scheduling in the past must fail")
	}
	if err := c.Run(nil); err == nil {
		t.Fatal("second Run must fail")
	}
	if err := c.ScheduleAfter(-1, Event{}); err == nil {
		t.Fatal("negative delay must fail")
	}
}

func BenchmarkClockRun(b *testing.B) {
	const events = 100_000
	c := NewClock(1)
	for i := 0; i < events; i++ {
		_ = c.ScheduleAt(int64(i), Event{Type: EventPlace, Sandbox: uint64(i), Host: uint32(i % 8)})
	}
	b.ResetTimer()
	var processed int
	for i := 0; i < b.N; i++ {
		c.Reset()
		for j := 0; j < events; j++ {
			_ = c.ScheduleAt(int64(j), Event{Type: EventPlace, Sandbox: uint64(j), Host: uint32(j % 8)})
		}
		_ = c.Run(nil)
		processed += events
	}
	b.StopTimer()
	b.ReportMetric(float64(processed)/b.Elapsed().Seconds(), "events/s")
}
