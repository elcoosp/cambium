//go:build linux

package executor

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// LimitsSupported reports whether the platform can enforce resource limits.
// On Linux, configured CPU and memory limits are applied with cgroup v2.
func LimitsSupported() bool { return true }

// applyLimits places pid in a fresh cgroup v2 group with the configured CPU
// and memory caps. The returned function removes the group when the command
// has finished.
func applyLimits(cfg Config, pid int) (func(), error) {
	if cfg.CgroupCPULimitMilliCPU <= 0 && cfg.CgroupMemLimitBytes <= 0 {
		return func() {}, nil
	}
	root := cfg.CgroupRoot
	if root == "" {
		root = "/sys/fs/cgroup"
	}
	if err := ensureControllers(root); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "cambium", "exec-"+strconv.FormatUint(uint64(cfg.ID), 10), strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create cgroup: %w", err)
	}
	cleanup := func() { removeCgroupDir(dir) }

	if cfg.CgroupCPULimitMilliCPU > 0 {
		// cpu.max uses "<quota> <period>" in microseconds; one core is 100000us.
		quota := cfg.CgroupCPULimitMilliCPU * 100
		body := strconv.FormatInt(quota, 10) + " 100000\n"
		if err := os.WriteFile(filepath.Join(dir, "cpu.max"), []byte(body), 0o600); err != nil {
			cleanup()
			return nil, fmt.Errorf("write cpu.max: %w", err)
		}
	}
	if cfg.CgroupMemLimitBytes > 0 {
		body := strconv.FormatInt(cfg.CgroupMemLimitBytes, 10) + "\n"
		if err := os.WriteFile(filepath.Join(dir, "memory.max"), []byte(body), 0o600); err != nil {
			cleanup()
			return nil, fmt.Errorf("write memory.max: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		cleanup()
		return nil, fmt.Errorf("write cgroup.procs: %w", err)
	}
	return cleanup, nil
}

// removeCgroupDir removes a cgroup directory. In cgroupfs the limit files are
// virtual and cannot be unlinked, so removing the directory itself is enough;
// on a regular filesystem (tests) the files must be unlinked first. A busy
// cgroup is retried briefly before giving up.
func removeCgroupDir(dir string) {
	deadline := time.Now().Add(time.Second)
	for {
		for _, name := range []string{"cgroup.procs", "cpu.max", "memory.max"} {
			_ = os.Remove(filepath.Join(dir, name))
		}
		err := os.Remove(dir)
		if err == nil || os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			_ = os.RemoveAll(dir)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = os.Remove(filepath.Dir(dir))
	_ = os.Remove(filepath.Dir(filepath.Dir(dir)))
}

func ensureControllers(root string) error {
	controllers, err := os.ReadFile(filepath.Join(root, "cgroup.controllers")) //nolint:gosec // path is below the configured cgroup root
	if err != nil {
		if os.IsNotExist(err) {
			// Not a cgroup v2 mount (for example a test root); still write the
			// limit files so the code path can be exercised without privileges.
			return nil
		}
		return fmt.Errorf("read cgroup.controllers: %w", err)
	}
	available := strings.Fields(string(controllers))
	controlPath := filepath.Join(root, "cgroup.subtree_control")
	current, err := os.ReadFile(controlPath) //nolint:gosec // path is below the configured cgroup root
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("read cgroup.subtree_control: %w", err)
		}
		current = nil
	}
	enabled := strings.Fields(string(current))
	var add []string
	for _, want := range []string{"cpu", "memory"} {
		if !contains(available, want) || contains(enabled, want) {
			continue
		}
		add = append(add, "+"+want)
	}
	if len(add) == 0 {
		return nil
	}
	if err := os.WriteFile(controlPath, []byte(strings.Join(add, " ")+"\n"), 0o600); err != nil {
		return fmt.Errorf("enable controllers: %w", err)
	}
	return nil
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
