package trace_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

func ExampleVersion() {
	fmt.Println(trace.Version)

	// Incorrect: a trace with any other version is rejected by Validate and Parse.
	tr := trace.Generate(trace.DefaultConfig(1, 1, 0))
	tr.Version = 2
	fmt.Println(trace.Validate(tr))
	// Output:
	// 1
	// trace: invalid version: unsupported version 2
}

func ExampleLayer() {
	l := trace.Layer{ID: strings.Repeat("a", 64), Bytes: 4096}
	fmt.Println(len(l.ID), l.Bytes)

	// Incorrect: layer IDs must be 64 hex characters; short IDs fail validation.
	tr := trace.Generate(trace.DefaultConfig(1, 1, 0))
	tr.Sandboxes[0].Layers = []trace.Layer{{ID: "short", Bytes: 1}}
	fmt.Println(trace.Validate(tr))
	// Output:
	// 64 4096
	// trace: invalid sandboxes[0].layers[0].id: layer id must be 64 hex characters
}

func ExampleDemand() {
	d := trace.Demand{MilliCPU: 100, MemBytes: 1 << 20}
	fmt.Println(d.MilliCPU, d.MemBytes)

	// Incorrect: negative demand is rejected by validation.
	tr := trace.Generate(trace.DefaultConfig(1, 1, 0))
	tr.Sandboxes[0].Demand.MilliCPU = -1
	fmt.Println(trace.Validate(tr))
	// Output:
	// 100 1048576
	// trace: invalid sandboxes[0].demand: negative demand
}

func ExampleSandbox() {
	sb := trace.Sandbox{
		ID:     2,
		Parent: 1,
		Layers: []trace.Layer{{ID: strings.Repeat("a", 64), Bytes: 10}},
		Demand: trace.Demand{MilliCPU: 1, MemBytes: 1},
	}
	fmt.Println(sb.ID, sb.Parent, len(sb.Layers))

	// Correct: layers list inherited parent layers first, then private deltas.
	fmt.Println(trace.InheritedFrom(sb, sb))
	// Output:
	// 2 1 1
	// true
}

func ExampleTrace() {
	tr := &trace.Trace{
		Version: trace.Version,
		ID:      "trace-demo",
		Sandboxes: []trace.Sandbox{{
			ID:     1,
			Demand: trace.Demand{MilliCPU: 100, MemBytes: 1 << 20},
		}},
	}
	fmt.Println(tr.Version, tr.ID, len(tr.Sandboxes))

	// Incorrect: a trace with no sandboxes is invalid.
	tr.Sandboxes = nil
	fmt.Println(trace.Validate(tr))
	// Output:
	// 1 trace-demo 1
	// trace: invalid sandboxes: trace has no sandboxes
}

func ExampleConfig() {
	cfg := trace.Config{
		Seed:           7,
		Fanout:         2,
		Depth:          1,
		BaseLayers:     2,
		BaseLayerBytes: 1024,
		PrivateMin:     1,
		PrivateMax:     1,
		PrivateBytes:   512,
		CPUMilli:       100,
		MemBytes:       1 << 20,
		CreateNs:       1,
	}
	tr := trace.Generate(cfg)
	fmt.Println(tr.Seed, len(tr.Sandboxes))

	// Correct: Generate clamps a fan-out below 1 to 1 rather than panicking.
	cfg.Fanout = 0
	fmt.Println(trace.Generate(cfg).Fanout)
	// Output:
	// 7 2
	// 1
}

func ExampleDefaultConfig() {
	cfg := trace.DefaultConfig(3, 2, 4)
	fmt.Println(cfg.Seed, cfg.Fanout, cfg.Depth)
	fmt.Println(cfg.BaseLayers, cfg.BaseLayerBytes)
	fmt.Println(cfg.PrivateMin, cfg.PrivateMax, cfg.PrivateBytes)

	// Incorrect: mutating the returned config is fine (it is a value), but the
	// defaults are intentionally small, not production workload sizes.
	fmt.Println(trace.Generate(trace.DefaultConfig(3, 2, 4)).Version)
	// Output:
	// 3 2 4
	// 2 4096
	// 1 3 2048
	// 1
}

func ExampleGenerate() {
	tr := trace.Generate(trace.DefaultConfig(1, 2, 2))
	fmt.Println(tr.Version, tr.ID, len(tr.Sandboxes))
	fmt.Println(trace.Validate(tr))

	// Correct: generation is deterministic for a seed, so the same config
	// always yields the same sandbox count and layer digests.
	again := trace.Generate(trace.DefaultConfig(1, 2, 2))
	fmt.Println(len(again.Sandboxes) == len(tr.Sandboxes))
	// Output:
	// 1 trace-0000000000000001 6
	// <nil>
	// true
}

func ExampleEncode() {
	tr := trace.Generate(trace.DefaultConfig(1, 1, 0))
	enc, err := trace.Encode(tr)
	if err != nil {
		fmt.Println("encode:", err)
	}
	fmt.Println(bytes.HasSuffix(enc, []byte("\n")))

	// Correct: Encode output round-trips through Parse.
	back, err := trace.Parse(bytes.NewReader(enc))
	fmt.Println(err, back.ID == tr.ID)
	// Output:
	// true
	// <nil> true
}

func ExampleParse() {
	raw := `{"version":1,"id":"demo","seed":1,"fanout":1,"depth":0,"sandboxes":[{"id":1,"parent":0,"layers":[],"demand":{"milli_cpu":1,"mem_bytes":1},"created_ns":0}]}`
	tr, err := trace.Parse(strings.NewReader(raw))
	fmt.Println(err, tr.ID, len(tr.Sandboxes))

	// Incorrect: unknown fields are rejected rather than silently ignored.
	_, err = trace.Parse(strings.NewReader(strings.Replace(raw, `"version":1`, `"version":1,"extra":true`, 1)))
	fmt.Println(errors.Is(err, trace.ErrTrailingData), err != nil)
	// Output:
	// <nil> demo 1
	// false true
}

func ExampleValidate() {
	tr := trace.Generate(trace.DefaultConfig(1, 2, 1))
	fmt.Println(trace.Validate(tr))

	// Incorrect: a nil trace is invalid, not a panic.
	fmt.Println(trace.Validate(nil))
	// Output:
	// <nil>
	// trace: invalid trace: nil trace
}

func ExampleValidationError() {
	err := trace.Validate(&trace.Trace{})
	fmt.Println(err)

	// Correct: branch on the field through errors.As rather than matching text.
	var ve *trace.ValidationError
	if errors.As(err, &ve) {
		fmt.Println(ve.Field, ve.Message)
	}
	// Output:
	// trace: invalid version: unsupported version 0
	// version unsupported version 0
}

func ExampleValidationError_Error() {
	ve := &trace.ValidationError{Field: "id", Message: "empty trace id"}
	fmt.Println(ve.Error())

	// Correct: the message includes the field that failed validation.
	ve.Field = "sandboxes"
	ve.Message = "trace has no sandboxes"
	fmt.Println(ve.Error())
	// Output:
	// trace: invalid id: empty trace id
	// trace: invalid sandboxes: trace has no sandboxes
}

func ExampleErrTrailingData() {
	raw := `{"version":1,"id":"t","seed":1,"fanout":1,"depth":0,"sandboxes":[{"id":1,"parent":0,"layers":[],"demand":{"milli_cpu":1,"mem_bytes":1},"created_ns":0}]}{}`
	_, err := trace.Parse(strings.NewReader(raw))
	fmt.Println(errors.Is(err, trace.ErrTrailingData))

	// Correct: exactly one JSON object is allowed per trace stream.
	fmt.Println(err)
	// Output:
	// true
	// trace: trailing data after JSON object
}

func ExampleFanoutHistogram() {
	tr := trace.Generate(trace.DefaultConfig(5, 3, 2))
	hist := trace.FanoutHistogram(tr)
	children := 0
	for _, n := range hist {
		children += n
	}
	fmt.Println(children == len(tr.Sandboxes)-1)

	// Incorrect: the root has parent 0 and is not counted as a child of anyone.
	if _, ok := hist[0]; ok {
		fmt.Println("unexpected root entry")
	}
	fmt.Println(len(hist) > 0)
	// Output:
	// true
	// true
}

func ExampleInheritedFrom() {
	tr := trace.Generate(trace.DefaultConfig(2, 2, 2))
	child := tr.Sandboxes[len(tr.Sandboxes)-1]
	var parent trace.Sandbox
	for _, sb := range tr.Sandboxes {
		if sb.ID == child.Parent {
			parent = sb
		}
	}
	fmt.Println(trace.InheritedFrom(child, parent))

	// Incorrect: a child does not inherit a layer it does not list, even when
	// the parent holds it.
	truncated := trace.Sandbox{Layers: child.Layers[:0]}
	fmt.Println(trace.InheritedFrom(truncated, parent))
	// Output:
	// true
	// false
}

func ExampleSortLayers() {
	layers := []trace.Layer{{ID: "bb"}, {ID: "aa"}, {ID: "cc"}}
	trace.SortLayers(layers)
	fmt.Println(layers[0].ID, layers[1].ID, layers[2].ID)

	// Correct: sorting is by layer ID, the canonical comparison order.
	layers = []trace.Layer{{ID: "b"}, {ID: "a"}}
	trace.SortLayers(layers)
	fmt.Println(layers[0].ID)
	// Output:
	// aa bb cc
	// a
}
