package controller

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/emptypb"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

type blockerServer interface {
	Block(ctx context.Context, _ *emptypb.Empty) (*emptypb.Empty, error)
}

type blocker struct {
	started sync.Once
	begun   chan struct{}
	release chan struct{}
}

func newBlocker() *blocker {
	return &blocker{begun: make(chan struct{}), release: make(chan struct{})}
}

func (b *blocker) Block(ctx context.Context, _ *emptypb.Empty) (*emptypb.Empty, error) {
	b.started.Do(func() { close(b.begun) })
	select {
	case <-b.release:
		return &emptypb.Empty{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

//nolint:revive // gRPC MethodDesc handler signature takes ctx second
func blockHandler(srv any, ctx context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
	in := new(emptypb.Empty)
	if err := dec(in); err != nil {
		return nil, err
	}
	return srv.(blockerServer).Block(ctx, in)
}

var blockerDesc = grpc.ServiceDesc{
	ServiceName: "test.Blocker",
	HandlerType: (*blockerServer)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Block",
		Handler:    blockHandler,
	}},
	Streams:  []grpc.StreamDesc{},
	Metadata: "shutdown_test.go",
}

func dialInsecure(t *testing.T, addr string) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient("passthrough:///"+addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestGracefulShutdownDrainsInFlightRPC(t *testing.T) {
	b := newBlocker()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	health := NewHealth()
	ctx, cancel := context.WithCancel(context.Background())
	srv := grpc.NewServer(serverOptions()...)
	health.register(srv)
	srv.RegisterService(&blockerDesc, b)
	errCh := make(chan error, 1)
	go func() {
		errCh <- serveWithShutdown(ctx, srv, lis, ServerOptions{DrainTimeout: 2 * time.Second, Health: health})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !health.Ready() {
		if time.Now().After(deadline) {
			t.Fatal("server never became ready")
		}
		time.Sleep(5 * time.Millisecond)
	}

	conn := dialInsecure(t, lis.Addr().String())
	rpcCtx, rpcCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rpcCancel()
	rpcErr := make(chan error, 1)
	go func() {
		rpcErr <- conn.Invoke(rpcCtx, "/test.Blocker/Block", &emptypb.Empty{}, &emptypb.Empty{})
	}()
	select {
	case <-b.begun:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight RPC never started")
	}

	cancel()
	deadline = time.Now().Add(2 * time.Second)
	for health.Ready() {
		if time.Now().After(deadline) {
			t.Fatal("readiness did not flip during drain")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if code := readyCode(health); code != http.StatusServiceUnavailable {
		t.Fatalf("/readyz during drain = %d, want 503", code)
	}
	if code := healthCode(health); code != http.StatusOK {
		t.Fatalf("/healthz during drain = %d, want 200", code)
	}
	if c, err := net.DialTimeout("tcp", lis.Addr().String(), 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("listener still accepting new connections during drain")
	}

	// The in-flight RPC is drained, not cancelled.
	close(b.release)
	select {
	case err := <-rpcErr:
		if err != nil {
			t.Fatalf("in-flight RPC failed during drain: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight RPC did not complete")
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not finish draining")
	}
}

func TestDrainTimeoutCancelsInFlightRPC(t *testing.T) {
	b := newBlocker()
	health := NewHealth()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := grpc.NewServer(serverOptions()...)
	health.register(srv)
	srv.RegisterService(&blockerDesc, b)
	errCh := make(chan error, 1)
	go func() {
		errCh <- serveWithShutdown(ctx, srv, lis, ServerOptions{DrainTimeout: 100 * time.Millisecond, Health: health})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !health.Ready() {
		if time.Now().After(deadline) {
			t.Fatal("server never became ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	conn := dialInsecure(t, lis.Addr().String())
	rpcCtx, rpcCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rpcCancel()
	rpcErr := make(chan error, 1)
	go func() {
		rpcErr <- conn.Invoke(rpcCtx, "/test.Blocker/Block", &emptypb.Empty{}, &emptypb.Empty{})
	}()
	select {
	case <-b.begun:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight RPC never started")
	}
	start := time.Now()
	cancel()
	select {
	case err := <-rpcErr:
		if err == nil {
			t.Fatal("RPC survived drain timeout")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RPC not cancelled after drain timeout")
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop after drain timeout")
	}
	if elapsed := time.Since(start); elapsed < 90*time.Millisecond {
		t.Fatalf("server stopped after %v, before the 100ms drain timeout", elapsed)
	}
}

func TestGRPCHealthReflectsReadiness(t *testing.T) {
	health := NewHealth()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer(serverOptions()...)
	health.register(srv)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})
	conn := dialInsecure(t, lis.Addr().String())
	client := healthpb.NewHealthClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	health.SetReady(true)
	reply, err := client.Check(ctx, &healthpb.HealthCheckRequest{Service: ServiceName})
	if err != nil {
		t.Fatalf("health Check: %v", err)
	}
	if reply.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("health status = %v, want SERVING", reply.GetStatus())
	}
	health.SetReady(false)
	reply, err = client.Check(ctx, &healthpb.HealthCheckRequest{Service: ServiceName})
	if err != nil {
		t.Fatalf("health Check after drain: %v", err)
	}
	if reply.GetStatus() != healthpb.HealthCheckResponse_NOT_SERVING {
		t.Fatalf("health status = %v, want NOT_SERVING", reply.GetStatus())
	}
}

func TestHealthHTTPHandler(t *testing.T) {
	h := NewHealth()
	cases := []struct {
		name   string
		ready  bool
		method string
		path   string
		code   int
		body   string
	}{
		{"live", false, http.MethodGet, "/healthz", http.StatusOK, `"ok"`},
		{"not ready", false, http.MethodGet, "/readyz", http.StatusServiceUnavailable, `"draining"`},
		{"ready", true, http.MethodGet, "/readyz", http.StatusOK, `"ready"`},
		{"head", true, http.MethodHead, "/healthz", http.StatusOK, ""},
		{"post rejected", true, http.MethodPost, "/readyz", http.StatusMethodNotAllowed, ""},
		{"unknown path", true, http.MethodGet, "/metrics", http.StatusNotFound, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.SetReady(tc.ready)
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			h.HTTPHandler().ServeHTTP(rec, req)
			if rec.Code != tc.code {
				t.Fatalf("code = %d, want %d", rec.Code, tc.code)
			}
			body, _ := io.ReadAll(rec.Body)
			if tc.body != "" && !strings.Contains(string(body), tc.body) {
				t.Fatalf("body = %q, want containing %q", body, tc.body)
			}
		})
	}
}

func readyCode(h *Health) int {
	rec := httptest.NewRecorder()
	h.HTTPHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	return rec.Code
}

func healthCode(h *Health) int {
	rec := httptest.NewRecorder()
	h.HTTPHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	return rec.Code
}
