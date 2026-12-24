//go:build !linux

package workspace

import (
	"context"
	"errors"
	"testing"
)

func TestOverlayUnavailableFallbackOnNonLinux(t *testing.T) {
	if err := forkOverlay("a", "b", "c", "d"); !errors.Is(err, ErrOverlayUnavailable) {
		t.Fatalf("forkOverlay = %v, want ErrOverlayUnavailable", err)
	}
	ctx := context.Background()
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := m.Create(ctx, "parent")
	if err != nil {
		t.Fatal(err)
	}
	child, err := m.Fork(ctx, parent, "child")
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	defer func() { _ = child.Destroy(ctx) }()
	if child.Overlay() {
		t.Fatal("child reports overlayfs on non-Linux")
	}
}
