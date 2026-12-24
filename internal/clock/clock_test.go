package clock

import (
	"testing"
	"time"
)

func TestFakeClockAfterFiresOnAdvance(t *testing.T) {
	clk := NewFake(time.Unix(100, 0))
	ch := clk.After(5 * time.Second)
	if clk.PendingTimers() != 1 {
		t.Fatalf("PendingTimers = %d, want 1", clk.PendingTimers())
	}
	clk.Advance(4 * time.Second)
	select {
	case <-ch:
		t.Fatal("timer fired early")
	default:
	}
	clk.Advance(time.Second)
	select {
	case got := <-ch:
		if !got.Equal(clk.Now()) {
			t.Fatalf("timer value %v != now %v", got, clk.Now())
		}
	case <-time.After(time.Second):
		t.Fatal("timer did not fire")
	}
	if clk.PendingTimers() != 0 {
		t.Fatalf("PendingTimers = %d, want 0", clk.PendingTimers())
	}
}
