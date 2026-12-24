//go:build linux

package workspace

import (
	"errors"
	"fmt"
	"syscall"
)

// forkOverlay mounts an overlayfs at merged with parentDir as the lower layer.
// Missing privileges or kernel support are reported as ErrOverlayUnavailable
// so Fork can fall back to a copy.
func forkOverlay(parentDir, merged, upper, work string) error {
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", parentDir, upper, work)
	err := syscall.Mount("overlay", merged, "overlay", 0, opts)
	if err == nil {
		return nil
	}
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.ENODEV) || errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.ENOSYS) {
		return fmt.Errorf("%w: %v", ErrOverlayUnavailable, err)
	}
	return fmt.Errorf("workspace: mount overlay: %w", err)
}

func unmountOverlay(merged string) error {
	if err := syscall.Unmount(merged, 0); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}
