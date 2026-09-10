//go:build integration

package server_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gucooing/gateapi/apps/account/conf"
	"github.com/gucooing/gateapi/apps/account/server"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/identity"
	"github.com/gucooing/gateapi/pkg/observability"
	"github.com/gucooing/gateapi/pkg/transport"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
)

func TestAccountGRPCHealthUsesConfiguredTrustAndReadiness(t *testing.T) {
	dir := t.TempDir()
	caPublic, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caPublic, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caPath := writePEM(t, dir, "ca.pem", "CERTIFICATE", caDER)
	account, _ := serviceKeys(t, dir, "account", caPath, ca, caKey)
	user, userPublicFile := serviceKeys(t, dir, "user", caPath, ca, caKey)
	account.Identity.VerificationKeyFiles = map[string]string{"user.gateapi.internal": userPublicFile}
	receiver, err := conf.NewCredentials(account)
	if err != nil {
		t.Fatal(err)
	}
	caller, err := identity.LoadCredentials(identity.FileConfig{
		Service: user.Tls.ServiceDns, SigningKeyFile: user.Identity.SigningKeyFile, TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	address := listener.Addr().String()
	cfg := &conf.Server{Grpc: &conf.Server_GRPC{
		Addr: address, AdvertiseAddr: address, Timeout: durationpb.New(time.Second),
		Methods: map[string]*conf.Server_GRPC_Callers{
			"/grpc.health.v1.Health/Check": {Services: []string{"user.gateapi.internal"}},
		},
	}}
	metrics, err := observability.NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	tracing, err := observability.NewTracing(context.Background(), observability.Config{}, bootstrap.Info{Name: "gateapi:account"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracing.Shutdown(context.Background()) })
	h := health.New("gateapi:account")
	srv, err := server.NewGRPCServer(cfg, account, receiver, h, metrics, tracing)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- srv.Serve(listener) }()
	t.Cleanup(func() {
		srv.Server.Stop()
		select {
		case err := <-finished:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("gRPC server did not stop")
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := transport.NewGRPCClient(ctx, transport.ClientConfig{
		Endpoint: address, TargetService: "account.gateapi.internal", TLS: user.TLSConfig(), Timeout: time.Second,
	}, nil, caller)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	healthClient := grpc_health_v1.NewHealthClient(client)
	check := func(want grpc_health_v1.HealthCheckResponse_ServingStatus) {
		t.Helper()
		reply, err := healthClient.Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: "gateapi:account"})
		if err != nil {
			t.Fatal(err)
		}
		if reply.Status != want {
			t.Fatalf("health = %v, want %v", reply.Status, want)
		}
	}
	check(grpc_health_v1.HealthCheckResponse_NOT_SERVING)
	h.SetReady(true)
	check(grpc_health_v1.HealthCheckResponse_SERVING)
	// The method exists in the standard health API, but was not granted in config.
	if _, err := healthClient.List(ctx, &grpc_health_v1.HealthListRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("undeclared method result = %v, want PermissionDenied", err)
	}
	h.Drain()
	check(grpc_health_v1.HealthCheckResponse_NOT_SERVING)
	scrape := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(scrape.Body.String(), "grpc_server_requests_total") {
		t.Fatal("gRPC metrics interceptor was not installed")
	}
}

func serviceKeys(t *testing.T, dir, name, caFile string, ca *x509.Certificate, caKey ed25519.PrivateKey) (*conf.Security, string) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dns := name + ".gateapi.internal"
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: []string{dns},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, ca, public, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	identityPublic, identityKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identityDER, err := x509.MarshalPKCS8PrivateKey(identityKey)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(identityPublic)
	if err != nil {
		t.Fatal(err)
	}
	return &conf.Security{
		Tls: &conf.Security_TLS{
			CertFile: writePEM(t, dir, name+".pem", "CERTIFICATE", certDER),
			KeyFile:  writePEM(t, dir, name+"-tls-key.pem", "PRIVATE KEY", keyDER),
			CaFile:   caFile, ServiceDns: dns,
		},
		Identity: &conf.Security_Identity{
			SigningKeyFile: writePEM(t, dir, name+"-identity-key.pem", "PRIVATE KEY", identityDER),
			Ttl:            durationpb.New(time.Minute),
		},
	}, writePEM(t, dir, name+"-identity-public.pem", "PUBLIC KEY", publicDER)
}

func writePEM(t *testing.T, dir, filename, kind string, der []byte) string {
	t.Helper()
	filename = filepath.Join(dir, filename)
	if err := os.WriteFile(filename, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}
