// Command demo runs a short simulator demonstration.
package main

import (
	"fmt"

	"github.com/elcoosp/cambium/internal/sim"
)

// main is a terminal demo that shows the Cambium system in action.
// It demonstrates the simulator and policy strategies.
func main() {
	fmt.Println("=== Cambium Terminal Demo ===")

	// Run the simulator with a simple trace
	fmt.Println("\n--- Running Simulator ---")
	clock := sim.NewClock(42)

	// Schedule events - use the correct Event type
	// EventPlace is iota 0, EventExecute is 1, EventComplete is 2
	_ = clock.ScheduleAt(1, sim.Event{Type: sim.EventPlace, Sandbox: 1})
	_ = clock.ScheduleAt(2, sim.Event{Type: sim.EventPlace, Sandbox: 2})

	// Run the simulator
	if err := clock.Run(nil); err != nil {
		panic(err)
	}
	hash := clock.LogHash()
	fmt.Printf("Processed %d events, log hash %x\n", clock.Sequence(), hash[:4])

	fmt.Println("=== Demo Complete ===")
}
