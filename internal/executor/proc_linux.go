//go:build linux

package executor

import (
	"sync"
	"syscall"
	"time"
)

const prSetChildSubreaper = 36

var subreaperOnce sync.Once

// ensureSubreaper marks the current process as a child subreaper so orphaned
// grandchildren of sandbox commands are reparented to us and can be reaped
// instead of lingering as zombies under a non-reaping PID 1 (for example in
// containers).
func ensureSubreaper() {
	subreaperOnce.Do(func() {
		_, _, _ = syscall.RawSyscall6(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0, 0, 0, 0)
	})
}

// reapGroup reaps any children in pgid that were reparented to this process
// after their parent died. It polls with WNOHANG until the group has no
// remaining children or the deadline expires.
func reapGroup(pgid int) {
	deadline := time.Now().Add(2 * time.Second)
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-pgid, &ws, syscall.WNOHANG, nil)
		switch {
		case err == syscall.EINTR:
			continue
		case err == syscall.ECHILD, err != nil:
			return
		case pid > 0:
			continue
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}
