//go:build unix

package executor

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"syscall"
)

const execHelperArg = "--cambium-exec-helper"

type execHelperSpec struct {
	Argv      []string `json:"argv"`
	NoFile    uint64   `json:"nofile"`
	FileBytes int64    `json:"file_bytes"`
}

// init makes the current binary act as the rlimit helper when the executor
// re-execs it before the target command. The helper applies RLIMITs to itself
// and execs the real argv, so no shell is involved and limits are in force
// before the target program starts.
func init() {
	if len(os.Args) >= 3 && os.Args[1] == execHelperArg {
		runExecHelper(os.Args[2])
	}
}

func runExecHelper(specJSON string) {
	var spec execHelperSpec
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil || len(spec.Argv) == 0 {
		os.Exit(125)
	}
	if err := applySelfRLimits(spec); err != nil {
		os.Exit(127)
	}
	if err := syscall.Exec(spec.Argv[0], spec.Argv, os.Environ()); err != nil { //nolint:gosec // target argv is the helper spec passed by the executor itself; no shell
		os.Exit(126)
	}
}

func applySelfRLimits(spec execHelperSpec) error {
	if err := setLimit(syscall.RLIMIT_CORE, 0); err != nil {
		return err
	}
	if spec.NoFile > 0 {
		if err := setLimit(syscall.RLIMIT_NOFILE, spec.NoFile); err != nil {
			return err
		}
	}
	if spec.FileBytes > 0 {
		if err := setLimit(syscall.RLIMIT_FSIZE, uint64(spec.FileBytes)); err != nil {
			return err
		}
	}
	return nil
}

func setLimit(resource int, value uint64) error {
	var current syscall.Rlimit
	if err := syscall.Getrlimit(resource, &current); err != nil {
		return err
	}
	lim := syscall.Rlimit{Cur: value, Max: value}
	if lim.Cur > current.Max {
		lim.Cur = current.Max
	}
	if lim.Max > current.Max {
		lim.Max = current.Max
	}
	return syscall.Setrlimit(resource, &lim)
}

func buildCommand(ctx context.Context, cfg Config, argv []string) (*exec.Cmd, error) {
	target, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	spec := execHelperSpec{
		Argv:      append([]string{target}, argv[1:]...),
		NoFile:    cfg.MaxOpenFiles,
		FileBytes: cfg.MaxFileBytes,
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, self, execHelperArg, string(raw)), nil //nolint:gosec // self is this binary; the target argv travels JSON-encoded and is exec'd without a shell
}

// rlimitsEnforced reports whether RLIMITs are applied to commands.
func rlimitsEnforced() bool { return true }
