// Command chaos runs the seeded chaos harness and reports the pass count.
// Each seed is replayed against every failure type, so the total number of
// runs is seeds * 4. Exit status is non-zero when any run fails.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/elcoosp/cambium/internal/chaos"
)

func main() {
	runs := flag.Int("runs", 500, "total seeded runs (must be a multiple of 4)")
	flag.Parse()
	if *runs <= 0 || *runs%len(chaos.AllFailures) != 0 {
		fmt.Fprintln(os.Stderr, "chaos: -runs must be a positive multiple of 4")
		os.Exit(2)
	}
	seeds := make([]int64, *runs/len(chaos.AllFailures))
	for i := range seeds {
		seeds[i] = int64(i)
	}
	outcomes := chaos.RunAll(context.Background(), seeds)
	passed := 0
	byFailure := map[chaos.FailureType]int{}
	failed := map[chaos.FailureType]int{}
	for _, res := range outcomes {
		if res.Passed {
			passed++
			byFailure[res.Failure]++
			continue
		}
		failed[res.Failure]++
		fmt.Fprintf(os.Stderr, "FAIL seed=%d failure=%s: %v\n", res.Seed, res.Failure, res.Err)
	}
	fmt.Printf("chaos: %d/%d seeded runs passed (%d seeds x %d failure types)\n",
		passed, len(outcomes), len(seeds), len(chaos.AllFailures))
	for _, f := range chaos.AllFailures {
		fmt.Printf("  %-10s pass=%d fail=%d\n", f, byFailure[f], failed[f])
	}
	if passed != len(outcomes) {
		os.Exit(1)
	}
}
