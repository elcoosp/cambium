package controller

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	cambiumv1 "github.com/elcoosp/cambium/api/cambium/v1"
)

// ErrPeerCredUnsupported reports that Unix peer-credential authentication is
// not available on this platform; use mTLS instead.
var ErrPeerCredUnsupported = errors.New("controller: unix peer credentials require Linux; use mTLS")

// MaxMessageBytes bounds every gRPC request and response accepted or sent by
// the controller server, so a single call cannot force unbounded allocation.
const MaxMessageBytes = 8 << 20

// DefaultDrainTimeout is how long in-flight RPCs may finish after shutdown
// starts before the server cancels them.
const DefaultDrainTimeout = 15 * time.Second

// ServerOptions configures serving, health reporting and graceful shutdown.
type ServerOptions struct {
	// DrainTimeout bounds how long GracefulStop waits before in-flight RPCs
	// are cancelled. Zero uses DefaultDrainTimeout.
	DrainTimeout time.Duration
	// Logger receives lifecycle events. Nil discards them.
	Logger *slog.Logger
	// Health reports readiness. Nil creates a private instance that is marked
	// ready on serve and not ready when draining.
	Health *Health
}

func (o ServerOptions) withDefaults() ServerOptions {
	if o.DrainTimeout <= 0 {
		o.DrainTimeout = DefaultDrainTimeout
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Health == nil {
		o.Health = NewHealth()
	}
	return o
}

func serverOptions() []grpc.ServerOption {
	return []grpc.ServerOption{
		grpc.MaxRecvMsgSize(MaxMessageBytes),
		grpc.MaxSendMsgSize(MaxMessageBytes),
	}
}

// ServerTLSConfig builds a server TLS config that requires and verifies client
// certificates (mutual TLS).
func ServerTLSConfig(certPEM, keyPEM, clientCAPEM []byte) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("controller: server key pair: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(clientCAPEM) {
		return nil, errors.New("controller: no client CA certificates parsed")
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}, nil
}

// ClientTLSConfig builds a client TLS config presenting certPEM/keyPEM and
// verifying servers against serverCAPEM.
func ClientTLSConfig(certPEM, keyPEM, serverCAPEM []byte, serverName string) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("controller: client key pair: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(serverCAPEM) {
		return nil, errors.New("controller: no server CA certificates parsed")
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		ServerName:   serverName,
	}, nil
}

func grpcServerWithTLS(tlsCfg *tls.Config) (*grpc.Server, error) {
	if tlsCfg == nil || len(tlsCfg.Certificates) == 0 {
		return nil, errors.New("controller: TLS server cert required")
	}
	if tlsCfg.ClientAuth != tls.RequireAndVerifyClientCert {
		return nil, errors.New("controller: mTLS must require client certificates")
	}
	return grpc.NewServer(append(serverOptions(), grpc.Creds(credentials.NewTLS(tlsCfg)))...), nil
}

// ServeMutualTLS serves the controller API on lis with mandatory mutual TLS
// and default shutdown options.
func ServeMutualTLS(ctx context.Context, lis net.Listener, ctrl *Controller, tlsCfg *tls.Config) error {
	return ServeMutualTLSWithOptions(ctx, lis, ctrl, tlsCfg, ServerOptions{})
}

// ServeMutualTLSWithOptions serves the controller API on lis with mandatory
// mutual TLS, registers the gRPC health service, and drains in-flight RPCs
// for up to opts.DrainTimeout before cancelling them.
func ServeMutualTLSWithOptions(ctx context.Context, lis net.Listener, ctrl *Controller, tlsCfg *tls.Config, opts ServerOptions) error {
	srv, err := grpcServerWithTLS(tlsCfg)
	if err != nil {
		return err
	}
	opts = opts.withDefaults()
	opts.Health.register(srv)
	cambiumv1.RegisterCambiumServer(srv, NewServer(ctrl))
	return serveWithShutdown(ctx, srv, lis, opts)
}

// DialMutualTLS creates a mutual-TLS gRPC client connection to addr.
func DialMutualTLS(addr string, tlsCfg *tls.Config) (*grpc.ClientConn, error) {
	if tlsCfg == nil || len(tlsCfg.Certificates) == 0 {
		return nil, errors.New("controller: client certificate required")
	}
	if tlsCfg.RootCAs == nil {
		return nil, errors.New("controller: client root CAs required")
	}
	return grpc.NewClient("passthrough:///"+addr,
		grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(MaxMessageBytes), grpc.MaxCallSendMsgSize(MaxMessageBytes)))
}

func serveWithShutdown(ctx context.Context, srv *grpc.Server, lis net.Listener, opts ServerOptions) error {
	opts = opts.withDefaults()
	opts.Health.SetReady(true)
	done := make(chan struct{})
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		select {
		case <-ctx.Done():
			opts.Health.SetReady(false)
			opts.Logger.Info("draining controller server", "drain_timeout", opts.DrainTimeout.String())
			drained := make(chan struct{})
			go func() {
				srv.GracefulStop()
				close(drained)
			}()
			timer := time.NewTimer(opts.DrainTimeout)
			defer timer.Stop()
			select {
			case <-drained:
				opts.Logger.Info("controller server drained")
			case <-timer.C:
				opts.Logger.Warn("drain timeout exceeded; cancelling in-flight RPCs")
				srv.Stop()
				<-drained
			}
		case <-done:
		}
	}()
	err := srv.Serve(lis)
	close(done)
	<-shutdownDone
	if errors.Is(err, grpc.ErrServerStopped) {
		return nil
	}
	return err
}
