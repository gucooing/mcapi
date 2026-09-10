//go:build integration

package transport_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/registry"
	kratosgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/gucooing/gateapi/pkg/identity"
	transport "github.com/gucooing/gateapi/pkg/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	pb "google.golang.org/grpc/interop/grpc_testing"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
)

const proxyDNS = "proxy.gateapi.internal"
const accountDNS = "account.gateapi.internal"
const adminDNS = "admin.gateapi.internal"

type certificateAuthority struct {
	certificate *x509.Certificate
	key         ed25519.PrivateKey
	pem         []byte
}

func newCA(t *testing.T) certificateAuthority {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, public, private)
	if err != nil {
		t.Fatal(err)
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return certificateAuthority{certificate: cert, key: private, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func certificate(t *testing.T, ca certificateAuthority, name string, serial int64) transport.TLSConfig {
	t.Helper()
	cfg := transport.TLSConfig{ServiceDNS: name}
	dir := t.TempDir()
	cfg.CertFile, cfg.KeyFile, cfg.CAFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), filepath.Join(dir, "ca.pem")
	writeCertificate(t, ca, cfg, serial, []string{name}, name)
	return cfg
}

func writeCertificate(t *testing.T, ca certificateAuthority, cfg transport.TLSConfig, serial int64, names []string, commonName string) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: commonName}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, ca.certificate, public, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{
		cfg.CertFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		cfg.KeyFile:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}), cfg.CAFile: ca.pem,
	} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func newCredentials(t *testing.T, name string, trusted map[string]ed25519.PublicKey) (*identity.Credentials, ed25519.PublicKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := identity.New(identity.Config{Service: name, SigningKey: private, VerificationKeys: trusted, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return credentials, public
}

type observation struct {
	Actor       identity.Subject
	Caller      string
	Serial      string
	Server      string
	HasDeadline bool
	Remaining   time.Duration
	Leaked      bool
}

type testService struct {
	pb.UnimplementedTestServiceServer
	id string
}

func (s *testService) observe(ctx context.Context) []byte {
	actor, _ := identity.FromContext(ctx)
	caller, _ := transport.PeerService(ctx)
	p, _ := peer.FromContext(ctx)
	cert := p.AuthInfo.(credentials.TLSInfo).State.PeerCertificates[0]
	deadline, hasDeadline := ctx.Deadline()
	md, _ := metadata.FromIncomingContext(ctx)
	result := observation{Actor: actor, Caller: caller, Serial: cert.SerialNumber.String(), Server: s.id, HasDeadline: hasDeadline}
	if hasDeadline {
		result.Remaining = time.Until(deadline)
	}
	result.Leaked = len(md.Get("authorization")) != 0 || len(md.Get(identity.CredentialHeader)) != 0 || len(md.Get("x-user-id")) != 0
	raw, _ := json.Marshal(result)
	return raw
}

func (s *testService) UnaryCall(ctx context.Context, req *pb.SimpleRequest) (*pb.SimpleResponse, error) {
	if string(req.GetPayload().GetBody()) == "wait" {
		<-ctx.Done()
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	return &pb.SimpleResponse{Payload: &pb.Payload{Body: s.observe(ctx)}}, nil
}

func (s *testService) FullDuplexCall(stream grpc.BidiStreamingServer[pb.StreamingOutputCallRequest, pb.StreamingOutputCallResponse]) error {
	for {
		_, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := stream.Send(&pb.StreamingOutputCallResponse{Payload: &pb.Payload{Body: s.observe(stream.Context())}}); err != nil {
			return err
		}
	}
}

func startServer(t *testing.T, cfg transport.TLSConfig, credentials *identity.Credentials, policy transport.RPCPolicy, id string) (*kratosgrpc.Server, string) {
	t.Helper()
	server, err := transport.NewGRPCServer(transport.ServerConfig{Address: "127.0.0.1:0", TLS: cfg, Timeout: 2 * time.Second, Policy: policy}, credentials)
	if err != nil {
		t.Fatal(err)
	}
	return serveServer(t, server, id)
}

func serveServer(t *testing.T, server *kratosgrpc.Server, id string) (*kratosgrpc.Server, string) {
	t.Helper()
	pb.RegisterTestServiceServer(server, &testService{id: id})
	endpoint, err := server.Endpoint()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Start(context.Background()) }()
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.Stop(stop); err != nil {
			t.Error(err)
		}
		<-done
	})
	return server, endpoint.Host
}

func internalClient(t *testing.T, endpoint string, tlsConfig transport.TLSConfig, target string, timeout time.Duration, d registry.Discovery, credentials *identity.Credentials) *grpc.ClientConn {
	t.Helper()
	conn, err := transport.NewGRPCClient(context.Background(), transport.ClientConfig{Endpoint: endpoint, TLS: tlsConfig, TargetService: target, Timeout: timeout}, d, credentials)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func rawClient(t *testing.T, endpoint string, transportCredentials credentials.TransportCredentials) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(transportCredentials))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readObservation(t *testing.T, raw []byte) observation {
	t.Helper()
	var observation observation
	if err := json.Unmarshal(raw, &observation); err != nil {
		t.Fatal(err)
	}
	return observation
}

func TestInternalGRPCIdentityAndPolicy(t *testing.T) {
	ca := newCA(t)
	proxyTLS, accountTLS, adminTLS := certificate(t, ca, proxyDNS, 2), certificate(t, ca, accountDNS, 3), certificate(t, ca, adminDNS, 4)
	proxyCredentials, proxyPublic := newCredentials(t, proxyDNS, nil)
	adminCredentials, adminPublic := newCredentials(t, adminDNS, nil)
	accountCredentials, _ := newCredentials(t, accountDNS, map[string]ed25519.PublicKey{proxyDNS: proxyPublic, adminDNS: adminPublic})
	policy := transport.RPCPolicy{pb.TestService_UnaryCall_FullMethodName: {proxyDNS}, pb.TestService_FullDuplexCall_FullMethodName: {proxyDNS}}
	_, address := startServer(t, accountTLS, accountCredentials, policy, "one")
	// Constructor must own policy, rather than a mutable caller slice.
	policy[pb.TestService_UnaryCall_FullMethodName][0] = adminDNS
	conn := internalClient(t, address, proxyTLS, accountDNS, time.Second, nil, proxyCredentials)
	client := pb.NewTestServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	actor := identity.Subject{SubjectType: identity.TypeUser, ID: "user-7", SessionID: "session-9", KeyID: "key-3", RequestID: "request-8"}
	requestCtx := identity.WithSubject(ctx, actor)
	requestCtx = metadata.NewOutgoingContext(requestCtx, metadata.Pairs("authorization", "Bearer external", identity.CredentialHeader, "fake", "x-user-id", "attacker", "x-service-name", adminDNS))
	response, err := client.UnaryCall(requestCtx, &pb.SimpleRequest{}, grpc.WaitForReady(true))
	if err != nil {
		t.Fatal(err)
	}
	got := readObservation(t, response.GetPayload().GetBody())
	if got.Actor != actor || got.Caller != proxyDNS || got.Leaked {
		t.Fatalf("propagated identity = %+v", got)
	}
	if !got.HasDeadline || got.Remaining > time.Second {
		t.Fatalf("missing RPC deadline: %+v", got)
	}

	t.Run("service_not_allowed", func(t *testing.T) {
		c := pb.NewTestServiceClient(internalClient(t, address, adminTLS, accountDNS, time.Second, nil, adminCredentials))
		_, err := c.UnaryCall(ctx, &pb.SimpleRequest{}, grpc.WaitForReady(true))
		if status.Code(err) != codes.PermissionDenied {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("method_default_deny", func(t *testing.T) {
		_, err := client.EmptyCall(ctx, &pb.Empty{})
		if status.Code(err) != codes.PermissionDenied {
			t.Fatalf("got %v", err)
		}
		stream, err := client.HalfDuplexCall(ctx)
		if err == nil {
			_, err = stream.Recv()
		}
		if status.Code(err) != codes.PermissionDenied {
			t.Fatalf("stream got %v", err)
		}
	})
	mtls, err := transport.NewClientTLSCredentials(proxyTLS, accountDNS)
	if err != nil {
		t.Fatal(err)
	}
	raw := pb.NewTestServiceClient(rawClient(t, address, mtls))
	forgedIssuer, err := adminCredentials.Issue(actor, accountDNS)
	if err != nil {
		t.Fatal(err)
	}
	wrongAudience, err := proxyCredentials.Issue(actor, "billing.gateapi.internal")
	if err != nil {
		t.Fatal(err)
	}
	valid, err := proxyCredentials.Issue(actor, accountDNS)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		values []string
	}{
		{"metadata_is_not_identity", nil}, {"forged_issuer", []string{forgedIssuer}},
		{"wrong_audience", []string{wrongAudience}}, {"duplicate_credential", []string{valid, valid}},
		{"tampered_signature", []string{valid[:len(valid)-10] + "xxxxxxxxxx"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			md := metadata.Pairs("x-service-name", proxyDNS, "x-user-id", "admin")
			if tc.values != nil {
				md[identity.CredentialHeader] = tc.values
			}
			ctx := metadata.NewOutgoingContext(ctx, md)
			_, err := raw.UnaryCall(ctx, &pb.SimpleRequest{}, grpc.WaitForReady(true))
			if status.Code(err) != codes.Unauthenticated {
				t.Fatalf("unary got %v", err)
			}
			stream, err := raw.FullDuplexCall(ctx)
			if err == nil {
				_, err = stream.Recv()
			}
			if status.Code(err) != codes.Unauthenticated {
				t.Fatalf("stream got %v", err)
			}
		})
	}
	t.Run("wrong_target_DNS_same_CA", func(t *testing.T) {
		c := pb.NewTestServiceClient(internalClient(t, address, proxyTLS, adminDNS, time.Second, nil, proxyCredentials))
		_, err := c.UnaryCall(ctx, &pb.SimpleRequest{})
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("accepted wrong service DNS: %v", err)
		}
	})
	t.Run("plaintext_rejected", func(t *testing.T) {
		c := pb.NewTestServiceClient(rawClient(t, address, insecure.NewCredentials()))
		_, err := c.UnaryCall(ctx, &pb.SimpleRequest{})
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("accepted plaintext: %v", err)
		}
	})
	t.Run("CN_only_rejected", func(t *testing.T) {
		cfg := certificate(t, ca, proxyDNS, 5)
		writeCertificate(t, ca, cfg, 6, nil, proxyDNS)
		pair, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(ca.pem)
		c := pb.NewTestServiceClient(rawClient(t, address, credentials.NewTLS(&tls.Config{RootCAs: roots, Certificates: []tls.Certificate{pair}, ServerName: accountDNS, MinVersion: tls.VersionTLS13})))
		_, err = c.UnaryCall(metadata.NewOutgoingContext(ctx, metadata.Pairs(identity.CredentialHeader, valid)), &pb.SimpleRequest{})
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("accepted CN identity: %v", err)
		}
	})
}

func TestDeadlinesAndStreamLifetime(t *testing.T) {
	ca := newCA(t)
	proxyTLS, accountTLS := certificate(t, ca, proxyDNS, 2), certificate(t, ca, accountDNS, 3)
	proxyCredentials, public := newCredentials(t, proxyDNS, nil)
	accountCredentials, _ := newCredentials(t, accountDNS, map[string]ed25519.PublicKey{proxyDNS: public})
	_, address := startServer(t, accountTLS, accountCredentials, transport.RPCPolicy{
		pb.TestService_UnaryCall_FullMethodName: {proxyDNS}, pb.TestService_FullDuplexCall_FullMethodName: {proxyDNS},
	}, "one")
	client := pb.NewTestServiceClient(internalClient(t, address, proxyTLS, accountDNS, 150*time.Millisecond, nil, proxyCredentials))
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := client.UnaryCall(ctx, &pb.SimpleRequest{}, grpc.WaitForReady(true)); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	_, err := client.UnaryCall(ctx, &pb.SimpleRequest{Payload: &pb.Payload{Body: []byte("wait")}})
	if status.Code(err) != codes.DeadlineExceeded || time.Since(started) > time.Second {
		t.Fatalf("RPC deadline: %v, %s", err, time.Since(started))
	}
	shortCtx, shortCancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer shortCancel()
	started = time.Now()
	_, err = client.UnaryCall(shortCtx, &pb.SimpleRequest{Payload: &pb.Payload{Body: []byte("wait")}})
	if status.Code(err) != codes.DeadlineExceeded || time.Since(started) > 130*time.Millisecond {
		t.Fatalf("parent deadline extended: %v", err)
	}
	stream, err := client.FullDuplexCall(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.StreamingOutputCallRequest{}); err != nil {
		t.Fatal(err)
	}
	response, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	observation := readObservation(t, response.GetPayload().GetBody())
	if !observation.HasDeadline || observation.Remaining < time.Second || observation.Actor.SubjectType != identity.TypeService || observation.Caller != proxyDNS {
		t.Fatalf("stream context: %+v", observation)
	}
	// An established stream must remain usable beyond the unary RPC cap.
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	<-timer.C
	if err := stream.Send(&pb.StreamingOutputCallRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatalf("stream clipped by unary timeout: %v", err)
	}
	cancel()
	if _, err := stream.Recv(); status.Code(err) != codes.Canceled {
		t.Fatalf("stream cancellation lost: %v", err)
	}
}

func TestCertificateAndCAReload(t *testing.T) {
	ca := newCA(t)
	proxyTLS, accountTLS := certificate(t, ca, proxyDNS, 2), certificate(t, ca, accountDNS, 3)
	proxyCredentials, public := newCredentials(t, proxyDNS, nil)
	accountCredentials, _ := newCredentials(t, accountDNS, map[string]ed25519.PublicKey{proxyDNS: public})
	_, address := startServer(t, accountTLS, accountCredentials, transport.RPCPolicy{pb.TestService_UnaryCall_FullMethodName: {proxyDNS}}, "one")
	creds, err := transport.NewClientTLSCredentials(proxyTLS, accountDNS)
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.Subject{SubjectType: identity.TypeService, ID: proxyDNS, RequestID: "rotation"}
	raw, err := proxyCredentials.Issue(actor, accountDNS)
	if err != nil {
		t.Fatal(err)
	}
	check := func(wantClient, wantServer string) {
		t.Helper()
		client := pb.NewTestServiceClient(rawClient(t, address, creds))
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs(identity.CredentialHeader, raw))
		var p peer.Peer
		response, err := client.UnaryCall(ctx, &pb.SimpleRequest{}, grpc.Peer(&p), grpc.WaitForReady(true))
		if err != nil {
			t.Fatal(err)
		}
		got := readObservation(t, response.GetPayload().GetBody())
		remoteSerial := p.AuthInfo.(credentials.TLSInfo).State.PeerCertificates[0].SerialNumber.String()
		if got.Serial != wantClient || remoteSerial != wantServer {
			t.Fatalf("certificates were not reloaded: %+v server=%s", got, remoteSerial)
		}
	}
	check("2", "3")
	nextCA := newCA(t)
	writeCertificate(t, nextCA, proxyTLS, 12, []string{proxyDNS}, proxyDNS)
	writeCertificate(t, nextCA, accountTLS, 13, []string{accountDNS}, accountDNS)
	check("12", "13")
	if err := os.WriteFile(accountTLS.CertFile, []byte("invalid update"), 0600); err != nil {
		t.Fatal(err)
	}
	client := pb.NewTestServiceClient(rawClient(t, address, creds))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = client.UnaryCall(metadata.NewOutgoingContext(ctx, metadata.Pairs(identity.CredentialHeader, raw)), &pb.SimpleRequest{})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("invalid rotation did not fail closed: %v", err)
	}
}

// rpcStats represents any caller-provided grpc stats.Handler, including the
// observability Tracing handler. Its callbacks must survive transport setup.
type rpcStats struct{ started atomic.Int64 }

func (*rpcStats) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context { return ctx }
func (s *rpcStats) HandleRPC(_ context.Context, event stats.RPCStats) {
	if _, ok := event.(*stats.Begin); ok {
		s.started.Add(1)
	}
}
func (*rpcStats) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context { return ctx }
func (*rpcStats) HandleConn(context.Context, stats.ConnStats)                       {}

func TestInstrumentationAndFixedSecurityOptions(t *testing.T) {
	ca := newCA(t)
	proxyTLS, accountTLS := certificate(t, ca, proxyDNS, 2), certificate(t, ca, accountDNS, 3)
	proxyCredentials, public := newCredentials(t, proxyDNS, nil)
	accountCredentials, _ := newCredentials(t, accountDNS, map[string]ed25519.PublicKey{proxyDNS: public})
	serverStats, clientStats := new(rpcStats), new(rpcStats)
	var unaryCount, streamCount atomic.Int64
	server, err := transport.NewGRPCServer(transport.ServerConfig{
		Address: "127.0.0.1:0", TLS: accountTLS, Timeout: time.Second,
		Policy:       transport.RPCPolicy{pb.TestService_UnaryCall_FullMethodName: {proxyDNS}, pb.TestService_FullDuplexCall_FullMethodName: {proxyDNS}},
		StatsHandler: serverStats,
		UnaryInterceptors: []grpc.UnaryServerInterceptor{func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			unaryCount.Add(1)
			if _, ok := identity.FromContext(ctx); !ok {
				t.Error("instrumentation lost verified context")
			}
			return next(ctx, req)
		}},
		StreamInterceptors: []grpc.StreamServerInterceptor{func(srv any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			streamCount.Add(1)
			return next(srv, stream)
		}},
	}, accountCredentials,
		kratosgrpc.TLSConfig(nil),
		kratosgrpc.Options(grpc.Creds(insecure.NewCredentials())),
		kratosgrpc.UnaryInterceptor(func(context.Context, any, *grpc.UnaryServerInfo, grpc.UnaryHandler) (any, error) {
			t.Error("unsafe override survived")
			return &pb.SimpleResponse{}, nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := server.GetServiceInfo()["grpc.health.v1.Health"]; exists {
		t.Fatal("Kratos registered default health")
	}
	healthpb.RegisterHealthServer(server, health.NewServer())
	_, address := serveServer(t, server, "instrumented")
	conn, err := transport.NewGRPCClient(context.Background(), transport.ClientConfig{
		Endpoint: address, TargetService: accountDNS, TLS: proxyTLS, Timeout: time.Second, StatsHandler: clientStats,
	}, nil, proxyCredentials, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := pb.NewTestServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.UnaryCall(ctx, &pb.SimpleRequest{}, grpc.WaitForReady(true)); err != nil {
		t.Fatal(err)
	}
	stream, err := client.FullDuplexCall(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.StreamingOutputCallRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != io.EOF {
		t.Fatalf("stream did not finish: %v", err)
	}
	if unaryCount.Load() != 1 || streamCount.Load() != 1 || serverStats.started.Load() < 2 || clientStats.started.Load() < 2 {
		t.Fatalf("instrumentation was dropped: unary=%d stream=%d serverStats=%d clientStats=%d", unaryCount.Load(), streamCount.Load(), serverStats.started.Load(), clientStats.started.Load())
	}
	if _, err := client.EmptyCall(ctx, &pb.Empty{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("extra replaced policy: %v", err)
	}
	c := pb.NewTestServiceClient(rawClient(t, address, insecure.NewCredentials()))
	if _, err := c.UnaryCall(ctx, &pb.SimpleRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("extra disabled TLS: %v", err)
	}
}
