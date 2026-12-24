// Package workload forks a real Go repository, applies patches and runs
// go test per branch with bounded concurrency, journaling each result.
package workload

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

// DefaultConcurrency bounds parallel branches when unset.
const DefaultConcurrency = 4

// maxOutputBytes caps the captured test output kept per branch.
const maxOutputBytes = 2048

// Clock reports wall time; tests inject a deterministic clock.
type Clock interface {
	Now() time.Time
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// Driver runs patches on isolated clone branches of one repository.
type Driver struct {
	RepoPath    string
	Patches     []Patch
	Concurrency int
	WorkDir     string
	GoBinary    string
	Clock       Clock
}

// Job is the journaled outcome of one branch.
type Job struct {
	Index      int    `json:"index"`
	Branch     string `json:"branch"`
	PatchID    string `json:"patch_id"`
	Passed     bool   `json:"passed"`
	ExitCode   int    `json:"exit_code"`
	ForkNs     int64  `json:"fork_ns"`
	PatchNs    int64  `json:"patch_ns"`
	TestNs     int64  `json:"test_ns"`
	DurationNs int64  `json:"duration_ns"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
}

func (d *Driver) goBinary() string {
	if d.GoBinary != "" {
		return d.GoBinary
	}
	return "go"
}

func (d *Driver) clock() Clock {
	if d.Clock != nil {
		return d.Clock
	}
	return realClock{}
}

func gitBinary() string { return "git" }

// Run executes every patch on its own clone, runs go test with bounded
// concurrency and writes one NDJSON line per finished branch to journal.
// Per-branch failures are recorded on the Job; cancellation returns ctx's
// error wrapped with %w.
func (d *Driver) Run(ctx context.Context, journal io.Writer) ([]Job, error) {
	if d.RepoPath == "" {
		return nil, errors.New("workload: empty repo path")
	}
	if _, err := os.Stat(d.RepoPath); err != nil {
		return nil, fmt.Errorf("workload: stat repo: %w", err)
	}
	if len(d.Patches) == 0 {
		return nil, errors.New("workload: no patches")
	}
	if d.WorkDir == "" {
		dir, err := os.MkdirTemp("", "cambium-workload-*")
		if err != nil {
			return nil, fmt.Errorf("workload: create work dir: %w", err)
		}
		d.WorkDir = dir
	}
	if err := os.MkdirAll(d.WorkDir, 0o750); err != nil {
		return nil, fmt.Errorf("workload: create work dir: %w", err)
	}
	concurrency := d.Concurrency
	if concurrency < 1 {
		concurrency = DefaultConcurrency
	}

	jobs := make([]Job, len(d.Patches))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)
	var mu sync.Mutex
	writeJournal := func(j Job) {
		if journal == nil {
			return
		}
		line, err := json.Marshal(j)
		if err != nil {
			return
		}
		line = append(line, '\n')
		mu.Lock()
		defer mu.Unlock()
		_, _ = journal.Write(line)
	}

	for i, patch := range d.Patches {
		g.Go(func() error {
			job := d.runBranch(gctx, i, patch)
			if job.Error != "" && gctx.Err() != nil {
				return gctx.Err()
			}
			jobs[i] = job
			writeJournal(job)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return jobs, fmt.Errorf("workload: run: %w", err)
	}
	return jobs, nil
}

func (d *Driver) runBranch(ctx context.Context, index int, patch Patch) Job {
	clk := d.clock()
	start := clk.Now()
	job := Job{Index: index, Branch: fmt.Sprintf("branch-%03d", index), PatchID: patch.ID, ExitCode: -1}
	dest := filepath.Join(d.WorkDir, job.Branch)
	if err := os.RemoveAll(dest); err != nil {
		job.Error = fmt.Sprintf("remove stale branch: %v", err)
		job.DurationNs = int64(clk.Now().Sub(start))
		return job
	}
	forkStart := clk.Now()
	if out, err := runCmd(ctx, "", gitBinary(), "clone", "--quiet", "--no-hardlinks", d.RepoPath, dest); err != nil {
		job.Error = fmt.Sprintf("git clone: %v: %s", err, summarize(out))
		job.DurationNs = int64(clk.Now().Sub(start))
		return job
	}
	job.ForkNs = int64(clk.Now().Sub(forkStart))

	patchStart := clk.Now()
	if patch.Diff != "" {
		cmd := exec.CommandContext(ctx, gitBinary(), "apply", "--whitespace=nowarn", "-") //nolint:gosec // patch diff is piped through stdin to a temp clone
		cmd.Dir = dest
		cmd.Stdin = strings.NewReader(patch.Diff)
		if out, err := cmd.CombinedOutput(); err != nil {
			job.Error = fmt.Sprintf("git apply: %v: %s", err, summarize(out))
			job.PatchNs = int64(clk.Now().Sub(patchStart))
			job.DurationNs = int64(clk.Now().Sub(start))
			return job
		}
	}
	job.PatchNs = int64(clk.Now().Sub(patchStart))

	testStart := clk.Now()
	out, err := runCmd(ctx, dest, d.goBinary(), "test", "-count=1", "./...")
	job.TestNs = int64(clk.Now().Sub(testStart))
	job.DurationNs = int64(clk.Now().Sub(start))
	job.Output = summarize(out)
	if ctx.Err() != nil {
		job.Error = ctx.Err().Error()
		return job
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			job.ExitCode = exitErr.ExitCode()
			job.Error = fmt.Sprintf("go test failed: %v", err)
		} else {
			job.Error = fmt.Sprintf("go test: %v", err)
		}
		return job
	}
	job.ExitCode = 0
	job.Passed = true
	return job
}

func runCmd(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // callers pass fixed binaries (git, go) and args
	cmd.Dir = dir
	return cmd.CombinedOutput()
}

func summarize(out []byte) string {
	s := strings.TrimSpace(string(out))
	if len(s) > maxOutputBytes {
		s = s[len(s)-maxOutputBytes:]
	}
	return s
}
