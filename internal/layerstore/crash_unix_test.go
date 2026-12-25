//go:build unix

package layerstore

import (
	"os"
	"syscall"
)

func crashSignalsSupported() bool { return true }

func killSelf() { _ = syscall.Kill(os.Getpid(), syscall.SIGKILL) }
