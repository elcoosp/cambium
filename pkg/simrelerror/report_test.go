package simrelerror

import (
	"testing"

	googoleak "go.uber.org/goleak"
)

// TestGoleak ensures no goroutine leaks during test execution.
func TestGoleak(t *testing.T) {
	t.Helper()
	googoleak.VerifyNone(t)
}
