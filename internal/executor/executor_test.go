package executor

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	googoleak "go.uber.org/goleak"

	"github.com/elcoosp/cambium/internal/clock"
)

func TestMain(m *testing.M) {
	googoleak.VerifyTestMain(m)
}

const helperSource = `package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "print":
		fmt.Println("cambium-ok")
		fmt.Println("token=" + os.Getenv("CAMBIUM_TEST_TOKEN"))
		fmt.Println("secret=" + os.Getenv("CAMBIUM_SECRET"))
		fmt.Println("args=" + strings.Join(os.Args[2:], "|"))
	case "cwd":
		wd, _ := os.Getwd()
		fmt.Println(wd)
	case "exit":
		os.Exit(3)
	case "sleep":
		self, err := os.Executable()
		if err != nil {
			os.Exit(4)
		}
		child := exec.Command(self, "wait")
		if err := child.Start(); err != nil {
			os.Exit(4)
		}
		_ = os.WriteFile(os.Args[2], []byte(strconv.Itoa(child.Process.Pid)), 0o600)
		time.Sleep(30 * time.Second)
	case "wait":
		time.Sleep(30 * time.Second)
	}
}
`

func buildHelper(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte(helperSource), 0o600); err != nil {
		t.Fatalf("write helper: %v", err)
	}
	bin := filepath.Join(dir, "helper")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, src)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build helper: %v\n%s", err, out)
	}
	return bin
}

func newTestExecutor(t *testing.T, cfg Config) *Executor {
	t.Helper()
	if cfg.CacheDir == "" {
		cfg.CacheDir = t.TempDir()
	}
	e, err := NewExecutor(cfg)
	if err != nil {
		t.Fatalf("NewExecutor: %v", err)
	}
	return e
}

func TestRunRealCompiledCommandWithEnvWhitelist(t *testing.T) {
	t.Setenv("CAMBIUM_TEST_TOKEN", "tok-123")
	t.Setenv("CAMBIUM_SECRET", "do-not-leak")
	bin := buildHelper(t)
	e := newTestExecutor(t, Config{ID: 1, EnvWhitelist: []string{"CAMBIUM_TEST_TOKEN"}})

	res, err := e.Run(context.Background(), 42, []string{bin, "print", "one", "two"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	out := string(res.Stdout)
	if !strings.Contains(out, "cambium-ok") {
		t.Fatalf("stdout missing marker: %q", out)
	}
	if !strings.Contains(out, "token=tok-123") {
		t.Fatalf("stdout missing whitelisted token: %q", out)
	}
	if !strings.Contains(out, "secret=\n") {
		t.Fatalf("non-whitelisted variable leaked: %q", out)
	}
	if !strings.Contains(out, "args=one|two") {
		t.Fatalf("argv not passed verbatim: %q", out)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", res.ExitCode)
	}

	// The per-host cache dir contains a work dir for the sandbox.
	info, err := os.Stat(e.SandboxDir(42))
	if err != nil || !info.IsDir() {
		t.Fatalf("sandbox work dir missing: %v", err)
	}
}

func TestRunNeverUsesShellInterpolation(t *testing.T) {
	e := newTestExecutor(t, Config{ID: 1})
	bin := buildHelper(t)
	res, err := e.Run(context.Background(), 1, []string{bin, "print", "$(id)", "a;b"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := string(res.Stdout); !strings.Contains(got, "args=$(id)|a;b") {
		t.Fatalf("stdout = %q, want literal argv", got)
	}
}

func TestRunNonZeroExit(t *testing.T) {
	bin := buildHelper(t)
	e := newTestExecutor(t, Config{ID: 1})
	res, err := e.Run(context.Background(), 1, []string{bin, "exit"})
	if !errors.Is(err, ErrNonZeroExit) {
		t.Fatalf("err = %v, want ErrNonZeroExit", err)
	}
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 3 {
		t.Fatalf("exit error = %#v, want code 3", err)
	}
	if res.ExitCode != 3 {
		t.Fatalf("Result.ExitCode = %d, want 3", res.ExitCode)
	}
}

func TestRunRejectsEmptyCommand(t *testing.T) {
	e := newTestExecutor(t, Config{ID: 1})
	if _, err := e.Run(context.Background(), 1, nil); !errors.Is(err, ErrEmptyCommand) {
		t.Fatalf("err = %v, want ErrEmptyCommand", err)
	}
}

func TestRunCancellationKillsProcessGroup(t *testing.T) {
	if !processSignalsSupported() {
		t.Skip("process-group signals are POSIX-only")
	}
	bin := buildHelper(t)
	e := newTestExecutor(t, Config{ID: 1})
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := e.Run(ctx, 9, []string{bin, "sleep", pidFile})
		done <- err
	}()

	var childPID int
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(pidFile)
		if err == nil && len(raw) > 0 {
			childPID, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
			if childPID > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatal("helper did not report a child pid")
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}

	// Both the helper and its child sleep must be gone (process-group kill).
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(childPID) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("child process %d survived process-group kill", childPID)
}

func TestNewExecutorValidatesConfig(t *testing.T) {
	if _, err := NewExecutor(Config{}); err == nil {
		t.Fatal("NewExecutor with empty cache dir succeeded")
	}
	if _, err := NewExecutor(Config{CacheDir: t.TempDir(), EnvWhitelist: []string{"BAD=NAME"}}); err == nil {
		t.Fatal("NewExecutor accepted invalid env name")
	}
	if _, err := NewExecutor(Config{CacheDir: t.TempDir(), CgroupMemLimitBytes: -1}); err == nil {
		t.Fatal("NewExecutor accepted negative memory limit")
	}
}

func TestRunTruncatesLargeOutput(t *testing.T) {
	bin := buildHelper(t)
	e := newTestExecutor(t, Config{ID: 1, MaxOutputBytes: 4})
	res, err := e.Run(context.Background(), 1, []string{bin, "print"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Truncated {
		t.Fatal("Truncated = false, want true")
	}
	if len(res.Stdout) != 4 {
		t.Fatalf("len(Stdout) = %d, want 4", len(res.Stdout))
	}
}

func TestRunWithLeaseSelfStopsOnExpiry(t *testing.T) {
	if !processSignalsSupported() {
		t.Skip("process-group signals are POSIX-only")
	}
	bin := buildHelper(t)
	e := newTestExecutor(t, Config{ID: 1})
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	clk := clock.NewFake(time.Unix(1000, 0))

	done := make(chan error, 1)
	go func() {
		_, err := e.RunWithLease(context.Background(), 5, []string{bin, "sleep", pidFile}, 10*time.Second, clk)
		done <- err
	}()

	var childPID int
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(pidFile)
		if err == nil && len(raw) > 0 {
			childPID, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
			if childPID > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatal("helper did not report a child pid")
	}
	for clk.PendingTimers() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if clk.PendingTimers() == 0 {
		t.Fatal("lease watcher did not register a timer")
	}
	clk.Advance(11 * time.Second)

	select {
	case err := <-done:
		if !errors.Is(err, ErrLeaseExpired) {
			t.Fatalf("RunWithLease error = %v, want ErrLeaseExpired", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunWithLease did not stop after lease expiry")
	}

	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(childPID) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("child process %d survived lease expiry", childPID)
}

func TestThrottleAndResources(t *testing.T) {
	e := newTestExecutor(t, Config{ID: 7, CgroupCPULimitMilliCPU: 500, CgroupMemLimitBytes: 1 << 20, ThrottleRate: 10})
	if e.ThrottleRate() != 10 {
		t.Fatalf("ThrottleRate = %d, want 10", e.ThrottleRate())
	}
	e.Throttle(42)
	if e.ThrottleRate() != 42 {
		t.Fatalf("ThrottleRate after Throttle = %d, want 42", e.ThrottleRate())
	}
	cpu, mem := e.GetResources()
	if cpu != 500 || mem != 1<<20 {
		t.Fatalf("GetResources = (%d, %d), want (500, %d)", cpu, mem, 1<<20)
	}
}

func TestRunAppliesRLimits(t *testing.T) {
	if !rlimitsEnforced() {
		t.Skip("rlimits unsupported on this platform")
	}
	e := newTestExecutor(t, Config{ID: 1, MaxOpenFiles: 64})
	res, err := e.Run(context.Background(), 1, []string{"/bin/sh", "-c", "ulimit -n; ulimit -c"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(res.Stdout)), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "64" {
		t.Fatalf("ulimit -n output = %q, want 64", string(res.Stdout))
	}
	if strings.TrimSpace(lines[1]) != "0" {
		t.Fatalf("ulimit -c output = %q, want 0", lines[1])
	}
	def := newTestExecutor(t, Config{ID: 1})
	res, err = def.Run(context.Background(), 2, []string{"/bin/sh", "-c", "ulimit -n"})
	if err != nil {
		t.Fatalf("Run default: %v", err)
	}
	if got := strings.TrimSpace(string(res.Stdout)); got != "256" {
		t.Fatalf("default ulimit -n = %q, want 256", got)
	}
}
