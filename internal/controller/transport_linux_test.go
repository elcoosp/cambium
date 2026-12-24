//go:build linux

package controller

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	cambiumv1 "github.com/elcoosp/cambium/api/cambium/v1"
	"github.com/elcoosp/cambium/internal/clock"
)

func waitForSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("socket %s did not appear", path)
}

func TestServeUnixPeerCredAllowsSameUID(t *testing.T) {
	if !PeerCredSupported() {
		t.Fatal("PeerCredSupported() = false on Linux")
	}
	socket := filepath.Join(t.TempDir(), "cambium.sock")
	ctrl := testController(t, clock.NewFake(time.Unix(6000, 0)), 0)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- ServeUnix(ctx, socket, uint32(os.Getuid()), ctrl) }()
	waitForSocket(t, socket)

	conn, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer func() { _ = conn.Close() }()
	rpcCtx, rpcCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rpcCancel()
	reply, err := cambiumv1.NewCambiumClient(conn).GrantLease(rpcCtx, &cambiumv1.LeaseRequest{
		SandboxId: 4, ExecutorId: 1, TtlNanos: int64(5 * time.Second),
	})
	if err != nil {
		t.Fatalf("GrantLease over peer-cred UDS: %v", err)
	}
	if reply.GetEpoch() == 0 {
		t.Fatal("GrantLease returned epoch 0")
	}
	_ = conn.Close()
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ServeUnix returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeUnix did not stop")
	}
}

func TestServeUnixRejectsForeignUID(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "cambium-deny.sock")
	ctrl := testController(t, clock.NewFake(time.Unix(7000, 0)), 0)
	deniedUID := uint32(os.Getuid()) + 1
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- ServeUnix(ctx, socket, deniedUID, ctrl) }()
	waitForSocket(t, socket)

	conn, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer func() { _ = conn.Close() }()
	rpcCtx, rpcCancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer rpcCancel()
	if _, err := cambiumv1.NewCambiumClient(conn).GrantLease(rpcCtx, &cambiumv1.LeaseRequest{SandboxId: 4, ExecutorId: 1}); err == nil {
		t.Fatal("peer-cred check accepted a foreign uid")
	}
	_ = conn.Close()
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ServeUnix returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeUnix did not stop")
	}
}
