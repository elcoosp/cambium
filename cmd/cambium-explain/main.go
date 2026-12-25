// Command cambium-explain prints the placement decision trace for one sandbox,
// either from a trace v1 JSON file or from a generated scenario.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/elcoosp/cambium/internal/sim"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

type options struct {
	tracePath string
	seed      int64
	fanout    int
	depth     int
	sandbox   int64
	hosts     int
	link      int64
	cache     int64
	slowdown  int64
	asJSON    bool
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	var o options
	fs := flag.NewFlagSet("cambium-explain", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.tracePath, "trace", "", "path to a trace v1 JSON file; when empty a trace is generated from -seed/-fanout/-depth")
	fs.Int64Var(&o.seed, "seed", 1, "seed for the generated trace")
	fs.IntVar(&o.fanout, "fanout", 2, "fan-out for the generated trace")
	fs.IntVar(&o.depth, "depth", 1, "depth for the generated trace")
	fs.Int64Var(&o.sandbox, "sandbox", -1, "sandbox ID to explain (default: first sandbox in the trace)")
	fs.IntVar(&o.hosts, "hosts", 4, "number of hosts in the homogeneous cluster")
	fs.Int64Var(&o.link, "link", 10_000_000, "link speed in bytes per second")
	fs.Int64Var(&o.cache, "cache", 1<<20, "layer cache capacity per host in bytes")
	fs.Int64Var(&o.slowdown, "slowdown", 1_000_000, "compile slowdown in ns per co-resident sandbox")
	fs.BoolVar(&o.asJSON, "json", false, "emit the decision as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	tr, err := loadTrace(o)
	if err != nil {
		return err
	}
	sc := sim.NewScenario(tr, o.hosts, o.link, o.cache, map[string]int64{placement.StageCompile: o.slowdown})
	view, batch, err := sim.BuildView(sc)
	if err != nil {
		return err
	}
	var sandboxID model.SandboxID
	if o.sandbox < 0 {
		sandboxID = model.SandboxID(tr.Sandboxes[0].ID)
	} else {
		sandboxID = model.SandboxID(o.sandbox) //nolint:gosec // checked non-negative above
	}
	placer := placement.NewPlacer(o.link, map[string]int64{placement.StageCompile: o.slowdown})
	decision, err := placer.Explain(view, batch, sandboxID)
	if err != nil {
		return err
	}
	if o.asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(decision)
	}
	_, err = io.WriteString(stdout, decision.String())
	return err
}

func loadTrace(o options) (*trace.Trace, error) {
	if o.tracePath == "" {
		return trace.Generate(trace.DefaultConfig(o.seed, o.fanout, o.depth)), nil
	}
	f, err := os.Open(o.tracePath) //nolint:gosec // path is provided by the CLI user
	if err != nil {
		return nil, fmt.Errorf("cambium-explain: open trace: %w", err)
	}
	defer func() { _ = f.Close() }()
	tr, err := trace.Parse(f)
	if err != nil {
		return nil, fmt.Errorf("cambium-explain: %w", err)
	}
	return tr, nil
}
