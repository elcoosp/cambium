package chaos

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/elcoosp/cambium/internal/executor"
	"github.com/elcoosp/cambium/internal/layerstore"
	"github.com/elcoosp/cambium/internal/transfer"
	"github.com/elcoosp/cambium/pkg/cambium/v1/model"
)

func (s *scenario) startLeaseProcess(ctx context.Context, sandboxID uint64, name string) (int, <-chan error, context.CancelFunc, error) {
	exe, err := executor.NewExecutor(executor.Config{ID: 1, CacheDir: s.subdir("exec")})
	if err != nil {
		return 0, nil, nil, err
	}
	pidFile := s.subdir(name + ".pid")
	_ = os.Remove(pidFile)
	argv := []string{"/bin/sh", "-c", `echo $$ > "$1"; exec /bin/sleep 60`, "sh", pidFile}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := exe.RunWithLease(runCtx, sandboxID, argv, 30*time.Second, s.clk)
		done <- err
	}()
	pid, err := waitPID(ctx, pidFile, 5*time.Second)
	if err != nil {
		cancel()
		return 0, nil, nil, err
	}
	return pid, done, cancel, nil
}

func waitDone(done <-chan error, timeout time.Duration) (bool, error) {
	select {
	case err := <-done:
		return true, err
	case <-time.After(timeout):
		return false, nil
	}
}

func (s *scenario) injectKill(ctx context.Context) (string, error) {
	oldEpoch := s.epoch
	pid, done, cancel, err := s.startLeaseProcess(ctx, uint64(s.target), "kill")
	if err != nil {
		return "", err
	}
	defer cancel()
	if err := killHard(pid); err != nil {
		return "", fmt.Errorf("chaos: SIGKILL: %w", err)
	}
	ok, werr := waitDone(done, 5*time.Second)
	if !ok {
		return "", errors.New("chaos: killed executor did not return")
	}
	if werr == nil {
		return "", errors.New("chaos: killed executor reported success")
	}
	if err := waitProcessGone(pid, 3*time.Second); err != nil {
		return "", err
	}
	s.removeRunning(s.target)
	if err := s.fence(oldEpoch); err != nil {
		return "", err
	}
	return fmt.Sprintf("kill:seed=%d:sandbox=%d:old_epoch=%d:new_epoch=%d", s.seed, s.target, oldEpoch, s.epoch), nil
}

func (s *scenario) injectSIGSTOP(ctx context.Context) (string, error) {
	oldEpoch := s.epoch
	pid, done, cancel, err := s.startLeaseProcess(ctx, uint64(s.target), "sigstop")
	if err != nil {
		return "", err
	}
	defer cancel()
	stopped := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := stopProcess(pid); err != nil {
			return "", fmt.Errorf("chaos: SIGSTOP: %w", err)
		}
		if isProcessStopped(pid) {
			stopped = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !stopped {
		return "", fmt.Errorf("chaos: process %d did not enter stopped state", pid)
	}
	deadline = time.Now().Add(3 * time.Second)
	for s.clk.PendingTimers() == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if s.clk.PendingTimers() == 0 {
		return "", errors.New("chaos: lease watcher timer was not registered")
	}
	s.clk.Advance(31 * time.Second)
	ok, werr := waitDone(done, 5*time.Second)
	if !ok {
		return "", errors.New("chaos: stopped executor did not stop on lease expiry")
	}
	if !errors.Is(werr, executor.ErrLeaseExpired) {
		return "", fmt.Errorf("chaos: stopped executor error = %v, want ErrLeaseExpired", werr)
	}
	if err := waitProcessGone(pid, 3*time.Second); err != nil {
		return "", err
	}
	s.removeRunning(s.target)
	if err := s.fence(oldEpoch); err != nil {
		return "", err
	}
	return fmt.Sprintf("sigstop:seed=%d:sandbox=%d:old_epoch=%d:new_epoch=%d", s.seed, s.target, oldEpoch, s.epoch), nil
}

func (s *scenario) injectPartition(ctx context.Context) (string, error) {
	idx := -1
	for i := range s.running {
		if s.running[i].Sandbox.ID == s.target {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", errors.New("chaos: partition target is not running")
	}
	data := make([]byte, 4096)
	if _, err := s.rng.Read(data); err != nil {
		return "", fmt.Errorf("chaos: fill layer: %w", err)
	}
	id := LayerDigest(data)
	s.running[idx].Sandbox.Layers = append(s.running[idx].Sandbox.Layers, id)
	if h, ok := s.host(s.running[idx].Host); ok {
		h.Cached[id] = struct{}{}
		h.Pinned[id] = struct{}{}
	}

	srv, err := newLayerServer(map[model.LayerID][]byte{id: data})
	if err != nil {
		return "", err
	}
	defer srv.Close()
	proxy, err := newTCPProxy(srv.Addr())
	if err != nil {
		return "", err
	}
	defer proxy.Close()

	releaseTC, err := maybeKernelPartition(ctx)
	if err != nil {
		return "", err
	}
	tcApplied := releaseTC != nil
	if releaseTC != nil {
		defer releaseTC()
	}

	peer := &tcpHolder{name: "peer", addr: proxy.Addr()}
	origin := &memHolder{name: "origin", data: data}
	fetcher := &transfer.Fetcher{}
	healthy, err := fetcher.Fetch(ctx, id, []transfer.Holder{peer}, nil)
	if err != nil {
		return "", fmt.Errorf("chaos: healthy fetch through proxy: %w", err)
	}
	if healthy.Source != "peer" || !bytes.Equal(healthy.Data, data) {
		return "", fmt.Errorf("chaos: proxy returned source %q with %d bytes", healthy.Source, len(healthy.Data))
	}

	proxy.Block()
	if _, err := fetcher.Fetch(ctx, id, []transfer.Holder{peer}, nil); !errors.Is(err, transfer.ErrNoSource) {
		return "", fmt.Errorf("chaos: blocked proxy fetch error = %v, want ErrNoSource", err)
	}
	fallback, err := fetcher.Fetch(ctx, id, []transfer.Holder{peer}, origin)
	if err != nil {
		return "", fmt.Errorf("chaos: fallback fetch: %w", err)
	}
	if fallback.Source != "origin" || fallback.Attempts != 2 {
		return "", fmt.Errorf("chaos: fallback source=%q attempts=%d, want origin/2", fallback.Source, fallback.Attempts)
	}

	oldEpoch := s.epoch
	if err := s.fence(oldEpoch); err != nil {
		return "", err
	}
	return fmt.Sprintf("partition:seed=%d:sandbox=%d:fallback_attempts=%d:tc=%t:new_epoch=%d",
		s.seed, s.target, fallback.Attempts, tcApplied, s.epoch), nil
}

func (s *scenario) injectDiskFull(ctx context.Context) (string, error) {
	quota := int64(4096 + s.rng.Intn(4096))
	root := s.subdir("cas")
	store, err := layerstore.New(layerstore.Config{Root: root, QuotaBytes: quota})
	if err != nil {
		return "", fmt.Errorf("chaos: layer store: %w", err)
	}
	blobs := make(map[model.LayerID][]byte)
	var stored int64
	exhausted := false
	for attempt := 0; attempt < 64; attempt++ {
		size := 512 + s.rng.Intn(2048)
		data := make([]byte, size)
		if _, err := s.rng.Read(data); err != nil {
			return "", fmt.Errorf("chaos: fill layer: %w", err)
		}
		id, err := store.Put(ctx, data)
		if errors.Is(err, layerstore.ErrQuotaExceeded) {
			exhausted = true
			break
		}
		if err != nil {
			return "", fmt.Errorf("chaos: store put: %w", err)
		}
		blobs[id] = data
		stored += int64(size)
	}
	if !exhausted {
		return "", errors.New("chaos: layer store quota was never exhausted")
	}
	infos, err := store.List(ctx)
	if err != nil {
		return "", fmt.Errorf("chaos: store list: %w", err)
	}
	var listed int64
	for _, info := range infos {
		listed += info.Size
	}
	if listed != stored || listed > quota {
		return "", fmt.Errorf("chaos: stored bytes %d, listed %d, quota %d", stored, listed, quota)
	}
	for id, want := range blobs {
		got, err := store.Get(ctx, id)
		if err != nil {
			return "", fmt.Errorf("chaos: read back %x: %w", id[:4], err)
		}
		if !bytes.Equal(got, want) {
			return "", errors.New("chaos: layer content changed after quota exhaustion")
		}
	}
	probe := make([]byte, 32)
	if _, err := s.rng.Read(probe); err != nil {
		return "", fmt.Errorf("chaos: fill probe: %w", err)
	}
	tampered := append(append([]byte(nil), probe...), 0)
	if err := store.PutDigest(ctx, LayerDigest(probe), tampered, false); !errors.Is(err, layerstore.ErrDigestMismatch) {
		return "", fmt.Errorf("chaos: digest mismatch error = %v, want ErrDigestMismatch", err)
	}
	if err := checkNoTempFiles(root); err != nil {
		return "", err
	}
	oldEpoch := s.epoch
	s.removeRunning(s.target)
	if err := s.fence(oldEpoch); err != nil {
		return "", err
	}
	return fmt.Sprintf("disk-full:seed=%d:quota=%d:stored=%d:blobs=%d:new_epoch=%d",
		s.seed, quota, stored, len(blobs), s.epoch), nil
}

func checkNoTempFiles(root string) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), ".tmp-") {
			return fmt.Errorf("chaos: temp file left behind: %s", path)
		}
		return nil
	})
}

type memHolder struct {
	name string
	data []byte
}

func (m *memHolder) Name() string { return m.name }

func (m *memHolder) Open(_ context.Context, _ model.LayerID) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(m.data)), nil
}

type tcpHolder struct {
	name string
	addr string
}

func (h *tcpHolder) Name() string { return h.name }

func (h *tcpHolder) Open(ctx context.Context, id model.LayerID) (io.ReadCloser, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", h.addr)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(id[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

type layerServer struct {
	lis   net.Listener
	blobs map[model.LayerID][]byte
	wg    sync.WaitGroup
	once  sync.Once
}

func newLayerServer(blobs map[model.LayerID][]byte) (*layerServer, error) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("chaos: layer server listen: %w", err)
	}
	s := &layerServer{lis: lis, blobs: blobs}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

func (s *layerServer) Addr() string { return s.lis.Addr().String() }

func (s *layerServer) Close() {
	s.once.Do(func() {
		_ = s.lis.Close()
		s.wg.Wait()
	})
}

func (s *layerServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.lis.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { _ = conn.Close() }()
			var id model.LayerID
			if _, err := io.ReadFull(conn, id[:]); err != nil {
				return
			}
			if data, ok := s.blobs[id]; ok {
				_, _ = conn.Write(data)
			}
		}()
	}
}

type tcpProxy struct {
	lis     net.Listener
	backend string

	mu      sync.Mutex
	blocked bool
	closed  bool
	conns   map[net.Conn]struct{}
	wg      sync.WaitGroup
	once    sync.Once
}

func newTCPProxy(backend string) (*tcpProxy, error) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("chaos: proxy listen: %w", err)
	}
	p := &tcpProxy{lis: lis, backend: backend, conns: map[net.Conn]struct{}{}}
	p.wg.Add(1)
	go p.acceptLoop()
	return p, nil
}

func (p *tcpProxy) Addr() string { return p.lis.Addr().String() }

// Block drops all existing connections and refuses new ones while continuing
// to accept and close them, modelling a partition through a real TCP proxy.
func (p *tcpProxy) Block() {
	p.mu.Lock()
	p.blocked = true
	for c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()
}

func (p *tcpProxy) Close() {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		_ = p.lis.Close()
		for c := range p.conns {
			_ = c.Close()
		}
		p.mu.Unlock()
		p.wg.Wait()
	})
}

func (p *tcpProxy) acceptLoop() {
	defer p.wg.Done()
	for {
		client, err := p.lis.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		blocked, closed := p.blocked, p.closed
		p.mu.Unlock()
		if blocked || closed {
			_ = client.Close()
			continue
		}
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			p.forward(client)
		}()
	}
}

func (p *tcpProxy) forward(client net.Conn) {
	backend, err := net.DialTimeout("tcp", p.backend, time.Second)
	if err != nil {
		_ = client.Close()
		return
	}
	p.mu.Lock()
	if p.blocked || p.closed {
		p.mu.Unlock()
		_ = client.Close()
		_ = backend.Close()
		return
	}
	p.conns[client] = struct{}{}
	p.conns[backend] = struct{}{}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.conns, client)
		delete(p.conns, backend)
		p.mu.Unlock()
		_ = client.Close()
		_ = backend.Close()
	}()
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(backend, client)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, backend)
		done <- struct{}{}
	}()
	<-done
	_ = client.Close()
	_ = backend.Close()
	<-done
}
