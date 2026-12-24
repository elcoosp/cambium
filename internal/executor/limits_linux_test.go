//go:build linux

package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLimitsSupportedOnLinux(t *testing.T) {
	if !LimitsSupported() {
		t.Fatal("LimitsSupported() = false on Linux")
	}
}

func TestApplyLimitsWritesCgroupV2Files(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cgroup.controllers"), []byte("cpu memory pids\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cgroup.subtree_control"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{ID: 3, CgroupRoot: root, CgroupCPULimitMilliCPU: 500, CgroupMemLimitBytes: 1 << 20}
	release, err := applyLimits(cfg, 1234)
	if err != nil {
		t.Fatalf("applyLimits: %v", err)
	}
	ctl, err := os.ReadFile(filepath.Join(root, "cgroup.subtree_control"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ctl), "+cpu") || !strings.Contains(string(ctl), "+memory") {
		t.Fatalf("subtree_control = %q, want +cpu +memory", ctl)
	}
	dir := filepath.Join(root, "cambium", "exec-3", "1234")
	cpu, err := os.ReadFile(filepath.Join(dir, "cpu.max"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(cpu)); got != "50000 100000" {
		t.Fatalf("cpu.max = %q, want 50000 100000", got)
	}
	mem, err := os.ReadFile(filepath.Join(dir, "memory.max"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(mem)); got != "1048576" {
		t.Fatalf("memory.max = %q, want 1048576", got)
	}
	procs, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(procs)); got != "1234" {
		t.Fatalf("cgroup.procs = %q, want 1234", got)
	}
	release()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("cgroup dir still exists after release: %v", err)
	}
}

func TestRunAppliesLimitsOnLinux(t *testing.T) {
	bin := buildHelper(t)
	root := t.TempDir()
	e := newTestExecutor(t, Config{
		ID:                     1,
		CgroupRoot:             root,
		CgroupCPULimitMilliCPU: 250,
		CgroupMemLimitBytes:    64 << 20,
	})
	res, err := e.Run(context.Background(), 1, []string{bin, "cwd"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(string(res.Stdout), e.SandboxDir(1)) {
		t.Fatalf("stdout = %q, want sandbox dir %q", res.Stdout, e.SandboxDir(1))
	}
}
