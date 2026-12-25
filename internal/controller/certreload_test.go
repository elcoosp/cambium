package controller

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"

	cambiumv1 "github.com/elcoosp/cambium/api/cambium/v1"
	"github.com/elcoosp/cambium/internal/clock"
)

func parseCert(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("no PEM block")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	return cert
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func installServerPKI(t *testing.T, dir string, pki testPKI) ServerCertFiles {
	t.Helper()
	files := ServerCertFiles{
		Cert:     filepath.Join(dir, "server.crt"),
		Key:      filepath.Join(dir, "server.key"),
		ClientCA: filepath.Join(dir, "clients-ca.crt"),
	}
	writeFile(t, files.Cert, pki.serverCertPEM)
	writeFile(t, files.Key, pki.serverKeyPEM)
	writeFile(t, files.ClientCA, pki.caPEM)
	return files
}

func installClientPKI(t *testing.T, dir, prefix string, pki testPKI) ClientCertFiles {
	t.Helper()
	files := ClientCertFiles{
		Cert:     filepath.Join(dir, prefix+"client.crt"),
		Key:      filepath.Join(dir, prefix+"client.key"),
		ServerCA: filepath.Join(dir, prefix+"server-ca.crt"),
	}
	writeFile(t, files.Cert, pki.clientCertPEM)
	writeFile(t, files.Key, pki.clientKeyPEM)
	writeFile(t, files.ServerCA, pki.caPEM)
	return files
}

func capturePeerCert(t *testing.T, cfg *tls.Config) func() []byte {
	t.Helper()
	var mu sync.Mutex
	var raw []byte
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		mu.Lock()
		defer mu.Unlock()
		if len(cs.PeerCertificates) > 0 {
			raw = append([]byte(nil), cs.PeerCertificates[0].Raw...)
		}
		return nil
	}
	return func() []byte {
		mu.Lock()
		defer mu.Unlock()
		return append([]byte(nil), raw...)
	}
}

func leaseCall(t *testing.T, conn cambiumv1.CambiumClient, sandbox uint64) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := conn.GrantLease(ctx, &cambiumv1.LeaseRequest{SandboxId: sandbox, ExecutorId: 3, TtlNanos: int64(5 * time.Second)})
	return err
}

func TestReloadableServerTLSRotatesWithoutRestart(t *testing.T) {
	dir := t.TempDir()
	pki1 := newTestPKI(t)
	pki2 := newTestPKI(t)
	files := installServerPKI(t, dir, pki1)
	rel, err := NewReloadableServerTLS(files, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewReloadableServerTLS: %v", err)
	}
	clk := clock.NewFake(time.Unix(5000, 0))
	ctrl := testController(t, clk, 0)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- ServeMutualTLS(ctx, lis, ctrl, rel.TLSConfig()) }()

	clientTLS1, err := ClientTLSConfig(pki1.clientCertPEM, pki1.clientKeyPEM, pki1.caPEM, "localhost")
	if err != nil {
		t.Fatalf("ClientTLSConfig pki1: %v", err)
	}
	peer1 := capturePeerCert(t, clientTLS1)
	conn1, err := DialMutualTLS(lis.Addr().String(), clientTLS1)
	if err != nil {
		t.Fatalf("DialMutualTLS pki1: %v", err)
	}
	defer func() { _ = conn1.Close() }()
	client1 := cambiumv1.NewCambiumClient(conn1)
	if err := leaseCall(t, client1, 1); err != nil {
		t.Fatalf("GrantLease on pki1: %v", err)
	}
	if got, want := peer1(), parseCert(t, pki1.serverCertPEM).Raw; !bytes.Equal(got, want) {
		t.Fatal("client1 did not see the pki1 server certificate")
	}

	// Rotate every file on disk and reload without restarting the listener.
	installServerPKI(t, dir, pki2)
	if err := rel.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	// A new connection with the old CA must fail verification.
	oldCtx, oldCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer oldCancel()
	_, err = cambiumv1.NewCambiumClient(mustDial(t, lis.Addr().String(), clientTLS1)).GrantLease(oldCtx, &cambiumv1.LeaseRequest{SandboxId: 2, ExecutorId: 3})
	if err == nil {
		t.Fatal("new connection trusted the retired CA")
	}

	// A new connection with the new CA verifies the new server certificate.
	clientTLS2, err := ClientTLSConfig(pki2.clientCertPEM, pki2.clientKeyPEM, pki2.caPEM, "localhost")
	if err != nil {
		t.Fatalf("ClientTLSConfig pki2: %v", err)
	}
	peer2 := capturePeerCert(t, clientTLS2)
	conn2, err := DialMutualTLS(lis.Addr().String(), clientTLS2)
	if err != nil {
		t.Fatalf("DialMutualTLS pki2: %v", err)
	}
	defer func() { _ = conn2.Close() }()
	client2 := cambiumv1.NewCambiumClient(conn2)
	if err := leaseCall(t, client2, 3); err != nil {
		t.Fatalf("GrantLease on pki2: %v", err)
	}
	if got, want := peer2(), parseCert(t, pki2.serverCertPEM).Raw; !bytes.Equal(got, want) {
		t.Fatal("client2 did not see the rotated server certificate")
	}

	// The rotated client CA accepts pki2 clients only: a pki1 client cert
	// presented with the pki2 server CA is rejected by the server.
	oldCertWithNewCA, err := ClientTLSConfig(pki1.clientCertPEM, pki1.clientKeyPEM, pki2.caPEM, "localhost")
	if err != nil {
		t.Fatalf("ClientTLSConfig mixed: %v", err)
	}
	mixedCtx, mixedCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer mixedCancel()
	_, err = cambiumv1.NewCambiumClient(mustDial(t, lis.Addr().String(), oldCertWithNewCA)).GrantLease(mixedCtx, &cambiumv1.LeaseRequest{SandboxId: 4, ExecutorId: 3})
	if err == nil {
		t.Fatal("server accepted a client certificate signed by the retired CA")
	}

	// The connection established before the rotation keeps working.
	if err := leaseCall(t, client1, 5); err != nil {
		t.Fatalf("existing connection failed after rotation: %v", err)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ServeMutualTLS returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}

func mustDial(t *testing.T, addr string, tlsCfg *tls.Config) *grpc.ClientConn {
	t.Helper()
	conn, err := DialMutualTLS(addr, tlsCfg)
	if err != nil {
		t.Fatalf("DialMutualTLS: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func leaseCallWithConn(t *testing.T, conn *grpc.ClientConn, sandbox uint64) error {
	t.Helper()
	return leaseCall(t, cambiumv1.NewCambiumClient(conn), sandbox)
}

func TestReloadableTLSWatchDetectsFileChanges(t *testing.T) {
	dir := t.TempDir()
	pki1 := newTestPKI(t)
	pki2 := newTestPKI(t)
	serverFiles := installServerPKI(t, dir, pki1)
	clientFiles := installClientPKI(t, dir, "a-", pki1)
	serverRel, err := NewReloadableServerTLS(serverFiles, 10*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewReloadableServerTLS: %v", err)
	}
	clientRel, err := NewReloadableClientTLS(clientFiles, 10*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewReloadableClientTLS: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverDone := make(chan error, 1)
	clientDone := make(chan error, 1)
	go func() { serverDone <- serverRel.Watch(ctx) }()
	go func() { clientDone <- clientRel.Watch(ctx) }()
	// Let both watchers record their initial digest before rotating the files.
	time.Sleep(100 * time.Millisecond)

	installServerPKI(t, dir, pki2)
	installClientPKI(t, dir, "a-", pki2)
	wantServer := parseCert(t, pki2.serverCertPEM).Raw
	wantClient := parseCert(t, pki2.clientCertPEM).Raw
	deadline := time.Now().Add(5 * time.Second)
	for {
		srvCert := serverRel.snap.Load().cert.Certificate[0]
		cliCert := clientRel.snap.Load().cert.Certificate[0]
		if bytes.Equal(srvCert, wantServer) && bytes.Equal(cliCert, wantClient) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Watch did not reload rotated files")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	for _, ch := range []chan error{serverDone, clientDone} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("Watch returned %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Watch did not stop")
		}
	}
}

func TestReloadableTLSKeepsOldMaterialOnParseError(t *testing.T) {
	dir := t.TempDir()
	pki := newTestPKI(t)
	serverFiles := installServerPKI(t, dir, pki)
	rel, err := NewReloadableServerTLS(serverFiles, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewReloadableServerTLS: %v", err)
	}
	before := rel.snap.Load().cert.Certificate[0]
	writeFile(t, serverFiles.Cert, []byte("not a certificate"))
	if err := rel.Reload(); err == nil {
		t.Fatal("Reload accepted invalid certificate")
	}
	if !bytes.Equal(rel.snap.Load().cert.Certificate[0], before) {
		t.Fatal("failed reload replaced the active certificate")
	}

	clientFiles := installClientPKI(t, dir, "c-", pki)
	clientRel, err := NewReloadableClientTLS(clientFiles, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewReloadableClientTLS: %v", err)
	}
	beforeClient := clientRel.snap.Load().cert.Certificate[0]
	writeFile(t, clientFiles.ServerCA, []byte("not a CA"))
	if err := clientRel.Reload(); err == nil {
		t.Fatal("client Reload accepted invalid server CA")
	}
	if !bytes.Equal(clientRel.snap.Load().cert.Certificate[0], beforeClient) {
		t.Fatal("failed client reload replaced the active material")
	}
}

func TestDialReloadableMutualTLSRotatesClientAndServer(t *testing.T) {
	dir := t.TempDir()
	pki1 := newTestPKI(t)
	pki2 := newTestPKI(t)
	serverFiles := installServerPKI(t, dir, pki1)
	clientFiles := installClientPKI(t, dir, "d-", pki1)
	serverRel, err := NewReloadableServerTLS(serverFiles, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewReloadableServerTLS: %v", err)
	}
	clientRel, err := NewReloadableClientTLS(clientFiles, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewReloadableClientTLS: %v", err)
	}
	clk := clock.NewFake(time.Unix(6000, 0))
	ctrl := testController(t, clk, 0)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- ServeMutualTLS(ctx, lis, ctrl, serverRel.TLSConfig()) }()

	conn1, err := DialReloadableMutualTLS(lis.Addr().String(), clientRel, "localhost")
	if err != nil {
		t.Fatalf("DialReloadableMutualTLS: %v", err)
	}
	if err := leaseCallWithConn(t, conn1, 1); err != nil {
		t.Fatalf("GrantLease before rotation: %v", err)
	}
	_ = conn1.Close()

	installServerPKI(t, dir, pki2)
	installClientPKI(t, dir, "d-", pki2)
	if err := serverRel.Reload(); err != nil {
		t.Fatalf("server Reload: %v", err)
	}
	if err := clientRel.Reload(); err != nil {
		t.Fatalf("client Reload: %v", err)
	}
	conn2, err := DialReloadableMutualTLS(lis.Addr().String(), clientRel, "localhost")
	if err != nil {
		t.Fatalf("DialReloadableMutualTLS after rotation: %v", err)
	}
	defer func() { _ = conn2.Close() }()
	if err := leaseCallWithConn(t, conn2, 2); err != nil {
		t.Fatalf("GrantLease after rotation: %v", err)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ServeMutualTLS returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}
