// Package workspace manages sandbox filesystem trees and sibling forks.
//
// On Linux a fork is an overlayfs mount whose lower layer is the parent's
// merged directory and whose upper/work directories are private to the child,
// so writes are isolated from the parent and siblings. Off Linux (and on
// Linux when overlayfs is unavailable, for example without CAP_SYS_ADMIN) Fork
// falls back to a documented recursive copy with the same isolation contract.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrOverlayUnavailable reports that overlayfs cannot be mounted in this
// environment; callers fall back to a copy-on-write-by-copy workspace.
var ErrOverlayUnavailable = errors.New("workspace: overlayfs unavailable")

// Manager owns workspace directories under a single root.
type Manager struct {
	root string
}

// NewManager creates the workspace root if needed.
func NewManager(root string) (*Manager, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("workspace: empty root")
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, fmt.Errorf("workspace: create root: %w", err)
	}
	return &Manager{root: root}, nil
}

// Workspace is one sandbox filesystem tree.
type Workspace struct {
	name    string
	dir     string
	base    string
	overlay bool
}

// Create makes an empty base workspace.
func (m *Manager) Create(ctx context.Context, name string) (*Workspace, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateName(name); err != nil {
		return nil, err
	}
	base := filepath.Join(m.root, name)
	if err := os.MkdirAll(base, 0o750); err != nil {
		return nil, fmt.Errorf("workspace: create %q: %w", name, err)
	}
	return &Workspace{name: name, dir: base, base: base}, nil
}

// Fork creates a child workspace whose initial contents equal parent's. The
// child's writes are isolated from the parent and from siblings. On Linux this
// is an overlayfs mount; otherwise it is a recursive copy.
func (m *Manager) Fork(ctx context.Context, parent *Workspace, name string) (*Workspace, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if parent == nil {
		return nil, errors.New("workspace: nil parent")
	}
	if err := validateName(name); err != nil {
		return nil, err
	}
	base := filepath.Join(m.root, name)
	merged := filepath.Join(base, "merged")
	upper := filepath.Join(base, "upper")
	work := filepath.Join(base, "work")
	if err := os.MkdirAll(merged, 0o750); err != nil {
		return nil, fmt.Errorf("workspace: create fork dir: %w", err)
	}
	if err := os.MkdirAll(upper, 0o750); err != nil {
		return nil, fmt.Errorf("workspace: create upper dir: %w", err)
	}
	if err := os.MkdirAll(work, 0o750); err != nil {
		return nil, fmt.Errorf("workspace: create work dir: %w", err)
	}
	child := &Workspace{name: name, dir: merged, base: base}
	err := forkOverlay(parent.dir, merged, upper, work)
	if err == nil {
		child.overlay = true
		return child, nil
	}
	if !errors.Is(err, ErrOverlayUnavailable) {
		_ = os.RemoveAll(base)
		return nil, err
	}
	if err := copyTree(ctx, parent.dir, merged); err != nil {
		_ = os.RemoveAll(base)
		return nil, fmt.Errorf("workspace: copy fallback: %w", err)
	}
	return child, nil
}

// Path returns the directory a sandbox should use as its filesystem root.
func (w *Workspace) Path() string { return w.dir }

// Name returns the workspace name.
func (w *Workspace) Name() string { return w.name }

// Overlay reports whether the fork is backed by overlayfs.
func (w *Workspace) Overlay() bool { return w.overlay }

// Destroy unmounts (if needed) and removes the workspace tree.
func (w *Workspace) Destroy(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.overlay {
		if err := unmountOverlay(w.dir); err != nil {
			return fmt.Errorf("workspace: unmount %q: %w", w.name, err)
		}
	}
	if err := os.RemoveAll(w.base); err != nil {
		return fmt.Errorf("workspace: remove %q: %w", w.name, err)
	}
	return nil
}

func validateName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("workspace: invalid name %q", name)
	}
	return nil
}

func copyTree(ctx context.Context, src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target) //nolint:gosec // both ends are inside the manager's workspace root; links are copied, never followed
		case info.Mode().IsRegular():
			return copyFile(path, target, info.Mode().Perm())
		default:
			return nil
		}
	})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src) //nolint:gosec // src is inside the manager's workspace root
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) //nolint:gosec // dst is inside the manager's workspace root
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
