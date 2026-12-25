// Package layerstore implements a content-addressed store for layer blobs.
//
// Each layer is stored under objects/aa/bb/<sha256-hex> where the digest is
// the SHA-256 of the blob. Reads re-verify the digest, writes are durable
// (temp file + fsync + rename + directory fsync), and temporary files are
// never visible as layers. Pin counts keep layers of running sandboxes from
// being removed; an optional byte quota rejects writes that would exceed it.
package layerstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

// Sentinel errors returned by Store operations.
var (
	// ErrNotFound is returned when a layer digest is not in the store.
	ErrNotFound = errors.New("layerstore: layer not found")
	// ErrCorrupt is returned when a stored chunk does not match its digest.
	ErrCorrupt = errors.New("layerstore: corrupt layer")
	// ErrDigestMismatch is returned when data does not hash to the given digest.
	ErrDigestMismatch = errors.New("layerstore: digest mismatch")
	// ErrInvalidDigest is returned for a non-canonical digest string.
	ErrInvalidDigest = errors.New("layerstore: invalid digest")
	// ErrPinned is returned when removing a layer that still has pin references.
	ErrPinned = errors.New("layerstore: layer is pinned")
	// ErrQuotaExceeded is returned when a write would exceed the store quota.
	ErrQuotaExceeded = errors.New("layerstore: quota exceeded")
	// ErrExists is returned when overwrite is false and the layer already exists.
	ErrExists = errors.New("layerstore: layer already exists")
)

// LayerInfo describes a stored layer.
type LayerInfo struct {
	// Digest is the SHA-256 content hash of the layer.
	Digest model.LayerID
	// Size is the stored byte length.
	Size int64
	// Pinned reports whether at least one pin reference is held.
	Pinned bool
	// Pins is the current pin reference count.
	Pins int
}

// Config configures a Store.
type Config struct {
	// Root is the directory holding the store. Created if missing.
	Root string
	// QuotaBytes bounds the total stored bytes. Zero means unlimited.
	QuotaBytes int64
}

// Store is a content-addressed layer store. It is safe for concurrent use.
type Store struct {
	root  string
	quota int64

	mu   sync.Mutex
	pins map[model.LayerID]int
	used int64

	// beforeCommit is a test hook invoked after the temp file is fsynced and
	// before it is renamed into place.
	beforeCommit func()
}

// New opens or creates a content-addressed store at cfg.Root.
func New(cfg Config) (*Store, error) {
	if strings.TrimSpace(cfg.Root) == "" {
		return nil, errors.New("layerstore: empty root")
	}
	if cfg.QuotaBytes < 0 {
		return nil, errors.New("layerstore: negative quota")
	}
	if err := os.MkdirAll(filepath.Join(cfg.Root, "objects"), 0o750); err != nil {
		return nil, fmt.Errorf("layerstore: create root: %w", err)
	}
	s := &Store{
		root:  cfg.Root,
		quota: cfg.QuotaBytes,
		pins:  make(map[model.LayerID]int),
	}
	infos, err := s.scan()
	if err != nil {
		return nil, err
	}
	for _, info := range infos {
		s.used += info.Size
	}
	return s, nil
}

// ParseDigest parses a canonical 64-character lowercase hex SHA-256 digest.
// It rejects anything else, so a digest can never escape the store root.
func ParseDigest(s string) (model.LayerID, error) {
	var id model.LayerID
	if len(s) != 64 || strings.ToLower(s) != s {
		return id, fmt.Errorf("%w: %q", ErrInvalidDigest, s)
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != len(id) {
		return id, fmt.Errorf("%w: %q", ErrInvalidDigest, s)
	}
	copy(id[:], raw)
	return id, nil
}

func (s *Store) path(id model.LayerID) string {
	h := hex.EncodeToString(id[:])
	return filepath.Join(s.root, "objects", h[0:2], h[2:4], h)
}

// Put stores data and returns its SHA-256 digest. Storing an existing layer is
// a no-op.
func (s *Store) Put(ctx context.Context, data []byte) (model.LayerID, error) {
	id := model.LayerID(sha256.Sum256(data))
	if err := s.PutDigest(ctx, id, data, false); err != nil && !errors.Is(err, ErrExists) {
		return model.LayerID{}, err
	}
	return id, nil
}

// PutDigest stores data under a caller-supplied digest after verifying that
// SHA-256(data) equals digest. When overwrite is false an existing layer
// returns ErrExists. The write is atomic and durable: the blob is written to a
// temporary file in the target directory, fsynced, renamed into place, and the
// directory is fsynced.
func (s *Store) PutDigest(ctx context.Context, id model.LayerID, data []byte, overwrite bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if sum := sha256.Sum256(data); model.LayerID(sum) != id {
		return ErrDigestMismatch
	}
	target := s.path(id)

	s.mu.Lock()
	defer s.mu.Unlock()

	existing := int64(-1)
	if info, err := os.Stat(target); err == nil {
		if !overwrite {
			return ErrExists
		}
		existing = info.Size()
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("layerstore: stat layer: %w", err)
	}
	if s.quota > 0 {
		size := int64(len(data))
		projected := s.used + size
		if existing >= 0 {
			projected -= existing
		}
		if projected > s.quota {
			return fmt.Errorf("%w: need %d bytes, used %d, quota %d", ErrQuotaExceeded, len(data), s.used, s.quota)
		}
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("layerstore: create object dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("layerstore: create temp: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("layerstore: write temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("layerstore: sync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("layerstore: close temp: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("layerstore: chmod temp: %w", err)
	}
	if s.beforeCommit != nil {
		s.beforeCommit()
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("layerstore: rename layer: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("layerstore: sync dir: %w", err)
	}

	if existing >= 0 {
		s.used -= existing
	}
	s.used += int64(len(data))
	return nil
}

// Get reads a layer and verifies its content against the digest. A byte flip
// on disk returns ErrCorrupt.
func (s *Store) Get(ctx context.Context, id model.LayerID) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(s.path(id)) //nolint:gosec // path is built from a fixed hex digest inside the store root
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %x", ErrNotFound, id)
		}
		return nil, fmt.Errorf("layerstore: open layer: %w", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("layerstore: read layer: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if model.LayerID(sha256.Sum256(data)) != id {
		return nil, fmt.Errorf("%w: %x", ErrCorrupt, id)
	}
	return data, nil
}

// Has reports whether a layer is present without verifying its contents.
func (s *Store) Has(id model.LayerID) bool {
	info, err := os.Stat(s.path(id))
	return err == nil && info.Mode().IsRegular()
}

// Pin increments the pin reference count for a layer. The layer must exist.
func (s *Store) Pin(id model.LayerID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.has(id) {
		return fmt.Errorf("%w: %x", ErrNotFound, id)
	}
	s.pins[id]++
	return nil
}

// Unpin decrements the pin reference count for a layer. Unpinning at zero is
// a no-op.
func (s *Store) Unpin(id model.LayerID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pins[id] <= 1 {
		delete(s.pins, id)
		return
	}
	s.pins[id]--
}

// IsPinned reports whether the layer currently has a pin reference.
func (s *Store) IsPinned(id model.LayerID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pins[id] > 0
}

// List returns metadata for all visible layers, sorted by digest.
func (s *Store) List(ctx context.Context) ([]LayerInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	infos, err := s.scan()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	for i := range infos {
		infos[i].Pins = s.pins[infos[i].Digest]
		infos[i].Pinned = infos[i].Pins > 0
	}
	s.mu.Unlock()
	return infos, nil
}

// Remove deletes a layer from the store. A pinned layer returns ErrPinned.
func (s *Store) Remove(ctx context.Context, id model.LayerID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pins[id] > 0 {
		return fmt.Errorf("%w: %x", ErrPinned, id)
	}
	target := s.path(id)
	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %x", ErrNotFound, id)
		}
		return fmt.Errorf("layerstore: stat layer: %w", err)
	}
	if err := os.Remove(target); err != nil {
		return fmt.Errorf("layerstore: remove layer: %w", err)
	}
	s.used -= info.Size()
	if s.used < 0 {
		s.used = 0
	}
	// Best-effort cleanup of now-empty shard directories.
	_ = os.Remove(filepath.Dir(target))
	_ = os.Remove(filepath.Dir(filepath.Dir(target)))
	return nil
}

func (s *Store) has(id model.LayerID) bool {
	info, err := os.Stat(s.path(id))
	return err == nil && info.Mode().IsRegular()
}

func (s *Store) scan() ([]LayerInfo, error) {
	root := filepath.Join(s.root, "objects")
	infos := make([]LayerInfo, 0)
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			return nil
		}
		id, perr := ParseDigest(name)
		if perr != nil {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		infos = append(infos, LayerInfo{Digest: id, Size: info.Size()})
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return infos, nil
		}
		return nil, fmt.Errorf("layerstore: scan: %w", err)
	}
	sort.Slice(infos, func(i, j int) bool {
		return hex.EncodeToString(infos[i].Digest[:]) < hex.EncodeToString(infos[j].Digest[:])
	})
	return infos, nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir) //nolint:gosec // directory path is inside the configured store root
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}
