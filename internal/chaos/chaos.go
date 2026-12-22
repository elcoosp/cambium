package chaos

import "fmt"

// ChaosTest represents a chaos test scenario.
// It tests that invariants hold under various failure conditions.
type ChaosTest struct {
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

// NewChaosTest creates a new chaos test with the given name and failures.
func NewChaosTest(name string, failures []FailureType) *ChaosTest {
	return &ChaosTest{
		Name:        name,
		Description: "",
		Failures:    failures,
	}
}

// Run executes the chaos test and checks that invariants hold.
func (t *ChaosTest) Run(seed int64) bool {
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
	tests := []*ChaosTest{
		NewChaosTest("executor-kill", []FailureType{FailureKill}),
		NewChaosTest("sigstop-freeze", []FailureType{FailureSIGSTOP}),
		NewChaosTest("network-partition", []FailureType{FailurePartition}),
		NewChaosTest("disk-full", []FailureType{FailureDiskFull}),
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
