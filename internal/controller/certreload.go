package controller

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// ServerCertFiles names the PEM files loaded by ReloadableServerTLS.
type ServerCertFiles struct {
	Cert     string
	Key      string
	ClientCA string
}

// ClientCertFiles names the PEM files loaded by ReloadableClientTLS.
type ClientCertFiles struct {
	Cert     string
	Key      string
	ServerCA string
}

type serverMaterial struct {
	cert      tls.Certificate
	clientCAs *x509.CertPool
	digest    [32]byte
}

type clientMaterial struct {
	cert   tls.Certificate
	roots  *x509.CertPool
	digest [32]byte
}

// ReloadableServerTLS serves a server certificate and client CA bundle that
// can be replaced without restarting the listener. New TLS handshakes use the
// latest successfully parsed material; existing connections keep the material
// they negotiated with. All methods are safe for concurrent use.
type ReloadableServerTLS struct {
	files    ServerCertFiles
	interval time.Duration
	logger   *slog.Logger
	snap     atomic.Pointer[serverMaterial]
}

// NewReloadableServerTLS loads the initial material and returns a reloader.
// interval is the polling period used by Watch; non-positive values use 5s.
func NewReloadableServerTLS(files ServerCertFiles, interval time.Duration, logger *slog.Logger) (*ReloadableServerTLS, error) {
	if files.Cert == "" || files.Key == "" || files.ClientCA == "" {
		return nil, errors.New("controller: cert, key and client CA paths are required")
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	r := &ReloadableServerTLS{files: files, interval: interval, logger: logger}
	if err := r.Reload(); err != nil {
		return nil, err
	}
	return r, nil
}

// Reload re-reads and parses the certificate, key and client CA files. On any
// error the previous material stays active and the error is returned.
func (r *ReloadableServerTLS) Reload() error {
	certPEM, keyPEM, caPEM, digest, err := readServerFiles(r.files)
	if err != nil {
		return fmt.Errorf("controller: reload server TLS: %w", err)
	}
	return r.install(certPEM, keyPEM, caPEM, digest)
}

func (r *ReloadableServerTLS) install(certPEM, keyPEM, caPEM []byte, digest [32]byte) error {
	cfg, err := ServerTLSConfig(certPEM, keyPEM, caPEM)
	if err != nil {
		return fmt.Errorf("controller: reload server TLS: %w", err)
	}
	sm := &serverMaterial{cert: cfg.Certificates[0], clientCAs: cfg.ClientCAs, digest: digest}
	if prev := r.snap.Swap(sm); prev != nil {
		r.logger.Info("reloaded server TLS material", "cert", r.files.Cert, "client_ca", r.files.ClientCA)
	}
	return nil
}

// Watch polls the files until ctx is cancelled and reloads them when their
// contents change. Failed reloads keep the previous material and are logged.
func (r *ReloadableServerTLS) Watch(ctx context.Context) error {
	return watchTLSFiles(ctx, r.interval, r.logger, "server",
		func() ([32]byte, error) {
			_, _, _, digest, err := readServerFiles(r.files)
			return digest, err
		},
		r.Reload)
}

// TLSConfig returns a server tls.Config that selects the current material on
// every new handshake. The returned config must be passed to ServeMutualTLS;
// the initial values keep it usable for callers that inspect it before the
// first handshake.
func (r *ReloadableServerTLS) TLSConfig() *tls.Config {
	cur := r.snap.Load()
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cur.cert},
		ClientCAs:    cur.clientCAs,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}
	cfg.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		next := r.snap.Load()
		if next == nil {
			return nil, errors.New("controller: no TLS material loaded")
		}
		return &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{next.cert},
			ClientCAs:    next.clientCAs,
			ClientAuth:   tls.RequireAndVerifyClientCert,
		}, nil
	}
	return cfg
}

// ReloadableClientTLS holds a client certificate/key and server CA bundle that
// can be replaced without dialing a new client. Existing connections keep
// their negotiated state; new connections use the latest material.
type ReloadableClientTLS struct {
	files    ClientCertFiles
	interval time.Duration
	logger   *slog.Logger
	snap     atomic.Pointer[clientMaterial]
}

// NewReloadableClientTLS loads the initial client material.
func NewReloadableClientTLS(files ClientCertFiles, interval time.Duration, logger *slog.Logger) (*ReloadableClientTLS, error) {
	if files.Cert == "" || files.Key == "" || files.ServerCA == "" {
		return nil, errors.New("controller: client cert, key and server CA paths are required")
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	r := &ReloadableClientTLS{files: files, interval: interval, logger: logger}
	if err := r.Reload(); err != nil {
		return nil, err
	}
	return r, nil
}

// Reload re-reads and parses the client certificate, key and server CA files.
func (r *ReloadableClientTLS) Reload() error {
	certPEM, keyPEM, caPEM, digest, err := readClientFiles(r.files)
	if err != nil {
		return fmt.Errorf("controller: reload client TLS: %w", err)
	}
	return r.install(certPEM, keyPEM, caPEM, digest)
}

func (r *ReloadableClientTLS) install(certPEM, keyPEM, caPEM []byte, digest [32]byte) error {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return fmt.Errorf("controller: reload client TLS: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return errors.New("controller: reload client TLS: no server CA certificates parsed")
	}
	cm := &clientMaterial{cert: cert, roots: roots, digest: digest}
	if prev := r.snap.Swap(cm); prev != nil {
		r.logger.Info("reloaded client TLS material", "cert", r.files.Cert, "server_ca", r.files.ServerCA)
	}
	return nil
}

// Watch polls the files until ctx is cancelled and reloads them when their
// contents change.
func (r *ReloadableClientTLS) Watch(ctx context.Context) error {
	return watchTLSFiles(ctx, r.interval, r.logger, "client",
		func() ([32]byte, error) {
			_, _, _, digest, err := readClientFiles(r.files)
			return digest, err
		},
		r.Reload)
}

func (r *ReloadableClientTLS) config(serverName string) (*tls.Config, error) {
	cur := r.snap.Load()
	if cur == nil {
		return nil, errors.New("controller: no client TLS material loaded")
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cur.cert},
		RootCAs:      cur.roots,
		ServerName:   serverName,
	}, nil
}

// TLSConfig returns a client tls.Config snapshot of the current material. Use
// DialReloadableMutualTLS to rotate client material between connections.
func (r *ReloadableClientTLS) TLSConfig(serverName string) (*tls.Config, error) {
	return r.config(serverName)
}

type reloadableClientCreds struct {
	r          *ReloadableClientTLS
	serverName string
}

func (c *reloadableClientCreds) ClientHandshake(ctx context.Context, authority string, rawConn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	cfg, err := c.r.config(c.serverName)
	if err != nil {
		return nil, nil, err
	}
	return credentials.NewTLS(cfg).ClientHandshake(ctx, authority, rawConn)
}

func (c *reloadableClientCreds) ServerHandshake(net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return nil, nil, errors.New("controller: reloadable client credentials are client-only")
}

func (c *reloadableClientCreds) Info() credentials.ProtocolInfo {
	return credentials.ProtocolInfo{SecurityProtocol: "tls"}
}

func (c *reloadableClientCreds) Clone() credentials.TransportCredentials {
	cp := *c
	return &cp
}

// OverrideServerName is a no-op: the server name is fixed when the dialer is
// created so gRPC cannot replace it with the dial target.
func (c *reloadableClientCreds) OverrideServerName(string) error { return nil }

// DialReloadableMutualTLS creates a mutual-TLS gRPC client that loads the
// latest client certificate and server CA for every new connection.
func DialReloadableMutualTLS(addr string, r *ReloadableClientTLS, serverName string) (*grpc.ClientConn, error) {
	if r == nil {
		return nil, errors.New("controller: reloadable client TLS required")
	}
	if _, err := r.config(serverName); err != nil {
		return nil, err
	}
	return grpc.NewClient("passthrough:///"+addr,
		grpc.WithTransportCredentials(&reloadableClientCreds{r: r, serverName: serverName}),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(MaxMessageBytes), grpc.MaxCallSendMsgSize(MaxMessageBytes)))
}

func readServerFiles(f ServerCertFiles) (certPEM, keyPEM, caPEM []byte, digest [32]byte, err error) {
	certPEM, err = os.ReadFile(f.Cert) //nolint:gosec // operator-supplied certificate path
	if err != nil {
		return nil, nil, nil, digest, fmt.Errorf("read cert: %w", err)
	}
	keyPEM, err = os.ReadFile(f.Key) //nolint:gosec // operator-supplied key path
	if err != nil {
		return nil, nil, nil, digest, fmt.Errorf("read key: %w", err)
	}
	caPEM, err = os.ReadFile(f.ClientCA) //nolint:gosec // operator-supplied CA path
	if err != nil {
		return nil, nil, nil, digest, fmt.Errorf("read client CA: %w", err)
	}
	return certPEM, keyPEM, caPEM, digestOf(certPEM, keyPEM, caPEM), nil
}

func readClientFiles(f ClientCertFiles) (certPEM, keyPEM, caPEM []byte, digest [32]byte, err error) {
	certPEM, err = os.ReadFile(f.Cert) //nolint:gosec // operator-supplied certificate path
	if err != nil {
		return nil, nil, nil, digest, fmt.Errorf("read cert: %w", err)
	}
	keyPEM, err = os.ReadFile(f.Key) //nolint:gosec // operator-supplied key path
	if err != nil {
		return nil, nil, nil, digest, fmt.Errorf("read key: %w", err)
	}
	caPEM, err = os.ReadFile(f.ServerCA) //nolint:gosec // operator-supplied CA path
	if err != nil {
		return nil, nil, nil, digest, fmt.Errorf("read server CA: %w", err)
	}
	return certPEM, keyPEM, caPEM, digestOf(certPEM, keyPEM, caPEM), nil
}

func digestOf(parts ...[]byte) [32]byte {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func watchTLSFiles(ctx context.Context, interval time.Duration, logger *slog.Logger, name string, read func() ([32]byte, error), reload func() error) error {
	last, err := read()
	lastErr := ""
	if err != nil {
		lastErr = err.Error()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			digest, err := read()
			if err != nil {
				if msg := err.Error(); msg != lastErr {
					lastErr = msg
					logger.Error(name+" TLS files unreadable; keeping previous material", "error", err)
				}
				continue
			}
			lastErr = ""
			if digest == last {
				continue
			}
			last = digest
			if err := reload(); err != nil {
				logger.Error(name+" TLS reload failed; keeping previous material", "error", err)
			}
		}
	}
}
