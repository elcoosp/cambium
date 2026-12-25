// Command cambium-sim runs every placement policy on one trace and emits
// NDJSON results, one object per policy.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/elcoosp/cambium/internal/sim"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

func main() {
	seeds := flag.Int("seeds", 1, "number of seeds to run starting at 1")
	fanout := flag.Int("fanout", 4, "maximum fan-out per fork")
	depth := flag.Int("depth", 2, "fork depth")
	hosts := flag.Int("hosts", 4, "number of hosts")
	link := flag.Int64("link", 100_000_000, "link speed in bytes per second")
	cache := flag.Int64("cache", 64<<20, "host layer cache capacity in bytes")
	slowdown := flag.Int64("slowdown-ns", 1_000_000, "contention cost in ns per co-resident sandbox")
	flag.Parse()

	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	failed := false
	for seed := int64(1); seed <= int64(*seeds); seed++ {
		tr := trace.Generate(trace.DefaultConfig(seed, *fanout, *depth))
		if err := trace.Validate(tr); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		sc := sim.NewScenario(tr, *hosts, *link, *cache, map[string]int64{placement.StageCompile: *slowdown})
		results, err := sim.RunAll(sc)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, r := range results {
			if err := enc.Encode(r); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	if failed {
		os.Exit(1)
	}
}
