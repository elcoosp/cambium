// Command sweep runs the parameter sweep and writes raw rows and a summary.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elcoosp/cambium/internal/eval"
)

func main() {
	seeds := flag.Int("seeds", 30, "number of seeds")
	rawPath := flag.String("raw", "bench/raw/sweep.ndjson", "raw NDJSON output path")
	summaryPath := flag.String("summary", "bench/sweep-summary.json", "summary JSON output path")
	flag.Parse()

	cfg := eval.DefaultConfig()
	cfg.Seeds = *seeds
	rows := eval.Run(cfg)
	if err := os.MkdirAll(filepath.Dir(*rawPath), 0o750); err != nil { //nolint:gosec // repo path
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := eval.WriteRaw(*rawPath, rows); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	summary := eval.Summarize(rows)
	if err := os.MkdirAll(filepath.Dir(*summaryPath), 0o750); err != nil { //nolint:gosec // repo path
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := eval.WriteSummary(*summaryPath, summary); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	losing := 0
	for _, s := range summary {
		if s.LosesTo != "" {
			losing++
		}
	}
	fmt.Printf("wrote %d raw rows, %d summary rows, %d losing configs\n", len(rows), len(summary), losing)
}
