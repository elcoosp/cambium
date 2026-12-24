//go:build !unix

package executor

import (
	"context"
	"os/exec"
)

func buildCommand(ctx context.Context, _ Config, argv []string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, argv[0], argv[1:]...), nil //nolint:gosec // argv is passed directly without a shell
}

func rlimitsEnforced() bool { return false }
