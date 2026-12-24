// Package executor runs sandbox commands with explicit argv, a whitelisted
// environment, a per-host cache/workspace directory, process-group
// cancellation and (on Linux) cgroup v2 CPU/memory limits.
package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/elcoosp/cambium/internal/clock"
)

// Sentinel errors returned by Executor operations.
var (
	// ErrEmptyCommand is returned when Run is given no argv.
	ErrEmptyCommand = errors.New("executor: empty command")
	// ErrNonZeroExit is wrapped by *ExitError when a command exits non-zero.
	ErrNonZeroExit = errors.New("executor: command exited non-zero")
	// ErrLeaseExpired is returned when a sandbox loses its lease while running.
	ErrLeaseExpired = errors.New("executor: lease expired")
)

// ExitError reports a non-zero command exit code.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("executor: command exited with code %d", e.Code)
}

// Unwrap makes errors.Is(err, ErrNonZeroExit) true.
func (e *ExitError) Unwrap() error { return ErrNonZeroExit }

// DefaultMaxOutputBytes bounds captured stdout and stderr per command unless
// Config.MaxOutputBytes overrides it.
const DefaultMaxOutputBytes = 4 << 20

// Default RLIMIT values applied to executed commands.
const (
	// DefaultMaxOpenFiles is the default RLIMIT_NOFILE soft/hard limit.
	DefaultMaxOpenFiles uint64 = 256
	// DefaultMaxFileBytes is the default RLIMIT_FSIZE limit (256 MiB).
	DefaultMaxFileBytes int64 = 256 << 20
)

// Config holds the configuration for an executor.
type Config struct {
	// ID uniquely identifies the executor.
	ID uint32
	// CgroupCPULimitMilliCPU is the CPU limit in milli-CPUs (Linux cgroup v2).
	CgroupCPULimitMilliCPU int64
	// CgroupMemLimitBytes is the memory limit in bytes (Linux cgroup v2).
	CgroupMemLimitBytes int64
	// LinkBytes is the peer transfer link speed in bytes/sec.
	LinkBytes int64
	// ThrottleRate is the I/O throttle rate in bytes/sec.
	ThrottleRate int64
	// CacheDir is the per-host root for caches and sandbox work directories.
	CacheDir string
	// EnvWhitelist lists the only environment variable names passed to commands.
	// An empty whitelist passes an empty environment.
	EnvWhitelist []string
	// CgroupRoot overrides the cgroup v2 mount point on Linux. Defaults to
	// /sys/fs/cgroup. Ignored on non-Linux systems.
	CgroupRoot string
	// MaxOutputBytes bounds captured stdout and stderr. Zero uses
	// DefaultMaxOutputBytes; negative means unlimited.
	MaxOutputBytes int64
	// MaxOpenFiles sets RLIMIT_NOFILE for executed commands. Zero uses
	// DefaultMaxOpenFiles.
	MaxOpenFiles uint64
	// MaxFileBytes sets RLIMIT_FSIZE in bytes for executed commands. Zero
	// uses DefaultMaxFileBytes; negative means unlimited.
	MaxFileBytes int64
}

// Result holds the outcome of a command.
type Result struct {
	ExitCode  int
	Stdout    []byte
	Stderr    []byte
	Truncated bool
}

// Executor runs sandbox commands on one host.
type Executor struct {
	cfg      Config
	cacheDir string
	maxOut   int64
	throttle atomic.Int64
}

// NewExecutor validates cfg, creates the per-host cache directory and returns
// an Executor.
func NewExecutor(cfg Config) (*Executor, error) {
	if strings.TrimSpace(cfg.CacheDir) == "" {
		return nil, errors.New("executor: empty cache dir")
	}
	if cfg.CgroupCPULimitMilliCPU < 0 || cfg.CgroupMemLimitBytes < 0 {
		return nil, errors.New("executor: negative resource limit")
	}
	for _, name := range cfg.EnvWhitelist {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return nil, fmt.Errorf("executor: invalid env name %q", name)
		}
	}
	if err := os.MkdirAll(filepath.Join(cfg.CacheDir, "work"), 0o750); err != nil {
		return nil, fmt.Errorf("executor: create cache dir: %w", err)
	}
	maxOut := cfg.MaxOutputBytes
	switch {
	case maxOut == 0:
		maxOut = DefaultMaxOutputBytes
	case maxOut < 0:
		maxOut = 0
	}
	if cfg.MaxOpenFiles == 0 {
		cfg.MaxOpenFiles = DefaultMaxOpenFiles
	}
	switch {
	case cfg.MaxFileBytes == 0:
		cfg.MaxFileBytes = DefaultMaxFileBytes
	case cfg.MaxFileBytes < 0:
		cfg.MaxFileBytes = 0
	}
	e := &Executor{
		cfg:      cfg,
		cacheDir: cfg.CacheDir,
		maxOut:   maxOut,
	}
	e.throttle.Store(cfg.ThrottleRate)
	return e, nil
}

// CacheDir returns the executor's per-host cache root.
func (e *Executor) CacheDir() string { return e.cacheDir }

// SandboxDir returns the working directory used for a sandbox.
func (e *Executor) SandboxDir(sandboxID uint64) string {
	return filepath.Join(e.cacheDir, "work", strconv.FormatUint(sandboxID, 10))
}

// Run executes argv directly (never through a shell). The command runs with
// the executor's per-sandbox work directory as its cwd, an environment built
// only from EnvWhitelist, and (on Linux) the configured cgroup v2 limits.
// Cancelling ctx kills the whole process group.
func (e *Executor) Run(ctx context.Context, sandboxID uint64, argv []string) (Result, error) {
	var res Result
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if len(argv) == 0 || argv[0] == "" {
		return res, ErrEmptyCommand
	}
	workDir := e.SandboxDir(sandboxID)
	if err := os.MkdirAll(workDir, 0o750); err != nil {
		return res, fmt.Errorf("executor: create sandbox dir: %w", err)
	}

	cmd, err := buildCommand(ctx, e.cfg, argv)
	if err != nil {
		return res, fmt.Errorf("executor: prepare command: %w", err)
	}
	cmd.Dir = workDir
	cmd.Env = e.env()
	configureProcessGroup(cmd)

	stdout := newLimitedBuffer(e.maxOut)
	stderr := newLimitedBuffer(e.maxOut)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return res, fmt.Errorf("executor: start command: %w", err)
	}

	release, err := applyLimits(e.cfg, cmd.Process.Pid)
	if err != nil {
		_ = killProcessGroup(cmd)
		_ = cmd.Wait()
		reapProcessGroup(cmd)
		return res, fmt.Errorf("executor: apply limits: %w", err)
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		// The process group was killed on cancellation; reap any orphaned
		// grandchildren reparented to us so they do not linger as zombies.
		_ = killProcessGroup(cmd)
		reapProcessGroup(cmd)
	}
	if release != nil {
		release()
	}

	res.Stdout = stdout.Bytes()
	res.Stderr = stderr.Bytes()
	res.Truncated = stdout.Truncated() || stderr.Truncated()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return res, fmt.Errorf("executor: command cancelled: %w", ctxErr)
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
			if res.ExitCode != 0 {
				return res, &ExitError{Code: res.ExitCode}
			}
			return res, fmt.Errorf("executor: wait: %w", waitErr)
		}
		return res, fmt.Errorf("executor: wait: %w", waitErr)
	}
	res.ExitCode = 0
	return res, nil
}

// RunWithLease runs argv under a local lease deadline. A partitioned executor
// cannot be told to stop by the controller, so it enforces the deadline it
// was granted: when ttl elapses on the injected clock the command's process
// group is killed and ErrLeaseExpired is returned.
func (e *Executor) RunWithLease(ctx context.Context, sandboxID uint64, argv []string, ttl time.Duration, clk clock.Clock) (Result, error) {
	if clk == nil {
		clk = clock.Real{}
	}
	if ttl <= 0 {
		return Result{}, ErrLeaseExpired
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var expired atomic.Bool
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-clk.After(ttl):
			expired.Store(true)
			cancel()
		case <-runCtx.Done():
		}
	}()

	res, err := e.Run(runCtx, sandboxID, argv)
	cancel()
	<-watcherDone
	if expired.Load() {
		return res, ErrLeaseExpired
	}
	return res, err
}

func (e *Executor) env() []string {
	if len(e.cfg.EnvWhitelist) == 0 {
		return []string{}
	}
	env := make([]string, 0, len(e.cfg.EnvWhitelist))
	for _, name := range e.cfg.EnvWhitelist {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// Throttle sets the I/O throttle rate in bytes/sec.
func (e *Executor) Throttle(rate int64) {
	e.throttle.Store(rate)
}

// ThrottleRate returns the current I/O throttle rate in bytes/sec.
func (e *Executor) ThrottleRate() int64 {
	return e.throttle.Load()
}

// GetResources returns the configured CPU and memory limits. On non-Linux
// systems these are reported configuration only; see LimitsSupported.
func (e *Executor) GetResources() (milliCPU int64, memBytes int64) {
	return e.cfg.CgroupCPULimitMilliCPU, e.cfg.CgroupMemLimitBytes
}

type limitedBuffer struct {
	buf       []byte
	limit     int64
	truncated bool
}

func newLimitedBuffer(limit int64) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		b.buf = append(b.buf, p...)
		return len(p), nil
	}
	remaining := b.limit - int64(len(b.buf))
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if int64(len(p)) > remaining {
		b.buf = append(b.buf, p[:remaining]...)
		b.truncated = true
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte   { return b.buf }
func (b *limitedBuffer) Truncated() bool { return b.truncated }
