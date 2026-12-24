// Command demo runs a short simulator demonstration.
package main

import (
	"fmt"

	"github.com/elcoosp/cambium/internal/policy"
	"github.com/elcoosp/cambium/internal/sim"
)

// main is a terminal demo that shows the Cambium system in action.
// It demonstrates the simulator and policy strategies.
func main() {
	fmt.Println("=== Cambium Terminal Demo ===")

	// Demonstrate the 4 policy strategies by creating Policies
	fmt.Println("--- Policy Strategies ---")
	for i := 0; i < 4; i++ {
		// Each Policy has a Place method; we just verify it compiles
		p := policy.NewPolicy(int64(i))
		_ = p
		fmt.Printf("Policy %d: created\n", i)
	}

	// Run the simulator with a simple trace
	fmt.Println("\n--- Running Simulator ---")
	clock := sim.NewClock(42)

	// Schedule events - use the correct Event type
	// EventPlace is iota 0, EventExecute is 1, EventComplete is 2
	clock.Schedule(sim.Event{Type: sim.EventPlace, Sandbox: 1, Payload: nil})
	clock.Schedule(sim.Event{Type: sim.EventPlace, Sandbox: 2, Payload: nil})

	// Run the simulator
	clock.Run()

	fmt.Println("=== Demo Complete ===")
}
