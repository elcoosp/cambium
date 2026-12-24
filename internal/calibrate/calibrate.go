// Package calibrate measures real per-stage slowdown factors on the workload
// driver and produces a versioned slowdown table.
package calibrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/elcoosp/cambium/internal/slowdown"
	"github.com/elcoosp/cambium/internal/workload"
)

// Stage names measured by calibration, in deterministic order.
const (
	StageCompile = "compile"
	StageGit     = "git"
	StageTest    = "test"
)

// Stages is the stable measurement order.
var Stages = []string{StageCompile, StageGit, StageTest}

// Options configures a calibration run.
type Options struct {
	Concurrency  int
	IsolatedRuns int
	LoadedRuns   int
	GoBinary     string
	Clock        workload.Clock
}

// OptionsForMode returns the fixed smoke (CI) or full (ledger) configuration.
func OptionsForMode(mode string) (Options, error) {
	switch mode {
	case "smoke":
		return Options{Concurrency: 2, IsolatedRuns: 1, LoadedRuns: 2}, nil
	case "full":
		return Options{Concurrency: 8, IsolatedRuns: 3, LoadedRuns: 8}, nil
	default:
		return Options{}, fmt.Errorf("calibrate: unknown mode %q (want smoke or full)", mode)
	}
}

// Sample is one measured stage execution.
type Sample struct {
	Stage      string `json:"stage"`
	Mode       string `json:"mode"`
	Iteration  int    `json:"iteration"`
	DurationNs int64  `json:"duration_ns"`
	Passed     bool   `json:"passed"`
	Error      string `json:"error,omitempty"`
}

// StageResult summarizes one stage's isolated versus loaded timings.
type StageResult struct {
	Stage            string  `json:"stage"`
	IsolatedMedianNs int64   `json:"isolated_median_ns"`
	LoadedMedianNs   int64   `json:"loaded_median_ns"`
	Factor           float64 `json:"factor"`
	IsolatedN        int     `json:"isolated_n"`
	LoadedN          int     `json:"loaded_n"`
}

// Result is the measured table plus per-stage summaries and samples.
type Result struct {
	Table   slowdown.Table
	Stages  []StageResult
	Samples []Sample
}

// Measure creates a real Go fixture repo, times git clone, go build and go
// test both isolated and loaded at the configured concurrency, and returns
// fixed-point slowdown factors.
func Measure(ctx context.Context, opts Options) (Result, error) {
	if opts.Concurrency < 1 {
		return Result{}, errors.New("calibrate: concurrency must be >= 1")
	}
	if opts.IsolatedRuns < 1 || opts.LoadedRuns < 1 {
		return Result{}, errors.New("calibrate: need at least one isolated and loaded run")
	}
	goBin := opts.GoBinary
	if goBin == "" {
		goBin = "go"
	}
	clk := opts.Clock
	if clk == nil {
		clk = wallClock{}
	}
	workDir, err := os.MkdirTemp("", "cambium-calibrate-*")
	if err != nil {
		return Result{}, fmt.Errorf("calibrate: create work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	fixture, err := workload.CreateFixture(ctx, filepath.Join(workDir, "fixture"))
	if err != nil {
		return Result{}, err
	}

	res := Result{Table: make(slowdown.Table, len(Stages))}
	factors := make(map[string]float64, len(Stages))
	for _, stage := range Stages {
		// Warm the Go build cache so isolated and loaded samples share it.
		if warm := runSample(ctx, fixture, stage, "warmup", 0, goBin, clk, workDir); !warm.Passed {
			return Result{}, fmt.Errorf("calibrate: %s warmup failed: %s", stage, warm.Error)
		}
		iso, err := runBatch(ctx, fixture, stage, "isolated", opts.IsolatedRuns, 1, goBin, clk, workDir)
		if err != nil {
			return Result{}, err
		}
		loaded, err := runBatch(ctx, fixture, stage, "loaded", opts.LoadedRuns, opts.Concurrency, goBin, clk, workDir)
		if err != nil {
			return Result{}, err
		}
		samples := append(append([]Sample{}, iso...), loaded...)
		res.Samples = append(res.Samples, samples...)
		for _, s := range samples {
			if !s.Passed {
				return Result{}, fmt.Errorf("calibrate: %s sample failed: %s", stage, s.Error)
			}
		}
		isoMed := median(iso)
		loadedMed := median(loaded)
		factor := 1.0
		if isoMed > 0 {
			factor = float64(loadedMed) / float64(isoMed)
		}
		factors[stage] = factor
		res.Stages = append(res.Stages, StageResult{
			Stage:            stage,
			IsolatedMedianNs: isoMed,
			LoadedMedianNs:   loadedMed,
			Factor:           factor,
			IsolatedN:        len(iso),
			LoadedN:          len(loaded),
		})
	}
	res.Table = slowdown.FromFactors(factors)
	return res, nil
}

func runBatch(ctx context.Context, fixture workload.Fixture, stage, mode string, n, concurrency int, goBin string, clk workload.Clock, workDir string) ([]Sample, error) {
	samples := make([]Sample, n)
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)
	for i := 0; i < n; i++ {
		g.Go(func() error {
			s := runSample(gctx, fixture, stage, mode, i, goBin, clk, workDir)
			samples[i] = s
			if s.Error != "" && gctx.Err() == nil {
				return errors.New(s.Error)
			}
			return gctx.Err()
		})
	}
	if err := g.Wait(); err != nil {
		if ctx.Err() != nil {
			return samples, fmt.Errorf("calibrate: %w", ctx.Err())
		}
		return samples, fmt.Errorf("calibrate: %s %s batch: %w", stage, mode, err)
	}
	return samples, nil
}

func runSample(ctx context.Context, fixture workload.Fixture, stage, mode string, iter int, goBin string, clk workload.Clock, workDir string) Sample {
	s := Sample{Stage: stage, Mode: mode, Iteration: iter}
	dest := filepath.Join(workDir, fmt.Sprintf("run-%s-%s-%d", stage, mode, iter))
	defer func() { _ = os.RemoveAll(dest) }()
	clone := exec.CommandContext(ctx, "git", "clone", "--quiet", "--no-hardlinks", fixture.Dir, dest) //nolint:gosec // git binary and arguments are fixed by this package
	if stage == StageGit {
		start := clk.Now()
		out, err := clone.CombinedOutput()
		s.DurationNs = int64(clk.Now().Sub(start))
		if err != nil {
			s.Error = fmt.Sprintf("git clone: %v: %s", err, strings.TrimSpace(string(out)))
			return s
		}
		s.Passed = true
		return s
	}
	if out, err := clone.CombinedOutput(); err != nil {
		s.Error = fmt.Sprintf("git clone: %v: %s", err, strings.TrimSpace(string(out)))
		return s
	}
	args := []string{"build", "./..."}
	if stage == StageTest {
		args = []string{"test", "-count=1", "./..."}
	}
	cmd := exec.CommandContext(ctx, goBin, args...) //nolint:gosec // go binary and stage arguments are fixed by this package
	cmd.Dir = dest
	start := clk.Now()
	out, err := cmd.CombinedOutput()
	s.DurationNs = int64(clk.Now().Sub(start))
	if err != nil {
		s.Error = fmt.Sprintf("%s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		return s
	}
	s.Passed = true
	return s
}

func median(samples []Sample) int64 {
	if len(samples) == 0 {
		return 0
	}
	vals := make([]int64, len(samples))
	for i, s := range samples {
		vals[i] = s.DurationNs
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	mid := len(vals) / 2
	if len(vals)%2 == 1 {
		return vals[mid]
	}
	return (vals[mid-1] + vals[mid]) / 2
}

// WriteRaw writes samples as deterministic NDJSON in measurement order.
func WriteRaw(w io.Writer, samples []Sample) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, s := range samples {
		if err := enc.Encode(s); err != nil {
			return fmt.Errorf("calibrate: write raw sample: %w", err)
		}
	}
	return nil
}

// wallClock is the default wall clock for calibration.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }
