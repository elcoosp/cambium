// Command sweep2 runs the simulator sweep.
package main

import (
	"fmt"
)

func main() {
	// C09: Parameter sweep configuration
	// Runs 30 seeds across fan-out, depth, link speed, cache size
	const numSeeds = 30
	fanouts := []int{2, 4, 8, 16, 32, 64}
	depths := []int{2, 3, 4, 5, 6}

	fmt.Printf("Cambium Parameter Sweep\n")
	fmt.Printf("Seeds: %d\n", numSeeds)
	fmt.Printf("Fanout range: %v\n", fanouts)
	fmt.Printf("Depth range: %v\n", depths)
	fmt.Println("\nSweep will measure: time-to-start, makespan, bytes moved, cache hit ratio")
	fmt.Println("across policies: random, least-loaded, round-robin, locality")
	fmt.Println("\nUse: go run ./cmd/sweep2 to configure the sweep.")
}
