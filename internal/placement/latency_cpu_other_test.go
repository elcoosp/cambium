//go:build !unix && !race

package placement

import "time"

type serviceClock struct {
	start time.Time
}

func startServiceClock() serviceClock { return serviceClock{start: time.Now()} }

func (s serviceClock) since() time.Duration { return time.Since(s.start) }
