// Package daemon holds the cambiumd configuration schema, validation and
// logger construction. It deliberately contains no server logic so the schema
// can be tested without binding sockets.
package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/elcoosp/cambium/internal/controller"
)

// Defaults applied before decoding a config file.
const (
	DefaultLeaseDuration = 30 * time.Second
	DefaultDrainTimeout  = 15 * time.Second
	DefaultReloadEvery   = 5 * time.Second
	DefaultLogLevel      = "info"
	DefaultLogFormat     = "json"
)

// Duration is a YAML duration such as "30s" or "1m".
type Duration time.Duration

// Std returns the standard library duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

// UnmarshalYAML parses a Go duration string.
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("duration must be a scalar string, got %s", node.Tag)
	}
	v, err := time.ParseDuration(node.Value)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", node.Value, err)
	}
	*d = Duration(v)
	return nil
}

// MarshalYAML renders the duration as a Go duration string.
func (d Duration) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

// Config is the cambiumd configuration file schema.
type Config struct {
	Transport     TransportConfig  `yaml:"transport"`
	LeaseDuration Duration         `yaml:"lease_duration"`
	DrainTimeout  Duration         `yaml:"drain_timeout"`
	Log           LogConfig        `yaml:"log"`
	Health        HealthConfig     `yaml:"health"`
	Controller    ControllerConfig `yaml:"controller"`
}

// TransportConfig selects the listener and its authentication.
type TransportConfig struct {
	// Listen is the mutual-TLS TCP address. Mutually exclusive with UnixSocket.
	Listen string `yaml:"listen"`
	// UnixSocket is the Linux SO_PEERCRED Unix socket path.
	UnixSocket string `yaml:"unix_socket"`
	// AllowedUID is the peer uid accepted on the Unix socket. Nil uses the
	// daemon process uid.
	AllowedUID *uint32   `yaml:"allowed_uid"`
	TLS        TLSConfig `yaml:"tls"`
}

// EffectiveUID returns the uid accepted on the Unix socket.
func (t TransportConfig) EffectiveUID() uint32 {
	if t.AllowedUID != nil {
		return *t.AllowedUID
	}
	// #nosec G115 -- os.Getuid is non-negative on Unix platforms
	return uint32(os.Getuid())
}

// TLSConfig names the PEM files used by the mutual-TLS listener.
type TLSConfig struct {
	Cert           string   `yaml:"cert"`
	Key            string   `yaml:"key"`
	ClientCA       string   `yaml:"client_ca"`
	ReloadInterval Duration `yaml:"reload_interval"`
}

// LogConfig configures the structured logger.
type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// HealthConfig configures the optional HTTP health endpoint.
type HealthConfig struct {
	// Listen is the HTTP address for /healthz and /readyz. Empty disables it.
	Listen string `yaml:"listen"`
}

// ControllerConfig configures the controller instance.
type ControllerConfig struct {
	ID                  uint32 `yaml:"id"`
	MaxPlacementRecords int    `yaml:"max_placement_records"`
}

// DefaultConfig returns the defaults used when a field is omitted.
func DefaultConfig() Config {
	return Config{
		LeaseDuration: Duration(DefaultLeaseDuration),
		DrainTimeout:  Duration(DefaultDrainTimeout),
		Log: LogConfig{
			Level:  DefaultLogLevel,
			Format: DefaultLogFormat,
		},
		Controller: ControllerConfig{
			ID:                  1,
			MaxPlacementRecords: controller.DefaultMaxPlacementRecords,
		},
		Transport: TransportConfig{
			TLS: TLSConfig{ReloadInterval: Duration(DefaultReloadEvery)},
		},
	}
}

// LoadFile decodes and validates a YAML config file. Unknown fields are
// rejected.
func LoadFile(path string) (Config, error) {
	// #nosec G304 -- operator-supplied config path
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: read %q: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("config: %s: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes and validates a YAML config document. Unknown fields are
// rejected.
func Parse(data []byte) (Config, error) {
	cfg := DefaultConfig()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, errors.New("empty config")
		}
		return Config{}, fmt.Errorf("decode: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks the config for missing addresses, unreadable certificate
// files, non-positive timeouts and unsupported log settings.
func (c Config) Validate() error {
	hasListen := c.Transport.Listen != ""
	hasUnix := c.Transport.UnixSocket != ""
	if hasListen == hasUnix {
		return errors.New("config: exactly one of transport.listen or transport.unix_socket is required")
	}
	if hasListen {
		if err := validateHostPort("transport.listen", c.Transport.Listen); err != nil {
			return err
		}
		for _, p := range []struct{ name, path string }{
			{"transport.tls.cert", c.Transport.TLS.Cert},
			{"transport.tls.key", c.Transport.TLS.Key},
			{"transport.tls.client_ca", c.Transport.TLS.ClientCA},
		} {
			if p.path == "" {
				return fmt.Errorf("config: %s is required with transport.listen", p.name)
			}
			if err := checkReadableFile(p.name, p.path); err != nil {
				return err
			}
		}
		if c.Transport.TLS.ReloadInterval.Std() <= 0 {
			return errors.New("config: transport.tls.reload_interval must be positive")
		}
	}
	if c.LeaseDuration.Std() <= 0 {
		return errors.New("config: lease_duration must be positive")
	}
	if c.DrainTimeout.Std() <= 0 {
		return errors.New("config: drain_timeout must be positive")
	}
	if _, err := ParseLevel(c.Log.Level); err != nil {
		return fmt.Errorf("config: log.level: %w", err)
	}
	if c.Log.Format != "json" && c.Log.Format != "text" {
		return fmt.Errorf("config: log.format must be json or text, got %q", c.Log.Format)
	}
	if c.Health.Listen != "" {
		if err := validateHostPort("health.listen", c.Health.Listen); err != nil {
			return err
		}
	}
	if c.Controller.MaxPlacementRecords < 0 {
		return errors.New("config: controller.max_placement_records must not be negative")
	}
	return nil
}

func validateHostPort(field, addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("config: %s %q: %w", field, addr, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("config: %s %q has an invalid port", field, addr)
	}
	return nil
}

func checkReadableFile(field, path string) error {
	// #nosec G304 -- operator-supplied certificate path
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("config: %s %q: %w", field, path, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("config: %s %q: %w", field, path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("config: %s %q is not a regular file", field, path)
	}
	return nil
}

// ParseLevel parses a slog level name.
func ParseLevel(level string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("unsupported level %q (use debug, info, warn or error)", level)
	}
}

// NewLogger builds a structured logger from the config.
func NewLogger(cfg LogConfig, w io.Writer) (*slog.Logger, error) {
	level, err := ParseLevel(cfg.Level)
	if err != nil {
		return nil, err
	}
	opts := &slog.HandlerOptions{Level: level}
	switch cfg.Format {
	case "json":
		return slog.New(slog.NewJSONHandler(w, opts)), nil
	case "text":
		return slog.New(slog.NewTextHandler(w, opts)), nil
	default:
		return nil, fmt.Errorf("unsupported format %q (use json or text)", cfg.Format)
	}
}
