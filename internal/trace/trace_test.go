package trace

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	googoleak "go.uber.org/goleak"
)

func TestMain(m *testing.M) { googoleak.VerifyTestMain(m) }

func TestGenerateLineageInheritanceAndPrivateDeltas(t *testing.T) {
	tr := Generate(DefaultConfig(3, 3, 3))
	if err := Validate(tr); err != nil {
		t.Fatalf("generated trace invalid: %v", err)
	}
	byID := make(map[uint64]Sandbox, len(tr.Sandboxes))
	for _, sb := range tr.Sandboxes {
		byID[sb.ID] = sb
	}
	root := tr.Sandboxes[0]
	if root.Parent != 0 {
		t.Fatal("first sandbox must be the root")
	}
	for _, sb := range tr.Sandboxes[1:] {
		parent, ok := byID[sb.Parent]
		if !ok {
			t.Fatalf("sandbox %d references unknown parent %d", sb.ID, sb.Parent)
		}
		if !InheritedFrom(sb, parent) {
			t.Fatalf("sandbox %d does not inherit all parent layers", sb.ID)
		}
		if len(sb.Layers) <= len(parent.Layers) {
			t.Fatalf("sandbox %d has no private delta layers", sb.ID)
		}
		// Every layer ID is a real 64-hex SHA-256 digest, unique within the sandbox.
		seen := map[string]bool{}
		for _, l := range sb.Layers {
			if len(l.ID) != 64 {
				t.Fatalf("layer id %q is not 64 chars", l.ID)
			}
			if _, err := hex.DecodeString(l.ID); err != nil {
				t.Fatalf("layer id %q is not hex", l.ID)
			}
			if seen[l.ID] {
				t.Fatalf("sandbox %d has duplicate layer %s", sb.ID, l.ID)
			}
			seen[l.ID] = true
		}
	}
}

func TestFanoutDistributionIsConfigurable(t *testing.T) {
	cfg := DefaultConfig(5, 4, 4)
	cfg.PrivateMin, cfg.PrivateMax = 0, 0
	tr := Generate(cfg)
	hist := FanoutHistogram(tr)
	parentsWithChildren := 0
	children := 0
	bins := map[int]bool{}
	for _, sb := range tr.Sandboxes {
		if sb.Parent != 0 {
			children++
		}
	}
	for _, n := range hist {
		parentsWithChildren++
		if n < 1 || n > cfg.Fanout {
			t.Fatalf("fanout %d outside [1,%d]", n, cfg.Fanout)
		}
		bins[n] = true
	}
	if children == 0 || parentsWithChildren == 0 {
		t.Fatal("trace has no children")
	}
	// Over a depth-4 tree with fan-out up to 4 the histogram must not be single-bin.
	if len(bins) < 2 {
		t.Fatalf("fanout distribution collapsed to one bin: %v", bins)
	}
}

func TestGoldenTraceRoundTrip(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "golden", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden traces found: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // testdata path
		if err != nil {
			t.Fatal(err)
		}
		tr, err := Parse(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%s: parse: %v", f, err)
		}
		enc, err := Encode(tr)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(raw, enc) {
			t.Fatalf("%s: round-trip encoding differs", f)
		}
	}
}

func TestParseRejectsInvalidTraces(t *testing.T) {
	valid := Generate(DefaultConfig(1, 2, 1))
	good, err := Encode(valid)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		data string
	}{
		{"unknown field", strings.Replace(string(good), `"version":1`, `"version":1,"extra":true`, 1)},
		{"bad version", strings.Replace(string(good), `"version":1`, `"version":2`, 1)},
		{"trailing data", string(good) + "{}"},
		{"empty", ``},
		{"duplicate id", `{"version":1,"id":"t","seed":1,"fanout":1,"depth":0,"sandboxes":[{"id":1,"parent":0,"layers":[],"demand":{"milli_cpu":1,"mem_bytes":1},"created_ns":0},{"id":1,"parent":0,"layers":[],"demand":{"milli_cpu":1,"mem_bytes":1},"created_ns":0}]}`},
		{"missing parent", `{"version":1,"id":"t","seed":1,"fanout":1,"depth":1,"sandboxes":[{"id":1,"parent":0,"layers":[],"demand":{"milli_cpu":1,"mem_bytes":1},"created_ns":0},{"id":2,"parent":9,"layers":[],"demand":{"milli_cpu":1,"mem_bytes":1},"created_ns":1}]}`},
		{"bad digest", `{"version":1,"id":"t","seed":1,"fanout":1,"depth":0,"sandboxes":[{"id":1,"parent":0,"layers":[{"id":"zz","bytes":1}],"demand":{"milli_cpu":1,"mem_bytes":1},"created_ns":0}]}`},
		{"zero bytes", `{"version":1,"id":"t","seed":1,"fanout":1,"depth":0,"sandboxes":[{"id":1,"parent":0,"layers":[{"id":"` + strings.Repeat("a", 64) + `","bytes":0}],"demand":{"milli_cpu":1,"mem_bytes":1},"created_ns":0}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(strings.NewReader(tc.data)); err == nil {
				t.Fatalf("expected parse error for %s", tc.name)
			}
		})
	}
	if _, err := Parse(bytes.NewReader(good)); err != nil {
		t.Fatalf("valid trace rejected: %v", err)
	}
}

func FuzzParseTrace(f *testing.F) {
	for _, name := range []string{"trace-small.json", "trace-wide.json"} {
		raw, err := os.ReadFile(filepath.Join("testdata", "golden", name))
		if err == nil {
			f.Add(raw)
		}
	}
	f.Add([]byte(`{"version":1}`))
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		tr, err := Parse(bytes.NewReader(data))
		if err != nil {
			return
		}
		// Anything the parser accepts must also validate and re-encode.
		if err := Validate(tr); err != nil {
			t.Fatalf("accepted trace fails validation: %v", err)
		}
		if _, err := Encode(tr); err != nil {
			t.Fatalf("accepted trace fails encoding: %v", err)
		}
	})
}
