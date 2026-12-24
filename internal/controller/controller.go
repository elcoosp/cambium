// Package controller implements the controller component.
package controller

import (
	"fmt"
	"github.com/elcoosp/cambium/internal/model"
	"github.com/elcoosp/cambium/internal/placement"
)

// Controller manages sandbox placements, leases, and epochs.
// It is the central coordination point for the Cambium system.
type Controller struct {
	// ID uniquely identifies the controller.
	ID uint32
	// LeaseDuration is how long a lease lasts before expiry.
	LeaseDuration int64
	// EpochDuration is how long an epoch lasts before a new one starts.
	EpochDuration int64
	// Placer assigns sandboxes to executors.
	Placer *placement.Placer
}

// NewController creates a new Controller with the given config.
func NewController(id uint32, leaseDuration, epochDuration int64, placer *placement.Placer) *Controller {
	return &Controller{
		ID:            id,
		LeaseDuration: leaseDuration,
		EpochDuration: epochDuration,
		Placer:        placer,
	}
}

// PlaceSandboxes assigns a batch of sandboxes to executors.
func (c *Controller) PlaceSandboxes(view *model.Cluster, batch []model.Sandbox) []model.Assignment {
	return c.Placer.Place(view, batch, make([]model.Assignment, len(batch)))
}

// GrantLease grants a lease to an executor for a sandbox.
func (c *Controller) GrantLease(sandboxID uint64, executorID uint32, leaseEnd int64) error {
	fmt.Printf("Granting lease for sandbox %d to executor %d until %d\n", sandboxID, executorID, leaseEnd)
	return nil
}

// RevokeLease revokes a lease from an executor.
func (c *Controller) RevokeLease(sandboxID uint64, executorID uint32) error {
	fmt.Printf("Releasing lease for sandbox %d from executor %d\n", sandboxID, executorID)
	return nil
}

// StartEpoch starts a new epoch, fencing off old epoch results.
func (c *Controller) StartEpoch() error {
	fmt.Printf("Starting new epoch %d\n", c.ID)
	return nil
}
