// Package simtoreal runs the same trace/scenario in the deterministic
// simulator and the real workload driver and reports the measured divergence.
package simtoreal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/elcoosp/cambium/internal/sim"
	"github.com/elcoosp/cambium/internal/slowdown"
	"github.com/elcoosp/cambium/internal/workload"
	"github.com/elcoosp/cambium/pkg/cambium/v1/trace"
)

// Config controls one sim-to-real measurement campaign.
type Config struct {
	Branches    []int
	Concurrency int
	Reps        int
	Seed        int64
	GoBinary    string
	Table       slowdown.Table
	Clock       workload.Clock
}

// DefaultConfig is the full report grid.
func DefaultConfig() Config {
	return Config{
		Branches:    []int{4, 8, 16},
		Concurrency: 4,
		Reps:        3,
		Seed:        1,
		Table:       slowdown.FromFactors(map[string]float64{"compile": 2, "test": 2, "git": 2}),
	}
}

// Row is the measured comparison for one branch count.
type Row struct {
	Branches             int     `json:"branches"`
	Concurrency          int     `json:"concurrency"`
	Reps                 int     `json:"reps"`
	IsolatedJobNs        int64   `json:"isolated_job_ns"`
	RealTotalMeanNs      float64 `json:"real_total_mean_ns"`
	RealTotalCIHalfNs    float64 `json:"real_total_ci_half_ns"`
	RealOverheadMeanNs   float64 `json:"real_overhead_mean_ns"`
	RealOverheadCIHalfNs float64 `json:"real_overhead_ci_half_ns"`
	SimTransferNs        int64   `json:"sim_transfer_ns"`
	SimContentionNs      int64   `json:"sim_contention_ns"`
	SimTotalNs           int64   `json:"sim_total_ns"`
	AbsErrorMeanNs       float64 `json:"abs_error_mean_ns"`
	AbsErrorCIHalfNs     float64 `json:"abs_error_ci_half_ns"`
	RelErrorPct          float64 `json:"rel_error_pct"`
	RelErrorCIHalfPct    float64 `json:"rel_error_ci_half_pct"`
	RealForkSumMeanNs    float64 `json:"real_fork_sum_mean_ns"`
}

// Report is the complete measured campaign.
type Report struct {
	Seed            int64          `json:"seed"`
	RepositoryBytes int64          `json:"repository_bytes"`
	LinkBytesPerSec int64          `json:"link_bytes_per_sec"`
	SlowdownNs      int64          `json:"slowdown_ns"`
	Table           slowdown.Table `json:"table"`
	Rows            []Row          `json:"rows"`
}

// BuildTrace builds a trace with one root and n leaf sandboxes, each carrying
// a distinct private layer of repoBytes.
func BuildTrace(seed int64, n int, repoBytes int64) *trace.Trace {
	tr := &trace.Trace{
		Version: trace.Version,
		ID:      fmt.Sprintf("simtoreal-%016x", seed),
		Seed:    seed,
		Fanout:  n,
		Depth:   1,
	}
	root := trace.Sandbox{ID: 1, Demand: trace.Demand{MilliCPU: 100, MemBytes: 1 << 20}}
	tr.Sandboxes = append(tr.Sandboxes, root)
	for i := 0; i < n; i++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("cambium-simtoreal-v1|%d|%d", seed, i)))
		tr.Sandboxes = append(tr.Sandboxes, trace.Sandbox{
			ID:        uint64(i + 2), //nolint:gosec // small loop index
			Parent:    1,
			Layers:    []trace.Layer{{ID: hex.EncodeToString(sum[:]), Bytes: repoBytes}},
			Demand:    trace.Demand{MilliCPU: 100, MemBytes: 1 << 20},
			CreatedNs: int64(i + 1),
		})
	}
	return tr
}

func medianInt64(vals []int64) int64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]int64(nil), vals...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid]
	}
	return (cp[mid-1] + cp[mid]) / 2
}

func meanCI(vals []float64) (mean, half float64) {
	if len(vals) == 0 {
		return 0, 0
	}
	for _, v := range vals {
		mean += v
	}
	mean /= float64(len(vals))
	if len(vals) < 2 {
		return mean, 0
	}
	var variance float64
	for _, v := range vals {
		variance += (v - mean) * (v - mean)
	}
	std := math.Sqrt(variance / float64(len(vals)-1))
	return mean, 1.96 * std / math.Sqrt(float64(len(vals)))
}

// Measure runs the real workload for each branch count and compares it to the
// simulator on the equivalent trace and scenario.
func Measure(ctx context.Context, cfg Config) (Report, error) {
	if len(cfg.Branches) == 0 {
		return Report{}, errors.New("simtoreal: no branch counts configured")
	}
	if cfg.Concurrency < 1 || cfg.Reps < 1 {
		return Report{}, errors.New("simtoreal: concurrency and reps must be >= 1")
	}
	if cfg.Table == nil {
		return Report{}, errors.New("simtoreal: nil slowdown table")
	}
	goBin := cfg.GoBinary
	if goBin == "" {
		goBin = "go"
	}
	workRoot, err := os.MkdirTemp("", "cambium-simtoreal-*")
	if err != nil {
		return Report{}, fmt.Errorf("simtoreal: create work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(workRoot) }()
	fixture, err := workload.CreateFixture(ctx, filepath.Join(workRoot, "fixture"))
	if err != nil {
		return Report{}, err
	}

	isoJobs, err := runReal(ctx, fixture, 1, 1, 3, goBin, cfg.Clock, filepath.Join(workRoot, "isolated"))
	if err != nil {
		return Report{}, err
	}
	isolatedNs := medianJobDuration(isoJobs)
	isolatedForkNs := medianJobFork(isoJobs)
	isolatedTestNs := medianJobTest(isoJobs)
	if isolatedNs <= 0 || isolatedForkNs <= 0 {
		return Report{}, errors.New("simtoreal: isolated measurement returned zero duration")
	}
	linkBps := fixture.RepoBytes * 1_000_000_000 / isolatedForkNs
	if linkBps < 1 {
		linkBps = 1
	}
	testFactor, ok := cfg.Table.Factor("test")
	if !ok || testFactor < 1 {
		testFactor = 1
	}
	contentionNs := int64((testFactor - 1) * float64(isolatedTestNs))
	if contentionNs < 0 {
		contentionNs = 0
	}

	rep := Report{
		Seed:            cfg.Seed,
		RepositoryBytes: fixture.RepoBytes,
		LinkBytesPerSec: linkBps,
		SlowdownNs:      contentionNs,
		Table:           cfg.Table,
		Rows:            make([]Row, 0, len(cfg.Branches)),
	}
	for _, n := range cfg.Branches {
		if n < 1 {
			return Report{}, fmt.Errorf("simtoreal: invalid branch count %d", n)
		}
		repsTotal := make([]float64, 0, cfg.Reps)
		repsOverhead := make([]float64, 0, cfg.Reps)
		repsFork := make([]float64, 0, cfg.Reps)
		for r := 0; r < cfg.Reps; r++ {
			jobs, err := runReal(ctx, fixture, n, cfg.Concurrency, 1, goBin, cfg.Clock, filepath.Join(workRoot, fmt.Sprintf("n%d-r%d", n, r)))
			if err != nil {
				return Report{}, err
			}
			var total, forks int64
			for _, j := range jobs {
				if !j.Passed {
					return Report{}, fmt.Errorf("simtoreal: branch %s failed: %s", j.Branch, j.Error)
				}
				total += j.DurationNs
				forks += j.ForkNs
			}
			repsTotal = append(repsTotal, float64(total))
			repsOverhead = append(repsOverhead, float64(total)-float64(n)*float64(isolatedNs))
			repsFork = append(repsFork, float64(forks))
		}
		tr := BuildTrace(cfg.Seed, n, fixture.RepoBytes)
		if err := trace.Validate(tr); err != nil {
			return Report{}, err
		}
		cacheBytes := fixture.RepoBytes * int64(n+2) //nolint:gosec // small test grid
		sc := sim.NewScenario(tr, cfg.Concurrency, linkBps, cacheBytes, map[string]int64{"compile": contentionNs})
		simRes, err := sim.RunPolicy(sc, "cambium")
		if err != nil {
			return Report{}, err
		}
		totalMean, totalHalf := meanCI(repsTotal)
		overheadMean, overheadHalf := meanCI(repsOverhead)
		forkMean, _ := meanCI(repsFork)
		absErr := float64(simRes.ContentionNs) - overheadMean
		relPct := 0.0
		relHalf := 0.0
		if overheadMean != 0 {
			relPct = absErr / math.Abs(overheadMean) * 100
			relHalf = overheadHalf / math.Abs(overheadMean) * 100
		}
		rep.Rows = append(rep.Rows, Row{
			Branches:             n,
			Concurrency:          min(cfg.Concurrency, n),
			Reps:                 cfg.Reps,
			IsolatedJobNs:        isolatedNs,
			RealTotalMeanNs:      totalMean,
			RealTotalCIHalfNs:    totalHalf,
			RealOverheadMeanNs:   overheadMean,
			RealOverheadCIHalfNs: overheadHalf,
			SimTransferNs:        simRes.TransferNs,
			SimContentionNs:      simRes.ContentionNs,
			SimTotalNs:           simRes.TotalNs,
			AbsErrorMeanNs:       absErr,
			AbsErrorCIHalfNs:     overheadHalf,
			RelErrorPct:          relPct,
			RelErrorCIHalfPct:    relHalf,
			RealForkSumMeanNs:    forkMean,
		})
	}
	return rep, nil
}

func runReal(ctx context.Context, fixture workload.Fixture, n, concurrency, reps int, goBin string, clk workload.Clock, workDir string) ([]workload.Job, error) {
	var all []workload.Job
	for i := 0; i < reps; i++ {
		d := workload.Driver{
			RepoPath:    fixture.Dir,
			Patches:     workload.MakePatches(n),
			Concurrency: concurrency,
			WorkDir:     filepath.Join(workDir, fmt.Sprintf("rep-%d", i)),
			GoBinary:    goBin,
			Clock:       clk,
		}
		jobs, err := d.Run(ctx, nil)
		if err != nil {
			return nil, err
		}
		all = append(all, jobs...)
	}
	return all, nil
}

func medianJobDuration(jobs []workload.Job) int64 {
	vals := make([]int64, len(jobs))
	for i, j := range jobs {
		vals[i] = j.DurationNs
	}
	return medianInt64(vals)
}

func medianJobFork(jobs []workload.Job) int64 {
	vals := make([]int64, len(jobs))
	for i, j := range jobs {
		vals[i] = j.ForkNs
	}
	return medianInt64(vals)
}

func medianJobTest(jobs []workload.Job) int64 {
	vals := make([]int64, len(jobs))
	for i, j := range jobs {
		vals[i] = j.TestNs
	}
	return medianInt64(vals)
}

// Metadata describes the run for the generated report.
type Metadata struct {
	Commit    string `json:"commit"`
	GoVersion string `json:"go"`
	Hardware  string `json:"hardware"`
	Cmd       string `json:"cmd"`
	RawPath   string `json:"raw_path"`
}

// RenderMarkdown produces the generated docs/sim-to-real.md. Numbers are
// formatted from the measured report; divergence is stated explicitly.
func RenderMarkdown(rep Report, meta Metadata) string {
	var b strings.Builder
	b.WriteString("# Sim-to-real error report\n\n")
	b.WriteString("Generated by `go run ./tools/simtoreal`; do not edit by hand.\n\n")
	fmt.Fprintf(&b, "- Commit: `%s`\n- Go: `%s`\n- Hardware: %s\n- Command: `%s`\n- Raw output: `%s`\n", meta.Commit, meta.GoVersion, meta.Hardware, meta.Cmd, meta.RawPath)
	fmt.Fprintf(&b, "- Seed: %d, concurrent worker slots: see table, reps per row: see table\n", rep.Seed)
	fmt.Fprintf(&b, "- Repository fixture bytes: %d, measured link: %d bytes/s, contention model: %d ns per co-resident sibling\n\n", rep.RepositoryBytes, rep.LinkBytesPerSec, rep.SlowdownNs)
	b.WriteString("## Method\n\n")
	b.WriteString("1. A real tiny Go git repository fixture is cloned per branch, patched and tested with `go test` by the workload driver (`internal/workload`), once isolated and then for each branch count at the configured worker concurrency, repeated per row.\n")
	b.WriteString("2. The same number of branch jobs is encoded as a Cambium trace (one distinct layer per branch sized to the fixture repository) and run through the deterministic simulator with one host per worker slot, the measured isolated clone throughput as link speed, and a contention cost derived from the measured test slowdown factor (`bench/slowdown.json`).\n")
	b.WriteString("3. Compared metric: **contention overhead** = real sum of branch durations minus N times the isolated branch duration, against the simulator's `contention_ns`. The real fork sum is shown too because the simulator's transfer term is calibrated to isolated clone time and does not include fork slowdown under load.\n")
	b.WriteString("4. Error bars are 95% normal confidence intervals over real repetitions; the simulator is deterministic, so all variance comes from the real side. Absolute error is simulator minus real; relative error divides by the real mean overhead.\n\n")
	b.WriteString("## Results\n\n")
	b.WriteString("| N | Slots | Reps | Isolated job ms | Real total ms (95% CI) | Real overhead ms (95% CI) | Sim contention ms | Abs error ms (±95% CI) | Rel error % (±95% CI) | Sim transfer ms | Real fork sum ms |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range rep.Rows {
		fmt.Fprintf(&b, "| %d | %d | %d | %.1f | %.1f ± %.1f | %.1f ± %.1f | %.1f | %.1f ± %.1f | %.1f ± %.1f | %.1f | %.1f |\n",
			r.Branches, r.Concurrency, r.Reps, ms(r.IsolatedJobNs),
			msF(r.RealTotalMeanNs), msF(r.RealTotalCIHalfNs),
			msF(r.RealOverheadMeanNs), msF(r.RealOverheadCIHalfNs),
			ms(r.SimContentionNs), msF(r.AbsErrorMeanNs), msF(r.AbsErrorCIHalfNs),
			r.RelErrorPct, r.RelErrorCIHalfPct, ms(r.SimTransferNs), msF(r.RealForkSumMeanNs))
	}
	b.WriteString("\n## Divergence and limits\n\n")
	b.WriteString("- The simulator models contention as a linear per-co-resident cost and sums it across the batch; the real machine shares CPU, Go build cache, disk and scheduler across the finite worker slots, so real overhead is not linear in co-resident count.\n")
	b.WriteString("- The simulator's transfer cost is calibrated to an isolated clone; `git clone` under concurrency is slower, which appears in the real fork sum and inflates real overhead relative to the contention-only model.\n")
	b.WriteString("- The Go build cache is warmed and shared across branches; a cold cache or larger repository would change both sides differently.\n")
	b.WriteString("- Real error bars capture run-to-run noise over the stated repetitions only; they do not include calibration uncertainty or machine-to-machine variance. A row whose interval crosses zero relative error is consistent with the model on this fixture.\n")
	return b.String()
}

func ms(ns int64) float64    { return float64(ns) / 1e6 }
func msF(ns float64) float64 { return ns / 1e6 }
