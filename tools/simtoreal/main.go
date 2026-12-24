// Command simtoreal measures sim-to-real error between the deterministic
// simulator and the real workload driver and regenerates docs/sim-to-real.md.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/elcoosp/cambium/internal/simtoreal"
	"github.com/elcoosp/cambium/internal/slowdown"
)

func main() {
	tablePath := flag.String("table", "bench/slowdown.json", "measured slowdown table JSON")
	out := flag.String("out", "docs/sim-to-real.md", "markdown report output path")
	raw := flag.String("raw", "", "raw output path (default bench/raw/sim-to-real_<commit>.txt)")
	commit := flag.String("commit", "", "commit recorded in the report (default git HEAD)")
	branches := flag.String("branches", "4,8,16", "comma-separated branch counts")
	concurrency := flag.Int("concurrency", 4, "concurrent worker slots")
	reps := flag.Int("reps", 3, "real repetitions per row")
	seed := flag.Int64("seed", 1, "trace seed")
	flag.Parse()

	ns, err := parseBranches(*branches)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	tf, err := os.Open(*tablePath) //nolint:gosec // path chosen by the caller
	if err != nil {
		fmt.Fprintf(os.Stderr, "simtoreal: open table: %v\n", err)
		os.Exit(1)
	}
	doc, err := slowdown.LoadDocument(tf)
	_ = tf.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	commitShort := *commit
	if commitShort == "" {
		commitShort = gitCommit()
	}
	rawPath := *raw
	if rawPath == "" {
		rawPath = filepath.Join("bench", "raw", fmt.Sprintf("sim-to-real_%s.txt", commitShort))
	}
	cfg := simtoreal.Config{
		Branches:    ns,
		Concurrency: *concurrency,
		Reps:        *reps,
		Seed:        *seed,
		Table:       doc.Table,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	rep, err := simtoreal.Measure(ctx, cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	meta := simtoreal.Metadata{
		Commit:    commitShort,
		GoVersion: runtime.Version(),
		Hardware:  hardware(),
		Cmd:       fmt.Sprintf("go run ./tools/simtoreal -branches %s -concurrency %d -reps %d -seed %d -table %s", *branches, *concurrency, *reps, *seed, *tablePath),
		RawPath:   filepath.ToSlash(rawPath),
	}
	if err := writeRaw(rawPath, meta, rep); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o750); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, []byte(simtoreal.RenderMarkdown(rep, meta)), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("simtoreal commit=%s hardware=%q raw=%s\n", meta.Commit, meta.Hardware, rawPath)
	for _, r := range rep.Rows {
		fmt.Printf("N=%d slots=%d real_overhead_ms=%.1f±%.1f sim_contention_ms=%.1f rel_error_pct=%+.1f±%.1f\n",
			r.Branches, r.Concurrency, r.RealOverheadMeanNs/1e6, r.RealOverheadCIHalfNs/1e6,
			float64(r.SimContentionNs)/1e6, r.RelErrorPct, r.RelErrorCIHalfPct)
	}
	fmt.Printf("wrote %s raw=%s\n", *out, rawPath)
}

func parseBranches(s string) ([]int, error) {
	parts := strings.Split(s, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("simtoreal: invalid branch count %q", p)
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("simtoreal: no branch counts in %q", s)
	}
	return out, nil
}

func gitCommit() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func hardware() string {
	base := runtime.GOOS + "/" + runtime.GOARCH + "/" + strconv.Itoa(runtime.NumCPU()) + "cpu"
	switch runtime.GOOS {
	case "darwin":
		if out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
			if brand := strings.TrimSpace(string(out)); brand != "" {
				return brand + " (" + base + ")"
			}
		}
	case "linux":
		if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(line, "model name") {
					if _, model, ok := strings.Cut(line, ":"); ok {
						return strings.TrimSpace(model) + " (" + base + ")"
					}
				}
			}
		}
	}
	return base
}

func writeRaw(path string, meta simtoreal.Metadata, rep simtoreal.Report) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.Create(path) //nolint:gosec // output path chosen by the caller
	if err != nil {
		return err
	}
	fmt.Fprintf(f, "# commit=%s go=%s hardware=%q cmd=%q\n", meta.Commit, meta.GoVersion, meta.Hardware, meta.Cmd)
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, r := range rep.Rows {
		if err := enc.Encode(r); err != nil {
			_ = f.Close()
			return err
		}
	}
	return f.Close()
}
