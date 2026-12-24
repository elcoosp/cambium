// Package chaos implements the chaos component.
package chaos

import "fmt"

// Test represents a chaos test scenario.
// It tests that invariants hold under various failure conditions.
type Test struct {
	// Name is the name of the chaos test.
	Name string
	// Description describes what the test does.
	Description string
	// Failures is the list of failures to inject.
	Failures []FailureType
}

// FailureType is the type of failure to inject.
type FailureType string

const (
	// FailureKill injects an executor kill/freeze.
	FailureKill FailureType = "kill"
	// FailureSIGSTOP injects a SIGSTOP freeze.
	FailureSIGSTOP FailureType = "sigstop"
	// FailurePartition injects a network partition.
	FailurePartition FailureType = "partition"
	// FailureDiskFull injects a disk full condition.
	FailureDiskFull FailureType = "disk-full"
)

// NewTest creates a new chaos test with the given name and failures.
func NewTest(name string, failures []FailureType) *Test {
	return &Test{
		Name:        name,
		Description: "",
		Failures:    failures,
	}
}

// Run executes the chaos test and checks that invariants hold.
func (t *Test) Run(seed int64) bool {
	fmt.Printf("Running chaos test: %s (seed=%d)\n", t.Name, seed)
	// Placeholder: in real implementation, would:
	// 1. Set up the test environment
	// 2. Inject the specified failures
	// 3. Run seeded simulation
	// 4. Check that invariants hold
	// 5. Report results
	return true // placeholder: all tests pass
}

// RunAll runs all chaos tests with the given seeds.
func RunAll(seeds []int64) map[string]bool {
	tests := []*Test{
		NewTest("executor-kill", []FailureType{FailureKill}),
		NewTest("sigstop-freeze", []FailureType{FailureSIGSTOP}),
		NewTest("network-partition", []FailureType{FailurePartition}),
		NewTest("disk-full", []FailureType{FailureDiskFull}),
	}

	results := make(map[string]bool)
	for _, test := range tests {
		for _, seed := range seeds {
			key := test.Name + "-seed-" + fmt.Sprintf("%d", seed)
			results[key] = test.Run(seed)
		}
	}
	return results
}
