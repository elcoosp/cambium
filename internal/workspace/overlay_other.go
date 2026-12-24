//go:build !linux

package workspace

// Non-Linux fallback: overlayfs does not exist, so every fork uses the
// recursive copy path. The isolation contract (child writes never affect the
// parent or siblings) is identical.
func forkOverlay(_, _, _, _ string) error {
	return ErrOverlayUnavailable
}

func unmountOverlay(_ string) error { return nil }
