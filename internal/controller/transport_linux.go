//go:build linux

package controller

import (
	"context"
	"fmt"
	"net"
	"os"
	"syscall"

	"google.golang.org/grpc"

	cambiumv1 "github.com/elcoosp/cambium/api/cambium/v1"
)

// PeerCredSupported reports whether Unix peer-credential authentication is
// available on this platform.
func PeerCredSupported() bool { return true }

// ServeUnix serves the controller API on a Unix domain socket, accepting only
// connections whose SO_PEERCRED uid equals allowedUID, with default shutdown
// options. No unauthenticated placement or lease call reaches the service.
func ServeUnix(ctx context.Context, socketPath string, allowedUID uint32, ctrl *Controller) error {
	return ServeUnixWithOptions(ctx, socketPath, allowedUID, ctrl, ServerOptions{})
}

// ServeUnixWithOptions is ServeUnix with configurable drain, logger and
// health reporting.
func ServeUnixWithOptions(ctx context.Context, socketPath string, allowedUID uint32, ctrl *Controller, opts ServerOptions) error {
	if err := os.Remove(socketPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("controller: remove stale socket: %w", err)
	}
	lis, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("controller: listen unix: %w", err)
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = lis.Close()
		return fmt.Errorf("controller: chmod socket: %w", err)
	}
	defer func() { _ = os.Remove(socketPath) }()

	opts = opts.withDefaults()
	authLis := &peerCredListener{Listener: lis, uid: allowedUID}
	srv := grpc.NewServer(serverOptions()...)
	opts.Health.register(srv)
	cambiumv1.RegisterCambiumServer(srv, NewServer(ctrl))
	return serveWithShutdown(ctx, srv, authLis, opts)
}

type peerCredListener struct {
	net.Listener
	uid uint32
}

func (l *peerCredListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uc, ok := conn.(*net.UnixConn)
		if !ok {
			_ = conn.Close()
			continue
		}
		raw, err := uc.SyscallConn()
		if err == nil {
			var cred *syscall.Ucred
			var sockErr error
			ctrlErr := raw.Control(func(fd uintptr) {
				cred, sockErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
			})
			if ctrlErr == nil && sockErr == nil && cred != nil && cred.Uid == l.uid {
				return conn, nil
			}
		}
		_ = conn.Close()
	}
}
