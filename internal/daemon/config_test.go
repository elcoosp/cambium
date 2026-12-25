package daemon

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTemp(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func tlsYAML(t *testing.T, dir string) string {
	t.Helper()
	cert := writeTemp(t, dir, "server.crt", "cert")
	key := writeTemp(t, dir, "server.key", "key")
	ca := writeTemp(t, dir, "ca.crt", "ca")
	return "transport:\n" +
		"  listen: 127.0.0.1:7443\n" +
		"  tls:\n" +
		"    cert: " + cert + "\n" +
		"    key: " + key + "\n" +
		"    client_ca: " + ca + "\n"
}

func TestParseValidTCPConfig(t *testing.T) {
	dir := t.TempDir()
	doc := tlsYAML(t, dir) +
		"lease_duration: 45s\n" +
		"drain_timeout: 20s\n" +
		"log:\n  level: debug\n  format: text\n" +
		"health:\n  listen: 127.0.0.1:9090\n" +
		"controller:\n  id: 7\n  max_placement_records: 64\n"
	cfg, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Transport.Listen != "127.0.0.1:7443" {
		t.Fatalf("listen = %q", cfg.Transport.Listen)
	}
	if cfg.LeaseDuration.Std() != 45*time.Second {
		t.Fatalf("lease_duration = %v", cfg.LeaseDuration.Std())
	}
	if cfg.DrainTimeout.Std() != 20*time.Second {
		t.Fatalf("drain_timeout = %v", cfg.DrainTimeout.Std())
	}
	if cfg.Transport.TLS.ReloadInterval.Std() != DefaultReloadEvery {
		t.Fatalf("reload_interval = %v, want default %v", cfg.Transport.TLS.ReloadInterval.Std(), DefaultReloadEvery)
	}
	if cfg.Log.Level != "debug" || cfg.Log.Format != "text" {
		t.Fatalf("log = %+v", cfg.Log)
	}
	if cfg.Health.Listen != "127.0.0.1:9090" {
		t.Fatalf("health.listen = %q", cfg.Health.Listen)
	}
	if cfg.Controller.ID != 7 || cfg.Controller.MaxPlacementRecords != 64 {
		t.Fatalf("controller = %+v", cfg.Controller)
	}
}

func TestParseValidUnixConfig(t *testing.T) {
	cfg, err := Parse([]byte("transport:\n  unix_socket: /run/cambium/controller.sock\n  allowed_uid: 1000\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Transport.UnixSocket != "/run/cambium/controller.sock" {
		t.Fatalf("unix_socket = %q", cfg.Transport.UnixSocket)
	}
	if cfg.Transport.EffectiveUID() != 1000 {
		t.Fatalf("allowed uid = %d", cfg.Transport.EffectiveUID())
	}
	if cfg.Controller.ID != 1 || cfg.Controller.MaxPlacementRecords != 1024 {
		t.Fatalf("defaults not applied: %+v", cfg.Controller)
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	_, err := Parse([]byte("transport:\n  unix_socket: /tmp/c.sock\nunknown_field: true\n"))
	if err == nil || !strings.Contains(err.Error(), "unknown_field") {
		t.Fatalf("Parse unknown field error = %v", err)
	}
	_, err = Parse([]byte("transport:\n  unix_socket: /tmp/c.sock\n  tls:\n    cert_exra: x\n"))
	if err == nil {
		t.Fatal("unknown nested field accepted")
	}
}

func TestParseRejectsBadConfigs(t *testing.T) {
	dir := t.TempDir()
	good := tlsYAML(t, dir)
	emptyFile := writeTemp(t, dir, "empty.crt", "")
	_ = emptyFile
	cases := []struct {
		name string
		doc  string
		want string
	}{
		{"neither address", "log:\n  level: info\n", "exactly one"},
		{"both addresses", good + "  unix_socket: /tmp/c.sock\n", "exactly one"},
		{"missing listen host", "transport:\n  listen: 7443\n", "missing port"},
		{"bad listen port", "transport:\n  listen: 127.0.0.1:notaport\n", "invalid port"},
		{"missing cert", "transport:\n  listen: 127.0.0.1:7443\n  tls:\n    key: /tmp/k\n    client_ca: /tmp/ca\n", "transport.tls.cert is required"},
		{"missing cert path", "transport:\n  listen: 127.0.0.1:7443\n  tls:\n    cert: " + filepath.Join(dir, "nope.crt") + "\n    key: " + filepath.Join(dir, "server.key") + "\n    client_ca: " + filepath.Join(dir, "ca.crt") + "\n", "transport.tls.cert"},
		{"cert is directory", "transport:\n  listen: 127.0.0.1:7443\n  tls:\n    cert: " + dir + "\n    key: " + filepath.Join(dir, "server.key") + "\n    client_ca: " + filepath.Join(dir, "ca.crt") + "\n", "not a regular file"},
		{"zero reload interval", good + "    reload_interval: 0s\n", "reload_interval"},
		{"negative reload interval", good + "    reload_interval: -1s\n", "reload_interval"},
		{"zero lease duration", good + "lease_duration: 0s\n", "lease_duration"},
		{"negative drain timeout", good + "drain_timeout: -1s\n", "drain_timeout"},
		{"bad duration syntax", good + "drain_timeout: fast\n", "invalid duration"},
		{"bad log level", good + "log:\n  level: verbose\n", "log.level"},
		{"bad log format", good + "log:\n  format: xml\n", "log.format"},
		{"bad health listen", good + "health:\n  listen: nowhere\n", "health.listen"},
		{"negative placement records", good + "controller:\n  max_placement_records: -1\n", "max_placement_records"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.doc))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestParseEmptyConfigRejected(t *testing.T) {
	if _, err := Parse(nil); err == nil {
		t.Fatal("empty config accepted")
	}
}

func TestLoadFileReadsAndValidates(t *testing.T) {
	dir := t.TempDir()
	path := writeTemp(t, dir, "cambiumd.yaml", "transport:\n  unix_socket: /run/cambium/controller.sock\n")
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if cfg.Transport.UnixSocket != "/run/cambium/controller.sock" {
		t.Fatalf("unix_socket = %q", cfg.Transport.UnixSocket)
	}
	if _, err := LoadFile(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("missing config file accepted")
	}
}

func TestEffectiveUIDDefaultsToProcessUID(t *testing.T) {
	cfg := TransportConfig{}
	if got, want := cfg.EffectiveUID(), uint32(os.Getuid()); got != want {
		t.Fatalf("EffectiveUID = %d, want %d", got, want)
	}
}

func TestNewLoggerFormatsAndLevels(t *testing.T) {
	var buf bytes.Buffer
	l, err := NewLogger(LogConfig{Level: "warn", Format: "json"}, &buf)
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	l.Info("dropped")
	l.Warn("kept", "k", "v")
	var row map[string]any
	if err := json.Unmarshal(buf.Bytes(), &row); err != nil {
		t.Fatalf("log line is not JSON: %v (%q)", err, buf.String())
	}
	if row["msg"] != "kept" || row["level"] != "WARN" {
		t.Fatalf("log row = %v", row)
	}

	buf.Reset()
	l, err = NewLogger(LogConfig{Level: "info", Format: "text"}, &buf)
	if err != nil {
		t.Fatalf("NewLogger text: %v", err)
	}
	l.Debug("hidden")
	l.Info("visible", "n", 1)
	if strings.Contains(buf.String(), "hidden") || !strings.Contains(buf.String(), "visible") {
		t.Fatalf("text log = %q", buf.String())
	}
	if _, err := NewLogger(LogConfig{Level: "loud", Format: "json"}, &buf); err == nil {
		t.Fatal("bad level accepted")
	}
	if _, err := NewLogger(LogConfig{Level: "info", Format: "yaml"}, &buf); err == nil {
		t.Fatal("bad format accepted")
	}
	_ = slog.LevelInfo
}
