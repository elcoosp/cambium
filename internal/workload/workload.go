package workload

import "fmt"

// Workload represents a real-world Go repository workload.
// It forkers a Go repo, applies patches, and runs go test in parallel.
type Workload struct {
	// RepoPath is the path to the original Go repository.
	RepoPath string
	// Patches are the patches to apply to the forked repo.
	Patches []string
	// Seeds are the random seeds for each forked branch.
	Seeds []int64
}

// NewWorkload creates a new Workload with the given repo and patches.
func NewWorkload(repoPath string, patches []string, seeds []int64) *Workload {
	return &Workload{
		RepoPath: repoPath,
		Patches:  patches,
		Seeds:    seeds,
	}
}

// ForkAndTest forks the repo, applies patches, and runs go test in parallel.
// Returns results for each seed.
func (w *Workload) ForkAndTest() []*WorkloadResult {
	results := make([]*WorkloadResult, len(w.Seeds))
	for i, seed := range w.Seeds {
		results[i] = &WorkloadResult{Seed: seed}
		// Placeholder: in real implementation, would:
		// 1. Fork the repo
		// 2. Apply patch i
		// 3. Run go test
		// 4. Capture results
		fmt.Printf("Forking repo %s with patch seed %d\n", w.RepoPath, seed)
	}
	return results
}

// WorkloadResult holds the results of a single fork+test run.
type WorkloadResult struct {
	// Seed is the random seed used for this run.
	Seed int64
	// Passed indicates if go test passed.
	Passed bool
	// Duration is how long go test took.
	Duration int64
	// Output is the test output summary.
	Output string
}

// Run executes the workload and returns results.
func (w *Workload) Run() []*WorkloadResult {
	return w.ForkAndTest()
}
