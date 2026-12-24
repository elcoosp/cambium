package controller

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"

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

// ServeMutualTLS serves the controller API on lis with mandatory mutual TLS.
func ServeMutualTLS(ctx context.Context, lis net.Listener, ctrl *Controller, tlsCfg *tls.Config) error {
	srv, err := grpcServerWithTLS(tlsCfg)
	if err != nil {
		return err
	}
	cambiumv1.RegisterCambiumServer(srv, NewServer(ctrl))
	return serveWithShutdown(ctx, srv, lis)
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

func serveWithShutdown(ctx context.Context, srv *grpc.Server, lis net.Listener) error {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			srv.GracefulStop()
		case <-done:
		}
	}()
	err := srv.Serve(lis)
	close(done)
	if errors.Is(err, grpc.ErrServerStopped) {
		return nil
	}
	return err
}
