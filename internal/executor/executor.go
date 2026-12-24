// Package executor implements the executor component.
package executor

import "fmt"

// Config holds the configuration for an executor.
type Config struct {
	// ID uniquely identifies the executor.
	ID uint32
	// CgroupCPULimitMilliCPU is the CPU limit in milli-CPUs.
	CgroupCPULimitMilliCPU int64
	// CgroupMemLimitBytes is the memory limit in bytes.
	CgroupMemLimitBytes int64
	// LinkBytes is the peer transfer link speed in bytes/sec.
	LinkBytes int64
	// ThrottleRate is the I/O throttle rate in bytes/sec.
	ThrottleRate int64
}

// NewExecutor creates a new Executor with the given config.
func NewExecutor(cfg Config) *Executor {
	return &Executor{cfg: cfg}
}

// Executor runs sandboxes.
type Executor struct {
	cfg Config
}

// Run runs a sandbox command.
func (e *Executor) Run(sandboxID uint64, cmd []string) error {
	fmt.Printf("Running sandbox %d: %v\n", sandboxID, cmd)
	return nil
}

// Transfer transfers a layer peer.
func (e *Executor) Transfer(layerDigest [32]byte, _ *Executor) error {
	fmt.Printf("Transferring layer %x to another executor\n", layerDigest)
	return nil
}

// Throttle applies I/O throttling.
func (e *Executor) Throttle(rate int64) {
	fmt.Printf("Throttling I/O at %d bytes/sec\n", rate)
}

// GetResources returns the current resource usage.
func (e *Executor) GetResources() (milliCPU int64, memBytes int64) {
	return 0, 0
}
