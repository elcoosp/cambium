//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOverlayForkWriteIsolation(t *testing.T) {
	ctx := context.Background()
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := m.Create(ctx, "parent")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Destroy(ctx) }()
	if err := os.WriteFile(filepath.Join(parent.Path(), "sentinel.txt"), []byte("parent-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	child, err := m.Fork(ctx, parent, "overlay-child")
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if !child.Overlay() {
		t.Skip("overlayfs mount unavailable here (needs CAP_SYS_ADMIN or unprivileged overlay support); the copy fallback was exercised instead")
	}
	defer func() { _ = child.Destroy(ctx) }()
	if err := os.WriteFile(filepath.Join(child.Path(), "sentinel.txt"), []byte("child-data"), 0o600); err != nil {
		t.Fatalf("child write: %v", err)
	}
	childGot, err := os.ReadFile(filepath.Join(child.Path(), "sentinel.txt"))
	if err != nil || string(childGot) != "child-data" {
		t.Fatalf("child sentinel = %q, %v", childGot, err)
	}
	parentGot, err := os.ReadFile(filepath.Join(parent.Path(), "sentinel.txt"))
	if err != nil || string(parentGot) != "parent-data" {
		t.Fatalf("parent sentinel = %q, %v; overlay write leaked to parent", parentGot, err)
	}
	upper, err := os.ReadFile(filepath.Join(child.base, "upper", "sentinel.txt"))
	if err != nil || string(upper) != "child-data" {
		t.Fatalf("upper sentinel = %q, %v; child write did not copy up", upper, err)
	}
}
