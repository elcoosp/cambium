// Package trace implements the trace component.
package trace

import (
	"math/rand"
	"sort"
)

// Trace represents a complete execution trace with events and sandboxes.
type Trace struct {
	// ID uniquely identifies this trace.
	ID string
	// Sandboxes is the list of sandboxes in the trace.
	Sandboxes []SandboxInfo
	// Events is the sequence of simulated events.
	Events []EventInfo
}

// SandboxInfo describes a sandbox's state in the trace.
type SandboxInfo struct {
	// ID is the sandbox identifier.
	ID uint64
	// Parent is the parent sandbox ID.
	Parent uint64
	// Layers are the layers associated with this sandbox.
	Layers []string // layer hashes as hex strings
	// Demand is the resource demand.
	Demand Resources
}

// Resources for a sandbox.
type Resources struct {
	MilliCPU int64
	MemBytes int64
}

// EventInfo describes a single event in the trace.
type EventInfo struct {
	// Type of the event.
	Type string
	// SandboxID the sandbox involved.
	SandboxID uint64
	// Timestamp when the event occurs.
	Timestamp int64
	// Payload additional event data.
	Payload interface{}
}

// Generator generates synthetic fork-tree traces.
type Generator struct {
	// rng is the random number generator (seeded for reproducibility).
	rng *rand.Rand
	// Fanout controls the branching factor.
	fanout int
	// Depth controls the tree depth.
	depth int
	// SandboxesPerLevel controls how many sandboxes per level.
	spl int
}

// NewGenerator creates a new trace generator with the given seed.
func NewGenerator(seed int64, fanout, depth, spl int) *Generator {
	return &Generator{
		rng:    rand.New(rand.NewSource(seed)),
		fanout: fanout,
		depth:  depth,
		spl:    spl,
	}
}

// generateHash generates a deterministic hex hash from a source string.
func generateHash(src string) string {
	h := make([]byte, 32)
	for i := range h {
		h[i] = byte(src[i%len(src)])
	}
	return toHex(h)
}

// Generate creates a synthetic fork-tree trace.
func (g *Generator) Generate() *Trace {
	t := &Trace{
		ID:        generateID(g.rng),
		Sandboxes: []SandboxInfo{},
		Events:    []EventInfo{},
	}

	// Generate fork tree
	var sandboxes []SandboxInfo
	// Root sandbox
	root := SandboxInfo{
		ID:     0,
		Parent: ^uint64(0), // no parent
		Layers: []string{generateHash("root")},
		Demand: Resources{MilliCPU: 100, MemBytes: 1024},
	}
	sandboxes = append(sandboxes, root)
	t.Sandboxes = append(t.Sandboxes, root)

	// Generate child sandboxes
	currentLevel := []SandboxInfo{root}
	for level := 1; level <= g.depth; level++ {
		var nextLevel []SandboxInfo
		for _, parent := range currentLevel {
			for i := 0; i < g.fanout; i++ {
				childID := uint64(len(sandboxes))
				childHash := generateHash("child") + "-" + generateHash(string(rune('a'+i)))
				child := SandboxInfo{
					ID:     childID,
					Parent: parent.ID,
					Layers: []string{childHash},
					Demand: Resources{MilliCPU: 100, MemBytes: 1024},
				}
				sandboxes = append(sandboxes, child)
				nextLevel = append(nextLevel, child)

				// Add events
				t.Events = append(t.Events, EventInfo{
					Type:      "fork",
					SandboxID: child.ID,
					Timestamp: int64(level),
					Payload: map[string]int{
						"fanout_index": i,
					},
				})
			}
		}
		currentLevel = nextLevel
		t.Sandboxes = append(t.Sandboxes, nextLevel...)
	}

	// Sort sandboxes by ID for deterministic output
	sort.Slice(t.Sandboxes, func(i, j int) bool {
		return t.Sandboxes[i].ID < t.Sandboxes[j].ID
	})

	return t
}

// generateID creates a deterministic trace ID.
func generateID(rng *rand.Rand) string {
	// Use a simple deterministic approach based on the seed
	// In a real implementation, this would use proper randomness
	return "trace-" + randSource(rng)
}

// randSource generates a random source string.
func randSource(_ *rand.Rand) string {
	return "seed"
}

// FanoutDistribution returns the distribution of fan-out values generated.
// This is used for fuzzing and distribution tests.
func FanoutDistribution(g *Generator, numSamples int) map[int]int {
	dist := make(map[int]int)
	for i := 0; i < numSamples; i++ {
		t := g.Generate()
		// Count the total number of sandboxes as a proxy for fan-out effect
		dist[len(t.Sandboxes)]++
	}
	return dist
}

// toHex converts a byte slice to a hex string.
func toHex(b []byte) string {
	h := make([]byte, len(b)*2)
	for i, v := range b {
		h[2*i] = hexTable[v>>4]
		h[2*i+1] = hexTable[v&0x0f]
	}
	return string(h)
}

var hexTable = "0123456789abcdef"
