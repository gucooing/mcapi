package transport

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/registry"
	kratosgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/gucooing/gateapi/pkg/discovery"
	"github.com/gucooing/gateapi/pkg/identity"
	"google.golang.org/grpc"
	_ "google.golang.org/grpc/balancer/roundrobin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
)

type ServerConfig struct {
	Address            string
	TLS                TLSConfig
	Timeout            time.Duration // unary RPC cap; streams keep their caller's lifetime
	Policy             RPCPolicy
	StatsHandler       stats.Handler
	UnaryInterceptors  []grpc.UnaryServerInterceptor
	StreamInterceptors []grpc.StreamServerInterceptor
}

type ClientConfig struct {
	// Endpoint is discovery:///gateapi:account, dns:///host:port or host:port.
	Endpoint string
	// TargetService is the configured TLS DNS and credential audience, e.g.
	// account.gateapi.internal. It is independent of the Consul service name.
	TargetService string
	TLS           TLSConfig     // local service certificate and DNS identity
	Timeout       time.Duration // required positive unary timeout, never applied to streams
	StatsHandler  stats.Handler
}

func NewGRPCServer(cfg ServerConfig, credentials *identity.Credentials, extra ...kratosgrpc.ServerOption) (*kratosgrpc.Server, error) {
	if cfg.Timeout <= 0 || cfg.Address == "" {
		return nil, errors.New("transport: server address and positive unary timeout required")
	}
	if credentials == nil || credentials.Service() != cfg.TLS.ServiceDNS {
		return nil, errors.New("transport: credential issuer must equal local TLS service DNS")
	}
	tlsConfig, err := NewServerTLSConfig(cfg.TLS)
	if err != nil {
		return nil, err
	}
	authorizer, err := newAuthorizer(cfg.Policy, credentials)
	if err != nil {
		return nil, err
	}
	// Raw gRPC options are fixed here. Instrumentation uses cfg.StatsHandler;
	// extra options may supply Kratos middleware or listeners, but cannot
	// replace transport credentials or either authorization interceptor.
	var grpcOptions []grpc.ServerOption
	if cfg.StatsHandler != nil {
		grpcOptions = append(grpcOptions, grpc.StatsHandler(cfg.StatsHandler))
	}
	unary := append([]grpc.UnaryServerInterceptor{authorizer.unary}, cfg.UnaryInterceptors...)
	stream := append([]grpc.StreamServerInterceptor{authorizer.stream}, cfg.StreamInterceptors...)
	for _, interceptor := range unary {
		if interceptor == nil {
			return nil, errors.New("transport: nil unary interceptor")
		}
	}
	for _, interceptor := range stream {
		if interceptor == nil {
			return nil, errors.New("transport: nil stream interceptor")
		}
	}
	options := append([]kratosgrpc.ServerOption(nil), extra...)
	options = append(options,
		kratosgrpc.Address(cfg.Address), kratosgrpc.Timeout(cfg.Timeout),
		kratosgrpc.TLSConfig(tlsConfig), kratosgrpc.CustomHealth(), kratosgrpc.DisableReflection(),
		kratosgrpc.UnaryInterceptor(unary...), kratosgrpc.StreamInterceptor(stream...),
		kratosgrpc.Options(grpcOptions...),
	)
	return kratosgrpc.NewServer(options...), nil
}

// NewGRPCClient returns one reusable connection. The caller owns it and must
// Close it during shutdown. No process-global client pool or insecure fallback.
// Streams inherit the caller's context without adding an artificial deadline.
func NewGRPCClient(ctx context.Context, cfg ClientConfig, d registry.Discovery, credentials *identity.Credentials, extra ...grpc.DialOption) (*grpc.ClientConn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 {
		return nil, errors.New("transport: positive unary RPC timeout required")
	}
	if credentials == nil || credentials.Service() != cfg.TLS.ServiceDNS {
		return nil, errors.New("transport: credential issuer must equal local TLS service DNS")
	}
	endpoint, err := clientEndpoint(cfg.Endpoint, d)
	if err != nil {
		return nil, err
	}
	tlsCredentials, err := NewClientTLSCredentials(cfg.TLS, cfg.TargetService)
	if err != nil {
		return nil, err
	}
	unary := func(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
		ctx, err := outgoingIdentity(ctx, credentials, cfg.TargetService)
		if err != nil {
			return err
		}
		return invoke(ctx, method, req, reply, conn, opts...)
	}
	stream := func(ctx context.Context, desc *grpc.StreamDesc, conn *grpc.ClientConn, method string, start grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		ctx, err := outgoingIdentity(ctx, credentials, cfg.TargetService)
		if err != nil {
			return nil, err
		}
		return start(ctx, desc, conn, method, opts...)
	}
	options := append([]grpc.DialOption(nil), extra...)
	options = append(options,
		grpc.WithTransportCredentials(tlsCredentials),
		grpc.WithAuthority(cfg.TargetService),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig":[{"round_robin":{}}]}`),
		grpc.WithDisableServiceConfig(),
		grpc.WithChainUnaryInterceptor(unary), grpc.WithChainStreamInterceptor(stream),
	)
	if cfg.StatsHandler != nil {
		options = append(options, grpc.WithStatsHandler(cfg.StatsHandler))
	}
	if d != nil {
		options = append(options, grpc.WithResolvers(discovery.NewResolverBuilder(d)))
	}
	conn, err := grpc.NewClient(endpoint, options...)
	if err != nil {
		return nil, err
	}
	conn.Connect()
	return conn, nil
}

func clientEndpoint(endpoint string, d registry.Discovery) (string, error) {
	if !strings.Contains(endpoint, "://") {
		if host, _, err := net.SplitHostPort(endpoint); err != nil || host == "" {
			return "", errors.New("transport: endpoint must be host:port or an explicit discovery/DNS target")
		}
		return endpoint, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("transport: invalid gRPC endpoint")
	}
	switch u.Scheme {
	case "discovery":
		if d == nil || u.Host != "" || len(u.Path) < 2 || strings.Contains(u.Path[1:], "/") {
			return "", errors.New("transport: discovery client and discovery:///service-name required")
		}
	case "dns":
		if u.Host != "" {
			return "", errors.New("transport: use dns:///host:port")
		}
		if host, _, err := net.SplitHostPort(strings.TrimPrefix(u.Path, "/")); err != nil || host == "" {
			return "", errors.New("transport: DNS target must include host and port")
		}
	default:
		return "", errors.New("transport: unsupported gRPC endpoint scheme")
	}
	return endpoint, nil
}

func outgoingIdentity(ctx context.Context, credentials *identity.Credentials, target string) (context.Context, error) {
	subject, ok := identity.FromContext(ctx)
	if !ok {
		subject = identity.Subject{SubjectType: identity.TypeService, ID: credentials.Service(), RequestID: identity.RequestID(ctx)}
	} else if subject.SubjectType == identity.TypeService {
		// Background calls speak as the current service, not as a previous hop.
		subject.ID = credentials.Service()
	}
	if subject.RequestID == "" {
		requestID, err := identity.NewRequestID()
		if err != nil {
			return nil, status.Error(codes.Internal, "request identity unavailable")
		}
		subject.RequestID = requestID
	}
	token, err := credentials.Issue(subject, target)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "cannot issue internal identity credential")
	}
	md, _ := metadata.FromOutgoingContext(ctx)
	md = sanitizedMetadata(md)
	md.Set(identity.CredentialHeader, token)
	ctx = metadata.NewOutgoingContext(ctx, md)
	return identity.WithSubject(ctx, subject), nil
}
