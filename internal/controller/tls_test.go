package controller

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	cambiumv1 "github.com/elcoosp/cambium/api/cambium/v1"
	"github.com/elcoosp/cambium/internal/clock"
)

type testPKI struct {
	caPEM         []byte
	serverCertPEM []byte
	serverKeyPEM  []byte
	clientCertPEM []byte
	clientKeyPEM  []byte
}

func newTestPKI(t *testing.T) testPKI {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	now := time.Now()
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "cambium-test-ca"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}
	issue := func(serial int64, cn string, usage x509.ExtKeyUsage, server bool) ([]byte, []byte) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatalf("generate key: %v", err)
		}
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    now.Add(-time.Hour),
			NotAfter:     now.Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{usage},
		}
		if server {
			tmpl.DNSNames = []string{"localhost"}
			tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
		if err != nil {
			t.Fatalf("create cert: %v", err)
		}
		keyDER, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			t.Fatalf("marshal key: %v", err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
			pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	}
	serverCert, serverKey := issue(2, "cambiumd", x509.ExtKeyUsageServerAuth, true)
	clientCert, clientKey := issue(3, "executor-1", x509.ExtKeyUsageClientAuth, false)
	return testPKI{
		caPEM:         pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		serverCertPEM: serverCert,
		serverKeyPEM:  serverKey,
		clientCertPEM: clientCert,
		clientKeyPEM:  clientKey,
	}
}

func TestGRPCMutualTLSFencingAndPlacement(t *testing.T) {
	pki := newTestPKI(t)
	serverTLS, err := ServerTLSConfig(pki.serverCertPEM, pki.serverKeyPEM, pki.caPEM)
	if err != nil {
		t.Fatalf("ServerTLSConfig: %v", err)
	}
	clientTLS, err := ClientTLSConfig(pki.clientCertPEM, pki.clientKeyPEM, pki.caPEM, "localhost")
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}
	clk := clock.NewFake(time.Unix(5000, 0))
	ctrl := testController(t, clk, 0)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- ServeMutualTLS(ctx, lis, ctrl, serverTLS) }()

	conn, err := DialMutualTLS(lis.Addr().String(), clientTLS)
	if err != nil {
		t.Fatalf("DialMutualTLS: %v", err)
	}
	defer func() { _ = conn.Close() }()
	client := cambiumv1.NewCambiumClient(conn)
	rpcCtx, rpcCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rpcCancel()

	// Fencing over gRPC: grant, bump the epoch, old-epoch result is rejected.
	reply, err := client.GrantLease(rpcCtx, &cambiumv1.LeaseRequest{SandboxId: 8, ExecutorId: 3, TtlNanos: int64(10 * time.Second)})
	if err != nil {
		t.Fatalf("GrantLease RPC: %v", err)
	}
	ctrl.StartEpoch()
	_, err = client.SubmitResult(rpcCtx, &cambiumv1.SubmitResultRequest{SandboxId: 8, ExecutorId: 3, Epoch: reply.GetEpoch()})
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("stale SubmitResult code = %v, want FailedPrecondition (err=%v)", status.Code(err), err)
	}

	// Idempotent placement over gRPC.
	var layer [32]byte
	layer[0] = 9
	placeReq := &cambiumv1.PlaceRequest{
		RequestId: "grpc-req-1",
		Layers:    []*cambiumv1.Layer{{Id: layer[:], Bytes: 4096}},
		Hosts: []*cambiumv1.Host{{
			Id:         1,
			Capacity:   &cambiumv1.Resources{MilliCpu: 4000, MemBytes: 1 << 30},
			Free:       &cambiumv1.Resources{MilliCpu: 4000, MemBytes: 1 << 30},
			LinkBytes:  1 << 30,
			CacheBytes: 1 << 30,
		}},
		Batch: []*cambiumv1.Sandbox{{
			Id:     5,
			Layers: [][]byte{layer[:]},
			Demand: &cambiumv1.Resources{MilliCpu: 1000, MemBytes: 1 << 20},
		}},
	}
	placeResp, err := client.Place(rpcCtx, placeReq)
	if err != nil {
		t.Fatalf("Place RPC: %v", err)
	}
	if len(placeResp.GetAssignments()) != 1 || placeResp.GetAssignments()[0].GetHost() != 1 {
		t.Fatalf("Place RPC = %+v, want host 1", placeResp.GetAssignments())
	}
	placeResp2, err := client.Place(rpcCtx, placeReq)
	if err != nil {
		t.Fatalf("second Place RPC: %v", err)
	}
	if placeResp2.GetAssignments()[0].GetHost() != 1 {
		t.Fatalf("idempotent Place RPC = %+v", placeResp2.GetAssignments())
	}

	// An unauthenticated TLS client (no client certificate) is refused.
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pki.caPEM) {
		t.Fatal("parse CA for unauthenticated client")
	}
	noCertTLS := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: "localhost"}
	unauthConn, err := grpc.NewClient("passthrough:///"+lis.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(noCertTLS)))
	if err != nil {
		t.Fatalf("unauth dial: %v", err)
	}
	defer func() { _ = unauthConn.Close() }()
	unauthCtx, unauthCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer unauthCancel()
	if _, err := cambiumv1.NewCambiumClient(unauthConn).GrantLease(unauthCtx, &cambiumv1.LeaseRequest{SandboxId: 1, ExecutorId: 1}); err == nil {
		t.Fatal("unauthenticated GrantLease succeeded")
	}

	_ = conn.Close()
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
