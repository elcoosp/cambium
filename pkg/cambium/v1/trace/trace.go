// Package trace implements version 1 workload traces: the schema, a strict
// parser and encoder, validation, and a deterministic synthetic fork-tree
// generator with real SHA-256 layer identifiers.
package trace

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"sort"
)

// Version is the only trace schema version this package accepts.
const Version = 1

// Layer is a content-addressed layer in a trace.
type Layer struct {
	ID    string `json:"id"`
	Bytes int64  `json:"bytes"`
}

// Demand is the resource demand of a sandbox.
type Demand struct {
	MilliCPU int64 `json:"milli_cpu"`
	MemBytes int64 `json:"mem_bytes"`
}

// Sandbox is one node of the fork tree. Layers includes all inherited parent
// layers followed by the sandbox's private delta layers.
type Sandbox struct {
	ID        uint64  `json:"id"`
	Parent    uint64  `json:"parent"`
	Layers    []Layer `json:"layers"`
	Demand    Demand  `json:"demand"`
	CreatedNs int64   `json:"created_ns"`
}

// Trace is a versioned fork-tree workload trace.
type Trace struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Seed      int64     `json:"seed"`
	Fanout    int       `json:"fanout"`
	Depth     int       `json:"depth"`
	Sandboxes []Sandbox `json:"sandboxes"`
}

// Config controls the synthetic lineage generator.
type Config struct {
	Seed           int64
	Fanout         int   // maximum children per sandbox
	Depth          int   // fork generations
	BaseLayers     int   // root layers
	BaseLayerBytes int64 // bytes per root layer
	PrivateMin     int   // minimum private delta layers per child
	PrivateMax     int   // maximum private delta layers per child
	PrivateBytes   int64 // upper bound for a private layer size
	CPUMilli       int64
	MemBytes       int64
	CreateNs       int64 // virtual time between creations
}

// DefaultConfig returns a small deterministic workload configuration.
func DefaultConfig(seed int64, fanout, depth int) Config {
	return Config{
		Seed:           seed,
		Fanout:         fanout,
		Depth:          depth,
		BaseLayers:     2,
		BaseLayerBytes: 4096,
		PrivateMin:     1,
		PrivateMax:     3,
		PrivateBytes:   2048,
		CPUMilli:       100,
		MemBytes:       1 << 20,
		CreateNs:       1,
	}
}

// Generate produces a deterministic fork tree. Each child inherits every layer
// of its parent and adds its own private delta layers with real SHA-256 content
// identifiers derived from the seed.
func Generate(cfg Config) *Trace {
	if cfg.Fanout < 1 {
		cfg.Fanout = 1
	}
	if cfg.Depth < 0 {
		cfg.Depth = 0
	}
	if cfg.PrivateMax < cfg.PrivateMin {
		cfg.PrivateMax = cfg.PrivateMin
	}
	rng := rand.New(rand.NewSource(cfg.Seed)) //nolint:gosec // deterministic trace generation
	t := &Trace{
		Version: Version,
		ID:      fmt.Sprintf("trace-%016x", cfg.Seed),
		Seed:    cfg.Seed,
		Fanout:  cfg.Fanout,
		Depth:   cfg.Depth,
	}

	idSeq := uint64(0)
	nextID := func() uint64 {
		idSeq++
		return idSeq
	}

	root := Sandbox{ID: nextID(), Parent: 0, Demand: Demand{MilliCPU: cfg.CPUMilli, MemBytes: cfg.MemBytes}}
	for i := 0; i < cfg.BaseLayers; i++ {
		root.Layers = append(root.Layers, Layer{
			ID:    contentID(cfg.Seed, "root", int64(i)),
			Bytes: cfg.BaseLayerBytes,
		})
	}
	t.Sandboxes = append(t.Sandboxes, root)

	level := []Sandbox{root}
	created := int64(0)
	for d := 0; d < cfg.Depth; d++ {
		var next []Sandbox
		for _, parent := range level {
			children := rng.Intn(cfg.Fanout) + 1
			for c := 0; c < children; c++ {
				created += cfg.CreateNs
				child := Sandbox{
					ID:        nextID(),
					Parent:    parent.ID,
					Demand:    Demand{MilliCPU: cfg.CPUMilli, MemBytes: cfg.MemBytes},
					CreatedNs: created,
				}
				// Inheritance: the child starts with every parent layer.
				child.Layers = append(child.Layers, parent.Layers...)
				priv := cfg.PrivateMin
				if cfg.PrivateMax > cfg.PrivateMin {
					priv += rng.Intn(cfg.PrivateMax - cfg.PrivateMin + 1)
				}
				for p := 0; p < priv; p++ {
					sz := cfg.PrivateBytes
					if cfg.PrivateBytes > 1 {
						sz = rng.Int63n(cfg.PrivateBytes) + 1
					}
					child.Layers = append(child.Layers, Layer{
						ID:    contentID(cfg.Seed, fmt.Sprintf("sandbox-%d", child.ID), int64(p)),
						Bytes: sz,
					})
				}
				next = append(next, child)
				t.Sandboxes = append(t.Sandboxes, child)
			}
		}
		level = next
	}
	return t
}

// contentID derives a real SHA-256 content identifier from synthetic content.
func contentID(seed int64, scope string, index int64) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "cambium-trace-v1|%d|%s|%d", seed, scope, index)
	return hex.EncodeToString(h.Sum(nil))
}

// Encode writes the canonical JSON encoding of the trace with a trailing newline.
func Encode(t *Trace) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(t); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ValidationError describes an invalid trace field.
type ValidationError struct {
	Field   string
	Message string
}

// Error returns the invalid field name and the reason it was rejected.
func (e *ValidationError) Error() string {
	return fmt.Sprintf("trace: invalid %s: %s", e.Field, e.Message)
}

// ErrTrailingData is returned when a trace has extra content after the JSON object.
var ErrTrailingData = errors.New("trace: trailing data after JSON object")

// Parse decodes and validates a version 1 trace. Unknown fields are rejected.
func Parse(r io.Reader) (*Trace, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var t Trace
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("trace: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, ErrTrailingData
		}
		return nil, fmt.Errorf("trace: trailing data: %w", err)
	}
	if err := Validate(&t); err != nil {
		return nil, err
	}
	return &t, nil
}

// Validate checks schema invariants: version, IDs, parent links, layer digests
// and sizes.
func Validate(t *Trace) error {
	if t == nil {
		return &ValidationError{Field: "trace", Message: "nil trace"}
	}
	if t.Version != Version {
		return &ValidationError{Field: "version", Message: fmt.Sprintf("unsupported version %d", t.Version)}
	}
	if t.ID == "" {
		return &ValidationError{Field: "id", Message: "empty trace id"}
	}
	if len(t.Sandboxes) == 0 {
		return &ValidationError{Field: "sandboxes", Message: "trace has no sandboxes"}
	}
	seen := make(map[uint64]struct{}, len(t.Sandboxes))
	for i, sb := range t.Sandboxes {
		if sb.ID == 0 {
			return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].id", i), Message: "zero id"}
		}
		if _, dup := seen[sb.ID]; dup {
			return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].id", i), Message: fmt.Sprintf("duplicate id %d", sb.ID)}
		}
		if i > 0 && sb.Parent == 0 {
			return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].parent", i), Message: "non-root sandbox has parent 0"}
		}
		if sb.Parent != 0 {
			if _, ok := seen[sb.Parent]; !ok {
				return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].parent", i), Message: fmt.Sprintf("parent %d not defined before child", sb.Parent)}
			}
		}
		if sb.Demand.MilliCPU < 0 || sb.Demand.MemBytes < 0 {
			return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].demand", i), Message: "negative demand"}
		}
		if sb.CreatedNs < 0 {
			return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].created_ns", i), Message: "negative creation time"}
		}
		for j, lid := range sb.Layers {
			if len(lid.ID) != sha256.Size*2 {
				return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].layers[%d].id", i, j), Message: "layer id must be 64 hex characters"}
			}
			if _, err := hex.DecodeString(lid.ID); err != nil {
				return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].layers[%d].id", i, j), Message: "layer id is not hex"}
			}
			if lid.Bytes <= 0 {
				return &ValidationError{Field: fmt.Sprintf("sandboxes[%d].layers[%d].bytes", i, j), Message: "layer bytes must be positive"}
			}
		}
		seen[sb.ID] = struct{}{}
	}
	return nil
}

// FanoutHistogram returns the number of children per parent, keyed by parent ID.
func FanoutHistogram(t *Trace) map[uint64]int {
	out := make(map[uint64]int, len(t.Sandboxes))
	for _, sb := range t.Sandboxes {
		if sb.Parent != 0 {
			out[sb.Parent]++
		}
	}
	return out
}

// InheritedFrom reports whether child inherits every layer of parent.
func InheritedFrom(child, parent Sandbox) bool {
	have := make(map[string]struct{}, len(child.Layers))
	for _, l := range child.Layers {
		have[l.ID] = struct{}{}
	}
	for _, l := range parent.Layers {
		if _, ok := have[l.ID]; !ok {
			return false
		}
	}
	return true
}

// SortLayers orders layers by ID for canonical comparison.
func SortLayers(layers []Layer) {
	sort.Slice(layers, func(i, j int) bool { return layers[i].ID < layers[j].ID })
}
