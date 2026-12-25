// Command cambiumd runs the Cambium gRPC controller daemon.
//
// Transport is authenticated: on Linux a Unix socket with SO_PEERCRED uid
// checks (transport.unix_socket), or mutual TLS on any platform
// (transport.listen with transport.tls). Unauthenticated placement or lease
// calls are refused.
//
// Configuration can come from a strict YAML file (-config); explicitly set
// flags override file values. The daemon logs structured JSON or text,
// exposes readiness (gRPC health and optional HTTP /readyz) and drains
// in-flight RPCs for drain_timeout during shutdown.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/elcoosp/cambium/internal/controller"
	"github.com/elcoosp/cambium/internal/daemon"
	"github.com/elcoosp/cambium/pkg/cambium/v1/placement"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cambiumd:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		configPath   = flag.String("config", "", "YAML config file; explicit flags override file values")
		listenAddr   = flag.String("listen", "", "TCP listen address for mutual TLS")
		certPath     = flag.String("cert", "", "server certificate PEM")
		keyPath      = flag.String("key", "", "server private key PEM")
		clientCAPath = flag.String("client-ca", "", "client CA bundle PEM")
		unixPath     = flag.String("unix", "", "Unix socket path (Linux, SO_PEERCRED auth)")
		// #nosec G115 -- os.Getuid is non-negative on Unix platforms
		allowedUID    = flag.Uint64("uid", uint64(os.Getuid()), "allowed peer uid for the Unix socket")
		leaseDuration = flag.Duration("lease-duration", daemon.DefaultLeaseDuration, "default lease TTL")
		drainTimeout  = flag.Duration("drain-timeout", daemon.DefaultDrainTimeout, "time in-flight RPCs may finish during shutdown")
		logLevel      = flag.String("log-level", daemon.DefaultLogLevel, "log level: debug, info, warn or error")
		logFormat     = flag.String("log-format", daemon.DefaultLogFormat, "log format: json or text")
		healthListen  = flag.String("health-listen", "", "HTTP address for /healthz and /readyz (empty disables)")
	)
	flag.Parse()

	cfg := daemon.DefaultConfig()
	if *configPath != "" {
		loaded, err := daemon.LoadFile(*configPath)
		if err != nil {
			return err
		}
		cfg = loaded
	}
	var flagErr error
	flag.Visit(func(f *flag.Flag) {
		if flagErr != nil {
			return
		}
		switch f.Name {
		case "listen":
			cfg.Transport.Listen = *listenAddr
		case "cert":
			cfg.Transport.TLS.Cert = *certPath
		case "key":
			cfg.Transport.TLS.Key = *keyPath
		case "client-ca":
			cfg.Transport.TLS.ClientCA = *clientCAPath
		case "unix":
			cfg.Transport.UnixSocket = *unixPath
		case "uid":
			if *allowedUID > math.MaxUint32 {
				flagErr = errors.New("-uid exceeds uint32")
				return
			}
			uid := uint32(*allowedUID) //nolint:gosec // bounded by the MaxUint32 check above
			cfg.Transport.AllowedUID = &uid
		case "lease-duration":
			cfg.LeaseDuration = daemon.Duration(*leaseDuration)
		case "drain-timeout":
			cfg.DrainTimeout = daemon.Duration(*drainTimeout)
		case "log-level":
			cfg.Log.Level = *logLevel
		case "log-format":
			cfg.Log.Format = *logFormat
		case "health-listen":
			cfg.Health.Listen = *healthListen
		}
	})
	if flagErr != nil {
		return flagErr
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	logger, err := daemon.NewLogger(cfg.Log, os.Stderr)
	if err != nil {
		return err
	}

	placer := placement.NewPlacer(1<<30, map[string]int64{placement.StageCompile: 1})
	ctrl, err := controller.New(controller.Options{
		ID:                  cfg.Controller.ID,
		LeaseDuration:       cfg.LeaseDuration.Std(),
		Placer:              placer,
		MaxPlacementRecords: cfg.Controller.MaxPlacementRecords,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	health := controller.NewHealth()
	watchCtx, stopWatchers := context.WithCancel(ctx)
	defer stopWatchers()
	g, gctx := errgroup.WithContext(watchCtx)

	var healthSrv *http.Server
	if cfg.Health.Listen != "" {
		hlis, err := net.Listen("tcp", cfg.Health.Listen)
		if err != nil {
			return fmt.Errorf("health listen: %w", err)
		}
		mux := http.NewServeMux()
		mux.Handle("/", health.HTTPHandler())
		healthSrv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		g.Go(func() error {
			if err := healthSrv.Serve(hlis); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return fmt.Errorf("health server: %w", err)
			}
			return nil
		})
		logger.Info("health endpoint listening", "addr", hlis.Addr().String())
	}

	opts := controller.ServerOptions{
		DrainTimeout: cfg.DrainTimeout.Std(),
		Logger:       logger,
		Health:       health,
	}
	logger.Info("starting cambiumd", "version", version)

	var serveErr error
	if cfg.Transport.UnixSocket != "" {
		if !controller.PeerCredSupported() {
			serveErr = controller.ErrPeerCredUnsupported
		} else {
			uid := cfg.Transport.EffectiveUID()
			logger.Info("serving controller on unix socket", "path", cfg.Transport.UnixSocket, "uid", uid)
			serveErr = controller.ServeUnixWithOptions(ctx, cfg.Transport.UnixSocket, uid, ctrl, opts)
		}
	} else {
		serveErr = serveTLS(ctx, gctx, g, cfg, ctrl, logger, opts)
	}

	if healthSrv != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = healthSrv.Shutdown(shutCtx)
		cancel()
	}
	stopWatchers()
	groupErr := g.Wait()
	if serveErr != nil {
		return serveErr
	}
	return groupErr
}

func serveTLS(ctx, watchCtx context.Context, g *errgroup.Group, cfg daemon.Config, ctrl *controller.Controller, logger *slog.Logger, opts controller.ServerOptions) error {
	rel, err := controller.NewReloadableServerTLS(controller.ServerCertFiles{
		Cert:     cfg.Transport.TLS.Cert,
		Key:      cfg.Transport.TLS.Key,
		ClientCA: cfg.Transport.TLS.ClientCA,
	}, cfg.Transport.TLS.ReloadInterval.Std(), logger)
	if err != nil {
		return err
	}
	lis, err := net.Listen("tcp", cfg.Transport.Listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	g.Go(func() error { return rel.Watch(watchCtx) })
	logger.Info("serving controller with mutual TLS", "addr", lis.Addr().String(), "drain_timeout", cfg.DrainTimeout.Std().String())
	return controller.ServeMutualTLSWithOptions(ctx, lis, ctrl, rel.TLSConfig(), opts)
}
