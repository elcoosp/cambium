package layerstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	googoleak "go.uber.org/goleak"

	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func TestMain(m *testing.M) {
	googoleak.VerifyTestMain(m)
}

func newStore(t *testing.T, quota int64) *Store {
	t.Helper()
	s, err := New(Config{Root: t.TempDir(), QuotaBytes: quota})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func TestPutGetRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newStore(t, 0)
	data := []byte("layer payload")
	id, err := s.Put(ctx, data)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if want := model.LayerID(sha256.Sum256(data)); id != want {
		t.Fatalf("digest = %x, want %x", id, want)
	}
	got, err := s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("Get = %q, want %q", got, data)
	}
	// Storing the same content again is idempotent.
	if _, err := s.Put(ctx, data); err != nil {
		t.Fatalf("second Put: %v", err)
	}
}

func TestPutDetectsDigestMismatch(t *testing.T) {
	s := newStore(t, 0)
	var bogus model.LayerID
	bogus[0] = 1
	err := s.PutDigest(context.Background(), bogus, []byte("other"), true)
	if !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("err = %v, want ErrDigestMismatch", err)
	}
}

func TestGetRejectsCorruptChunk(t *testing.T) {
	ctx := context.Background()
	s := newStore(t, 0)
	id, err := s.Put(ctx, []byte("integrity matters"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	path := s.path(id)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read stored chunk: %v", err)
	}
	raw[len(raw)/2] ^= 0xff
	if err := os.WriteFile(path, raw, 0o640); err != nil {
		t.Fatalf("flip byte: %v", err)
	}
	if _, err := s.Get(ctx, id); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Get after byte flip = %v, want ErrCorrupt", err)
	}
}

func TestParseDigestRejectsTraversal(t *testing.T) {
	valid := strings.Repeat("ab", 32)
	if _, err := ParseDigest(valid); err != nil {
		t.Fatalf("ParseDigest(valid): %v", err)
	}
	bad := []string{
		"",
		"../" + strings.Repeat("a", 61),
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		strings.Repeat("A", 64),
		strings.Repeat("g", 64),
		"/" + strings.Repeat("a", 63),
	}
	for _, in := range bad {
		if _, err := ParseDigest(in); !errors.Is(err, ErrInvalidDigest) {
			t.Errorf("ParseDigest(%q) = %v, want ErrInvalidDigest", in, err)
		}
	}
	// A store built from a valid digest never writes outside its root.
	s := newStore(t, 0)
	id, err := ParseDigest(valid)
	if err != nil {
		t.Fatal(err)
	}
	cleanRoot := filepath.Clean(s.root) + string(filepath.Separator)
	if got := filepath.Clean(s.path(id)); !strings.HasPrefix(got, cleanRoot) {
		t.Fatalf("digest path %q escapes root %q", got, s.root)
	}
}

func TestPinRefCountsAndRemove(t *testing.T) {
	ctx := context.Background()
	s := newStore(t, 0)
	id, err := s.Put(ctx, []byte("pinned payload"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := s.Pin(id); err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if err := s.Pin(id); err != nil {
		t.Fatalf("second Pin: %v", err)
	}
	infos, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(infos) != 1 || !infos[0].Pinned || infos[0].Pins != 2 {
		t.Fatalf("List = %+v, want one layer with 2 pins", infos)
	}
	if err := s.Remove(ctx, id); !errors.Is(err, ErrPinned) {
		t.Fatalf("Remove pinned = %v, want ErrPinned", err)
	}
	s.Unpin(id)
	if !s.IsPinned(id) {
		t.Fatal("layer should still be pinned after one unpin")
	}
	s.Unpin(id)
	if s.IsPinned(id) {
		t.Fatal("layer should be unpinned after two unpins")
	}
	if err := s.Remove(ctx, id); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := s.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Remove = %v, want ErrNotFound", err)
	}
	if err := s.Pin(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Pin missing = %v, want ErrNotFound", err)
	}
}

func TestQuotaEnforcement(t *testing.T) {
	ctx := context.Background()
	s := newStore(t, 20)
	if _, err := s.Put(ctx, []byte("0123456789")); err != nil {
		t.Fatalf("first Put: %v", err)
	}
	if _, err := s.Put(ctx, []byte("abcdefghij")); err != nil {
		t.Fatalf("second Put: %v", err)
	}
	if _, err := s.Put(ctx, []byte("too much data")); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("over-quota Put = %v, want ErrQuotaExceeded", err)
	}
	infos, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("List returned %d layers, want 2", len(infos))
	}
}

func TestListSortedAndRemoveFreesQuota(t *testing.T) {
	ctx := context.Background()
	s := newStore(t, 20)
	a, err := s.Put(ctx, []byte("aaaaaaaaaa"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Put(ctx, []byte("bbbbbbbbbb"))
	if err != nil {
		t.Fatal(err)
	}
	infos, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 2 {
		t.Fatalf("List returned %d layers, want 2", len(infos))
	}
	if infos[0].Digest != a && infos[0].Digest != b || infos[1].Digest != a && infos[1].Digest != b {
		t.Fatalf("List missing layers: %+v", infos)
	}
	if string(infos[0].Digest[:]) > string(infos[1].Digest[:]) {
		t.Fatalf("List not sorted by digest: %+v", infos)
	}
	if err := s.Remove(ctx, a); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := s.Put(ctx, []byte("cccccccccc")); err != nil {
		t.Fatalf("Put after Remove: %v", err)
	}
	if err := s.Remove(ctx, a); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Remove = %v, want ErrNotFound", err)
	}
}

func TestCrashMidWriteLeavesNoVisibleEntry(t *testing.T) {
	if !crashSignalsSupported() {
		t.Skip("SIGKILL crash injection is POSIX-only")
	}
	root := t.TempDir()
	payload := []byte("crash-mid-write-payload")
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashWriterHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "CAMBIUM_CRASH_ROOT="+root)
	err := cmd.Run()
	if err == nil {
		t.Fatal("crash helper exited cleanly, want SIGKILL")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("crash helper failed to start: %v", err)
	}
	if exitErr.ExitCode() != -1 {
		t.Fatalf("crash helper exit code = %d, want signal termination", exitErr.ExitCode())
	}
	// A truncated temp file may survive, but no digest-named layer is visible.
	s, err := New(Config{Root: root})
	if err != nil {
		t.Fatalf("restart New: %v", err)
	}
	infos, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List after restart: %v", err)
	}
	if len(infos) != 0 {
		t.Fatalf("visible layers after crash = %+v, want none", infos)
	}
	id := model.LayerID(sha256.Sum256(payload))
	if _, err := s.Get(context.Background(), id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get crashed layer = %v, want ErrNotFound", err)
	}
	// The surviving temp file is untruncated-or-not, but never named as a layer.
	_ = filepath.WalkDir(filepath.Join(root, "objects"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasPrefix(d.Name(), ".tmp-") {
			t.Errorf("unexpected visible object %q", path)
		}
		return nil
	})
}

// TestCrashWriterHelper is the subprocess body for the crash test. It dies
// with SIGKILL after the temp chunk is fsynced and before the rename.
func TestCrashWriterHelper(t *testing.T) {
	if !crashSignalsSupported() {
		t.Skip("SIGKILL crash injection is POSIX-only")
	}
	root := os.Getenv("CAMBIUM_CRASH_ROOT")
	if root == "" {
		t.Skip("helper only runs as a subprocess")
	}
	s, err := New(Config{Root: root})
	if err != nil {
		fmt.Fprintf(os.Stderr, "New: %v\n", err)
		os.Exit(2)
	}
	s.beforeCommit = func() {
		killSelf()
	}
	_, err = s.Put(context.Background(), []byte("crash-mid-write-payload"))
	fmt.Fprintf(os.Stderr, "Put returned: %v\n", err)
	os.Exit(2)
}

func TestConcurrentPutsAndReads(t *testing.T) {
	ctx := context.Background()
	s := newStore(t, 0)
	const workers = 8
	var wg sync.WaitGroup
	ids := make([]model.LayerID, workers)
	errs := make([]error, workers)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			data := []byte(fmt.Sprintf("payload-%d", i))
			ids[i], errs[i] = s.Put(ctx, data)
			if errs[i] != nil {
				return
			}
			got, err := s.Get(ctx, ids[i])
			if err != nil {
				errs[i] = err
				return
			}
			if !bytes.Equal(got, data) {
				errs[i] = fmt.Errorf("round trip mismatch for worker %d", i)
			}
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
}
