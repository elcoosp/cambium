package eviction

import (
	"testing"

	googoleak "go.uber.org/goleak"
)

// TestGoleak ensures no goroutine leaks during test execution.
// This should be added to TestMain in external test files.
func TestGoleak(t *testing.T) {
	t.Helper()
	googoleak.VerifyNone(t)
}
