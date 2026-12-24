// Package simrelerror implements the simrelerror component.
package simrelerror

import "fmt"

// SimToRealErrorReport compares simulation results with real system results.
// It identifies discrepancies and publishes a method for understanding them.
type SimToRealErrorReport struct {
	// SimSeed is the seed used in the simulation.
	SimSeed int64
	// RealRunID is the identifier of the real system run.
	RealRunID string
	// Discrepancies lists the differences found.
	Discrepancies []*Discrepancy
}

// Discrepancy represents a difference between simulation and real results.
type Discrepancy struct {
	// Category is the type of discrepancy (e.g., "timing", "resource", "placement").
	Category string
	// Description describes the discrepancy.
	Description string
	// Severity indicates how serious the discrepancy is (low, medium, high).
	Severity string
}

// NewSimToRealErrorReport creates a new error report for the given sim seed and real run.
func NewSimToRealErrorReport(simSeed int64, realRunID string) *SimToRealErrorReport {
	return &SimToRealErrorReport{
		SimSeed:       simSeed,
		RealRunID:     realRunID,
		Discrepancies: make([]*Discrepancy, 0),
	}
}

// AddDiscrepancy adds a discrepancy to the report.
func (r *SimToRealErrorReport) AddDiscrepancy(category, description, severity string) {
	r.Discrepancies = append(r.Discrepancies, &Discrepancy{
		Category:    category,
		Description: description,
		Severity:    severity,
	})
}

// String returns a string representation of the error report.
func (r *SimToRealErrorReport) String() string {
	return fmt.Sprintf("SimToRealErrorReport(seed=%d, run=%s, discrepancies=%d)", r.SimSeed, r.RealRunID, len(r.Discrepancies))
}

// Report publishes the sim-to-real error analysis.
func (r *SimToRealErrorReport) Report() {
	fmt.Printf("=== Sim-to-Real Error Report ===\n")
	fmt.Printf("Simulation seed: %d\n", r.SimSeed)
	fmt.Printf("Real run ID: %s\n", r.RealRunID)
	fmt.Printf("Total discrepancies: %d\n", len(r.Discrepancies))

	for i, d := range r.Discrepancies {
		fmt.Printf("\n%d. [%s] %s (severity: %s)\n", i+1, d.Category, d.Description, d.Severity)
	}

	fmt.Println("\n=== End Report ===")
}
