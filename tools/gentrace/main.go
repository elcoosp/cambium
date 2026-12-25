// Command gentrace writes deterministic golden trace files.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: gentrace <out-dir>")
		os.Exit(2)
	}
	dir := os.Args[1]
	//nolint:gosec // CLI output directory is chosen by the caller
	if err := os.MkdirAll(dir, 0o750); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	specs := []struct {
		name   string
		seed   int64
		fanout int
		depth  int
	}{
		{"trace-small.json", 1, 2, 2},
		{"trace-wide.json", 7, 4, 3},
	}
	for _, s := range specs {
		t := trace.Generate(trace.DefaultConfig(s.seed, s.fanout, s.depth))
		data, err := trace.Encode(t)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		//nolint:gosec // names come from our own spec table
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(s.name)), data, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
