//go:build !linux

package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/elcoosp/cambium/internal/clock"
)

func TestServeUnixSkippedOffLinux(t *testing.T) {
	t.Log("SO_PEERCRED Unix-socket authentication is Linux-only; this platform uses mutual TLS")
	if PeerCredSupported() {
		t.Fatal("PeerCredSupported() = true off Linux")
	}
	ctrl := testController(t, clock.NewFake(time.Unix(8000, 0)), 0)
	err := ServeUnix(context.Background(), t.TempDir()+"/sock", 0, ctrl)
	if !errors.Is(err, ErrPeerCredUnsupported) {
		t.Fatalf("ServeUnix = %v, want ErrPeerCredUnsupported", err)
	}
}
