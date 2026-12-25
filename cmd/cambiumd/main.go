// Command cambiumd runs the Cambium gRPC controller daemon.
//
// Transport is authenticated: on Linux a Unix socket with SO_PEERCRED uid
// checks (-unix, -uid), or mutual TLS on any platform (-listen with -cert,
// -key and -client-ca). Unauthenticated placement or lease calls are refused.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/elcoosp/cambium/internal/controller"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cambiumd:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		listenAddr    = flag.String("listen", "", "TCP listen address for mutual TLS")
		certPath      = flag.String("cert", "", "server certificate PEM")
		keyPath       = flag.String("key", "", "server private key PEM")
		clientCAPath  = flag.String("client-ca", "", "client CA bundle PEM")
		unixPath      = flag.String("unix", "", "Unix socket path (Linux, SO_PEERCRED auth)")
		allowedUID    = flag.Uint64("uid", uint64(os.Getuid()), "allowed peer uid for the Unix socket") //nolint:gosec // os.Getuid is non-negative on Unix platforms
		leaseDuration = flag.Duration("lease-duration", 30*time.Second, "default lease TTL")
	)
	flag.Parse()

	if (*listenAddr == "") == (*unixPath == "") {
		return errors.New("exactly one of -listen or -unix is required")
	}
	placer := placement.NewPlacer(1<<30, map[string]int64{placement.StageCompile: 1})
	ctrl, err := controller.New(controller.Options{
		ID:            1,
		LeaseDuration: *leaseDuration,
		Placer:        placer,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	if *unixPath != "" {
		if !controller.PeerCredSupported() {
			return controller.ErrPeerCredUnsupported
		}
		if *allowedUID > math.MaxUint32 {
			return errors.New("-uid exceeds uint32")
		}
		uid := uint32(*allowedUID) //nolint:gosec // bounded by the MaxUint32 check above
		logger.Info("serving controller on unix socket", "path", *unixPath, "uid", uid)
		return controller.ServeUnix(ctx, *unixPath, uid, ctrl)
	}

	if *certPath == "" || *keyPath == "" || *clientCAPath == "" {
		return errors.New("-listen requires -cert, -key and -client-ca (mutual TLS)")
	}
	certPEM, err := os.ReadFile(*certPath) //nolint:gosec // operator-supplied certificate path
	if err != nil {
		return fmt.Errorf("read certificate: %w", err)
	}
	keyPEM, err := os.ReadFile(*keyPath) //nolint:gosec // operator-supplied key path
	if err != nil {
		return fmt.Errorf("read key: %w", err)
	}
	clientCAPEM, err := os.ReadFile(*clientCAPath) //nolint:gosec // operator-supplied CA path
	if err != nil {
		return fmt.Errorf("read client CA: %w", err)
	}
	tlsCfg, err := controller.ServerTLSConfig(certPEM, keyPEM, clientCAPEM)
	if err != nil {
		return err
	}
	lis, err := net.Listen("tcp", *listenAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	logger.Info("serving controller with mutual TLS", "addr", lis.Addr().String())
	return controller.ServeMutualTLS(ctx, lis, ctrl, tlsCfg)
}
