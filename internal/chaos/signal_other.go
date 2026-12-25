//go:build !unix

package chaos

import (
	"context"
	"errors"
	"time"
)

var errSignalsUnsupported = errors.New("chaos: process signals are unsupported on this platform")

func waitPID(_ context.Context, _ string, _ time.Duration) (int, error) {
	return 0, errSignalsUnsupported
}

func killHard(int) error { return errSignalsUnsupported }

func stopProcess(int) error { return errSignalsUnsupported }

func waitProcessGone(int, time.Duration) error { return errSignalsUnsupported }

func isProcessStopped(int) bool { return false }

// SignalsSupported reports whether this platform can send POSIX process signals.
func SignalsSupported() bool { return false }
