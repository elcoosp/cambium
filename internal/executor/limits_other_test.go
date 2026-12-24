//go:build !linux

package executor

import (
	"context"
	"strings"
	"testing"
)

func TestLimitsUnsupportedOffLinux(t *testing.T) {
	if LimitsSupported() {
		t.Fatal("LimitsSupported() = true off Linux")
	}
	// Documented fallback: limits are configuration only, commands still run.
	bin := buildHelper(t)
	e := newTestExecutor(t, Config{
		ID:                     1,
		CgroupCPULimitMilliCPU: 250,
		CgroupMemLimitBytes:    64 << 20,
	})
	res, err := e.Run(context.Background(), 1, []string{bin, "cwd"})
	if err != nil {
		t.Fatalf("Run with limits on non-Linux: %v", err)
	}
	if !strings.Contains(string(res.Stdout), e.SandboxDir(1)) {
		t.Fatalf("stdout = %q, want sandbox dir", res.Stdout)
	}
	cpu, mem := e.GetResources()
	if cpu != 250 || mem != 64<<20 {
		t.Fatalf("GetResources = (%d, %d), want configured limits", cpu, mem)
	}
}
