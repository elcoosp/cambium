package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	googoleak "go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	googoleak.VerifyTestMain(m)
}

func TestForkWriteIsolation(t *testing.T) {
	ctx := context.Background()
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	parent, err := m.Create(ctx, "parent")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer func() { _ = parent.Destroy(ctx) }()

	sentinel := filepath.Join(parent.Path(), "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("parent-data"), 0o600); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}

	child, err := m.Fork(ctx, parent, "child")
	if err != nil {
		t.Fatalf("Fork child: %v", err)
	}
	defer func() { _ = child.Destroy(ctx) }()
	sibling, err := m.Fork(ctx, parent, "sibling")
	if err != nil {
		t.Fatalf("Fork sibling: %v", err)
	}
	defer func() { _ = sibling.Destroy(ctx) }()

	if err := os.WriteFile(filepath.Join(child.Path(), "sentinel.txt"), []byte("child-data"), 0o600); err != nil {
		t.Fatalf("child write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(child.Path(), "child-only.txt"), []byte("new"), 0o600); err != nil {
		t.Fatalf("child create: %v", err)
	}

	parentGot, err := os.ReadFile(sentinel)
	if err != nil {
		t.Fatalf("read parent sentinel: %v", err)
	}
	if string(parentGot) != "parent-data" {
		t.Fatalf("parent sentinel = %q, want parent-data", parentGot)
	}
	sibGot, err := os.ReadFile(filepath.Join(sibling.Path(), "sentinel.txt"))
	if err != nil {
		t.Fatalf("read sibling sentinel: %v", err)
	}
	if string(sibGot) != "parent-data" {
		t.Fatalf("sibling sentinel = %q, want parent-data", sibGot)
	}
	if _, err := os.Stat(filepath.Join(sibling.Path(), "child-only.txt")); !os.IsNotExist(err) {
		t.Fatalf("sibling sees child-only file: %v", err)
	}
	childGot, err := os.ReadFile(filepath.Join(child.Path(), "sentinel.txt"))
	if err != nil {
		t.Fatalf("read child sentinel: %v", err)
	}
	if string(childGot) != "child-data" {
		t.Fatalf("child sentinel = %q, want child-data", childGot)
	}
}

func TestDestroyRemovesWorkspace(t *testing.T) {
	ctx := context.Background()
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Create(ctx, "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Destroy(ctx); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if _, err := os.Stat(ws.Path()); !os.IsNotExist(err) {
		t.Fatalf("workspace still exists after Destroy: %v", err)
	}
}

func TestInvalidWorkspaceNames(t *testing.T) {
	ctx := context.Background()
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := m.Create(ctx, "ok")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		if _, err := m.Create(ctx, name); err == nil {
			t.Errorf("Create(%q) succeeded, want error", name)
		}
		if _, err := m.Fork(ctx, parent, name); err == nil {
			t.Errorf("Fork(%q) succeeded, want error", name)
		}
	}
	if _, err := m.Fork(ctx, nil, "kid"); err == nil || errors.Is(err, ErrOverlayUnavailable) {
		t.Fatalf("Fork(nil) = %v, want validation error", err)
	}
}
