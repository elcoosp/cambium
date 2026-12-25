//go:build unix

package executor

import (
	"errors"
	"syscall"
)

func processSignalsSupported() bool { return true }

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
