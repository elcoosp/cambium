//go:build !linux

package executor

// LimitsSupported reports whether this platform can enforce CPU/memory limits.
//
// Non-Linux fallback: there is no cgroup v2 hierarchy, so configured limits
// are validated and reported by GetResources but commands run unconfined.
func LimitsSupported() bool { return false }

func applyLimits(_ Config, _ int) (func(), error) { return func() {}, nil }
