//go:build !linux

package controller

import "context"

// PeerCredSupported reports whether Unix peer-credential authentication is
// available on this platform. Off Linux it is not; use mutual TLS instead.
func PeerCredSupported() bool { return false }

// ServeUnix is unsupported off Linux: SO_PEERCRED is a Linux facility. Use
// ServeMutualTLS on other platforms.
func ServeUnix(_ context.Context, _ string, _ uint32, _ *Controller) error {
	return ErrPeerCredUnsupported
}

// ServeUnixWithOptions is unsupported off Linux, like ServeUnix.
func ServeUnixWithOptions(_ context.Context, _ string, _ uint32, _ *Controller, _ ServerOptions) error {
	return ErrPeerCredUnsupported
}
