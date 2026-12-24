//go:build unix && !race

package placement

import (
	"time"

	"golang.org/x/sys/unix"
)

// serviceClock measures the calling thread's CPU time so the pure decision
// service time excludes time the host scheduler descheduled the thread.
type serviceClock struct {
	startCPU  time.Duration
	startWall time.Time
	useCPU    bool
}

func startServiceClock() serviceClock {
	c, ok := threadCPUTime()
	return serviceClock{startCPU: c, startWall: time.Now(), useCPU: ok}
}

func (s serviceClock) since() time.Duration {
	if s.useCPU {
		if c, ok := threadCPUTime(); ok {
			return c - s.startCPU
		}
	}
	return time.Since(s.startWall)
}

func threadCPUTime() (time.Duration, bool) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts); err != nil {
		return 0, false
	}
	return time.Duration(ts.Sec)*time.Second + time.Duration(ts.Nsec), true
}
